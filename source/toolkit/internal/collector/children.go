package collector

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagerow"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

const (
	// settleAfter is the time from a child's registration to its settling:
	// twice Claude Code's default export interval, so that the parent's events
	// up to the registration have arrived.
	settleAfter = 10 * time.Second
	// abandonAfter is how long Shutdown waits, once its context has ended, for
	// the settlements it cancelled to stage or count their own rows. It outlasts
	// the Store's bounded wait for its lock twice over: once to stage, once to
	// count.
	abandonAfter = 5 * time.Second
	// settleAttempts is how often a settlement tries to stage its rows, and
	// settlePause the time between two attempts.
	settleAttempts = 3
	settlePause    = 500 * time.Millisecond
)

// children holds, by session id, the sessions registered with await_parent. It
// is never written to disk. mu guards every field and every child, and is never
// held over a write to the Store or a send. It is taken after
// Server.registering and before labels.mu.
type children struct {
	mu       sync.Mutex
	sessions map[string]*child
	// closed is set by Shutdown. No child waits and no settlement joins
	// settling once it is.
	closed bool
	// underway holds the settlements that have not ended and that abandon has
	// not counted lost.
	underway map[*settlement]struct{}
	// settling counts the settlements begun before closed was set.
	settling sync.WaitGroup
	// done is closed when every settlement has ended after closed was set.
	done chan struct{}
}

// child is a session started from within another one.
type child struct {
	parentID string
	// start is the time the parent's prompt and skill are read at. It can be long
	// before the registration was received, so nothing else is timed from it.
	start    time.Time
	lastSeen time.Time
	// waiting is true until the child settles. held is used only while it is,
	// and parentPromptID and parentSkill are fixed when it ends.
	waiting bool
	// held has no cap: it is what one session requests within settleAfter.
	held                        []usagerow.Row
	parentPromptID, parentSkill *string
}

// settlement is the rows of children that settled together.
type settlement struct {
	rows []usagerow.Row
	// lost is how many of rows abandon counted lost.
	lost int
}

func (c *child) stamp(r *usagerow.Row) {
	r.ParentPromptID, r.ParentSkill = c.parentPromptID, c.parentSkill
}

func newChildren() *children {
	return &children{
		sessions: map[string]*child{},
		underway: map[*settlement]struct{}{},
		done:     make(chan struct{}),
	}
}

// startChild starts a child that settles settleAfter after its registration was
// received, when given awaitParent and a parentID. Any other registration that names no other parent
// than an earlier child of id has leaves that child as it is: a session's own
// hook registers it again, and must not undo what started it. In every other
// case the earlier child is settled if it still waits, leaving its send to run
// on its own, and forgotten.
func (s *Server) startChild(id, parentID string, awaitParent bool, start, received time.Time) {
	now := s.now()
	c := s.children
	c.mu.Lock()
	defer c.mu.Unlock()
	starts := awaitParent && parentID != ""
	old := c.sessions[id]
	if old != nil && !starts && (parentID == "" || parentID == old.parentID) {
		old.lastSeen = now
		return
	}
	if old != nil && old.waiting {
		c.settling.Add(1)
		go s.finish(s.take(old))
	}
	delete(c.sessions, id)
	if !starts {
		return
	}
	ch := &child{parentID: parentID, start: start, lastSeen: now, waiting: !c.closed}
	c.sessions[id] = ch
	if c.closed {
		ch.parentPromptID, ch.parentSkill = s.workAt(parentID, start)
		return
	}
	s.after(settleAfter-now.Sub(received), func() { s.settle(ch) })
}

// settle settles ch and forwards its rows, unless something else settled it.
func (s *Server) settle(ch *child) {
	c := s.children
	c.mu.Lock()
	if !ch.waiting {
		c.mu.Unlock()
		return
	}
	c.settling.Add(1)
	b := s.take(ch)
	c.mu.Unlock()
	s.finish(b)
}

// take settles the waiting children chs and returns their rows, stamped. The
// caller holds children.mu, so a row is either held before the take or meets
// a settled child.
func (s *Server) take(chs ...*child) *settlement {
	b := &settlement{}
	for _, ch := range chs {
		ch.waiting = false
		ch.parentPromptID, ch.parentSkill = s.workAt(ch.parentID, ch.start)
		for i := range ch.held {
			ch.stamp(&ch.held[i])
		}
		b.rows = append(b.rows, ch.held...)
		ch.held = nil
	}
	s.children.underway[b] = struct{}{}
	return b
}

// workAt returns the prompt the main agent's work at the time belongs to and
// its skill, nil where unknown: when the parent's labels were evicted or a restart
// lost them, a prompt opened after at never stands in. A registration does not say which agent started
// the child, so the child counts as started by the main agent.
func (s *Server) workAt(sessionID string, at time.Time) (promptID, skill *string) {
	id, ok := s.labels.promptAt(sessionID, at)
	if !ok {
		return nil, nil
	}
	id, active := s.labels.origin(sessionID, work{promptID: id, at: at})
	return &id, optional(active)
}

// finish forwards the rows of a settlement begun before Shutdown closed the
// children, and marks it ended.
func (s *Server) finish(b *settlement) {
	defer s.children.settling.Done()
	s.forwardSettled(b)
}

// forwardSettled forwards b's rows and counts those let go. Their exporter was
// answered already, so a row that is neither held nor answered by ingest is
// counted lost here or nowhere. Once settleCtx has ended the Outbox still takes
// the rows, and only a send fails. When abandon counted b lost before it ended,
// that count is taken back and what became of the rows is counted instead.
func (s *Server) forwardSettled(b *settlement) {
	delta := s.stageSettled(firstOfEachID(b.rows))
	c := s.children
	c.mu.Lock()
	delete(c.underway, b)
	delta.LostRows -= int64(b.lost)
	c.mu.Unlock()
	s.count(delta)
}

// stageSettled forwards rows, up to settleAttempts times while no batch is
// written, and returns the counts of the last attempt. A send that failed is not
// repeated. An attempt that returns once settleCtx has ended is the last, and a
// pause settleCtx ends is followed by one more. A row too large for the Outbox
// is logged to rejected.log by each attempt and counted once.
func (s *Server) stageSettled(rows []usagerow.Row) usagestate.Counters {
	for attempt := 1; ; attempt++ {
		var delta usagestate.Counters
		status, res := s.forward(s.settleCtx, rows, &delta)
		if status == http.StatusOK || res.NotHeld != 0 || res.Staged != 0 {
			// forward counts the rows of a failed send itself.
			return delta
		}
		if attempt == settleAttempts || s.settleCtx.Err() != nil {
			// A Stage that failed before it wrote a batch let go of no row but
			// the rejected ones: what it reports as dropped is either still
			// pending or lost here.
			delta.OverflowDrops -= int64(res.Dropped)
			delta.LostRows += int64(len(rows) - res.Skipped - res.Rejected)
			return delta
		}
		select {
		case <-s.settleCtx.Done():
		case <-time.After(s.settlePause):
		}
	}
}

// settleAll waits for the settlements under way, then forwards the rows of
// every waiting child, settled with what is known, in one call. When ctx ends
// first it cancels the sends, which leaves the Outbox as the only place for the
// rows not yet forwarded, waits abandonAfter for the settlements to end,
// abandons those that have not and returns ctx's error.
func (s *Server) settleAll(ctx context.Context) error {
	if ctx.Err() != nil {
		s.stopSettling()
	}
	s.settleLast()
	c := s.children
	select {
	case <-c.done:
		return ctx.Err()
	case <-ctx.Done():
	}
	s.stopSettling()
	select {
	case <-c.done:
	case <-time.After(s.abandonAfter):
		s.abandon()
	}
	return ctx.Err()
}

// settleLast closes the children and settles every waiting one. Their rows are
// forwarded in one call once the settlements under way have ended, without
// settleLast waiting for it. Only the first call does anything.
func (s *Server) settleLast() {
	c := s.children
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	c.closed = true
	var waiting []*child
	for _, ch := range c.sessions {
		if ch.waiting {
			waiting = append(waiting, ch)
		}
	}
	last := s.take(waiting...)
	go func() {
		defer close(c.done)
		c.settling.Wait()
		s.forwardSettled(last)
	}()
}

// abandon counts the rows of every settlement still under way as lost. The
// process may exit before such a settlement ends; one that does end corrects
// the count.
func (s *Server) abandon() {
	c := s.children
	c.mu.Lock()
	var rows []usagerow.Row
	for b := range c.underway {
		counted := len(rows)
		rows = firstOfEachID(append(rows, b.rows...))
		b.lost = len(rows) - counted
	}
	clear(c.underway)
	c.mu.Unlock()
	s.count(usagestate.Counters{LostRows: int64(len(rows))})
}

// place keeps the rows of waiting children and returns the others, those of
// settled children stamped. It marks the children among seen as seen at now.
//
// A row that names another parent than its child does was mapped under another
// registration of the session, and is returned unstamped: the child's prompt
// and skill are not those it was started from.
func (c *children) place(rows []usagerow.Row, seen map[string]usagestate.Session, now time.Time) []usagerow.Row {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id := range seen {
		if ch := c.sessions[id]; ch != nil {
			ch.lastSeen = now
		}
	}
	var out []usagerow.Row
	for _, r := range rows {
		ch := c.sessions[r.SessionID]
		if ch != nil && r.ParentSessionID != nil && *r.ParentSessionID == ch.parentID {
			if ch.waiting {
				ch.held = append(ch.held, r)
				continue
			}
			ch.stamp(&r)
		}
		out = append(out, r)
	}
	return out
}

// evict drops every settled child last seen usagestate.SessionIdle or more
// before now.
func (c *children) evict(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, ch := range c.sessions {
		if !ch.waiting && now.Sub(ch.lastSeen) >= usagestate.SessionIdle {
			delete(c.sessions, id)
		}
	}
}
