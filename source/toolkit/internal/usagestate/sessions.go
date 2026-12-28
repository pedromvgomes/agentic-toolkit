package usagestate

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

const (
	sessionsFileName = "sessions.json"

	// sessionsVersion is the `version` the sessions document carries. A
	// document with any other version is unreadable, not guessed at.
	sessionsVersion = 1

	// SessionIdle is how long a session may go unseen before EvictSessions
	// removes it.
	SessionIdle = 24 * time.Hour
)

// Session is what the Collector knows of a registered session. The working
// directory it was resolved from is never stored.
type Session struct {
	Project               string    `json:"project"`
	Repo                  string    `json:"repo"`
	MonitoringEnvironment string    `json:"monitoring_environment"`
	ParentSessionID       string    `json:"parent_session_id,omitempty"`
	LastSeen              time.Time `json:"last_seen"`
	// LastEvent is when the session last sent telemetry, zero until it does.
	// Registering and reporting a prompt are not telemetry. SeeTelemetry sets it.
	LastEvent time.Time `json:"last_event,omitzero"`
	// Source is what registered the session: CLAUDE, GHA or SHELL, or "" when
	// no registration of it said.
	Source string `json:"source,omitempty"`
	// Destination is the destination of the Store the session was registered
	// through, as Batch.Destination gives it, or "" for one given none.
	// PutSession and PutSessionCutShort set it.
	Destination string `json:"destination,omitempty"`
	// CwdDigest is the SHA-256 hex digest of the working directory Project and
	// Repo were resolved from, or "" when that is unknown. It tells whether a
	// later registration is for the same directory, and is a digest because the
	// directory is not stored. It is never sent.
	CwdDigest string `json:"cwd_digest,omitempty"`
}

// sessionsDoc is the on-disk form:
//
//	{"version": 1, "sessions": {"<session id>": {"project": "...", "repo": "...", ...}}}
type sessionsDoc struct {
	Version  int                `json:"version"`
	Sessions map[string]Session `json:"sessions"`
}

// PutSession stores sess under id, bound to the Store's destination, replacing
// any entry already there. A parent sess names replaces the recorded one. A
// sess naming none keeps the parent of an entry with the same destination,
// however long that entry has been idle: whoever registers a session again, on
// resume for one, need not know its parent. The LastEvent of an entry is kept
// whatever its destination, and so is its Source when sess names none.
func (s *Store) PutSession(id string, sess Session) error {
	return s.putSession(id, sess, nil)
}

// PutSessionCutShort is PutSession for a sess whose identity lookup was cut
// short, so it must not replace a complete entry for the same working
// directory: an entry with the same destination and the same non-empty
// CwdDigest keeps its repo, and its Project unless projectNamed says that sess
// carries one named explicitly. The identity of any other entry is replaced,
// since a session resumed in another directory may be in another repository.
func (s *Store) PutSessionCutShort(id string, sess Session, projectNamed bool) error {
	return s.putSession(id, sess, func(old Session, sess *Session) {
		if sess.CwdDigest == "" || old.CwdDigest != sess.CwdDigest {
			return
		}
		sess.Repo = old.Repo
		if !projectNamed {
			sess.Project = old.Project
		}
	})
}

// putSession is PutSession, with keep, when not nil, carrying further fields
// over from an entry with the same destination. The entry is read and replaced
// under one lock, so no other registration lands in between.
func (s *Store) putSession(id string, sess Session, keep func(old Session, sess *Session)) error {
	sess.Destination = s.dest
	return s.updateSessions(func(m map[string]Session) bool {
		if old, ok := m[id]; ok {
			sess.LastEvent = old.LastEvent
			if sess.Source == "" {
				sess.Source = old.Source
			}
			if old.Destination == sess.Destination {
				if sess.ParentSessionID == "" {
					sess.ParentSessionID = old.ParentSessionID
				}
				if keep != nil {
					keep(old, &sess)
				}
			}
		}
		m[id] = sess
		return true
	})
}

// GetSession returns the session stored under id and whether there is one.
func (s *Store) GetSession(id string) (sess Session, ok bool, err error) {
	err = s.updateSessions(func(m map[string]Session) bool {
		sess, ok = m[id]
		return false
	})
	return sess, ok, err
}

// TouchSession sets the last-seen time of the session under id to at and
// reports whether there is one.
func (s *Store) TouchSession(id string, at time.Time) (ok bool, err error) {
	err = s.updateSessions(func(m map[string]Session) bool {
		var sess Session
		if sess, ok = m[id]; ok {
			sess.LastSeen = at
			m[id] = sess
		}
		return ok
	})
	return ok, err
}

// SeeSessions returns the registered, unexpired sessions among ids and sets
// their last-seen time to now. A session last seen SessionIdle or more before
// now is expired: it is absent from the result and removed. A Store with a
// destination leaves out, unrefreshed, a session bound to another one or to
// none: its fields may go only where it was registered to be sent. The table
// is written once, and only when a session was refreshed or removed.
func (s *Store) SeeSessions(ids []string, now time.Time) (map[string]Session, error) {
	return s.seeSessions(ids, now, false)
}

// SeeTelemetry is SeeSessions for ids that sent telemetry: it also sets the
// LastEvent of each session it returns to now.
func (s *Store) SeeTelemetry(ids []string, now time.Time) (map[string]Session, error) {
	return s.seeSessions(ids, now, true)
}

func (s *Store) seeSessions(ids []string, now time.Time, telemetry bool) (map[string]Session, error) {
	seen := map[string]Session{}
	err := s.updateSessions(func(m map[string]Session) bool {
		changed := false
		for _, id := range ids {
			sess, ok := m[id]
			if !ok {
				continue
			}
			if now.Sub(sess.LastSeen) >= SessionIdle {
				delete(m, id)
				changed = true
				continue
			}
			if s.dest != "" && sess.Destination != s.dest {
				continue
			}
			changed = true
			sess.LastSeen = now
			if telemetry {
				sess.LastEvent = now
			}
			m[id] = sess
			seen[id] = sess
		}
		return changed
	})
	return seen, err
}

// EvictSessions removes every session last seen SessionIdle or more before
// now and returns how many it removed.
func (s *Store) EvictSessions(now time.Time) (n int, err error) {
	err = s.updateSessions(func(m map[string]Session) bool {
		for id, sess := range m {
			if now.Sub(sess.LastSeen) >= SessionIdle {
				delete(m, id)
				n++
			}
		}
		return n > 0
	})
	return n, err
}

// updateSessions applies change to the session table under the lock and
// replaces the file atomically when change reports true. A corrupt file is
// moved aside and the table starts empty.
func (s *Store) updateSessions(change func(map[string]Session) bool) (err error) {
	lk, err := acquire(s.dir)
	if err != nil {
		return err
	}
	defer func() {
		if rerr := lk.release(); rerr != nil && err == nil {
			err = fmt.Errorf("usagestate: release lock: %w", rerr)
		}
	}()
	path := filepath.Join(s.dir, sessionsFileName)
	m := map[string]Session{}
	raw, err := os.ReadFile(path) // #nosec G304 -- agtk's own session table in its state directory
	if err == nil {
		if stored, ok := parseSessions(raw); ok {
			m = stored
		} else if _, err := quarantine(path); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		if _, err := quarantine(path); err != nil {
			return err
		}
	}
	if !change(m) {
		return nil
	}
	out, err := json.MarshalIndent(sessionsDoc{Version: sessionsVersion, Sessions: m}, "", "  ")
	if err != nil {
		return fmt.Errorf("usagestate: marshal sessions: %w", err)
	}
	return WriteFileAtomic(path, append(out, '\n'))
}

// parseSessions decodes a session table, reporting false for a document that
// does not parse. The map it returns beside true is never nil.
func parseSessions(raw []byte) (map[string]Session, bool) {
	var doc sessionsDoc
	if json.Unmarshal(raw, &doc) != nil || doc.Version != sessionsVersion {
		return nil, false
	}
	if doc.Sessions == nil {
		return map[string]Session{}, true
	}
	return doc.Sessions, true
}
