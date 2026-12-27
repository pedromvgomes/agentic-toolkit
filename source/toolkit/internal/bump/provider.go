package bump

import (
	"cmp"
	"fmt"
	"io/fs"
	neturl "net/url"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourceref"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
)

// Prober is what a comparison reads from a remote beyond the lockfile. A
// *sourcestore.Prober satisfies it.
type Prober interface {
	ListRefs(url string) (sourcestore.RemoteRefs, error)
	DefaultBranch(url string) (string, error)
	DateTag(url, tag string) (sourcestore.TagDate, error)
	DateTags(url string, tags []string) (map[string]sourcestore.TagDate, error)
	FindBranchCandidate(url, branch, locked string, cutoff time.Time) (sourcestore.BranchCandidate, error)
	DateCommit(url, sha string) (time.Time, error)
	Fetch(url, ref, sha string) (fs.FS, error)
}

// Move is the one lock row a comparison moves, and where it moves to.
type Move struct {
	// URL and Ref are the lock row's.
	URL string
	Ref string
	// CandidateRef and CandidateSHA are what the row would hold after the
	// move. For a branch CandidateRef equals Ref.
	CandidateRef string
	CandidateSHA string
	// Waiting reports that the candidate is still inside the cooldown. Nothing
	// has vouched for its content yet, so a source only it introduces is not
	// contacted: the comparison reports its url and ref instead.
	Waiting bool
}

// UnfetchedError is returned for a source a candidate introduces and no lock
// row covers, when the candidate is still inside the cooldown or the source
// is a repository no lock row pins. Resolving it would run
// ls-remote, fetch and clone, over whatever transport the url names and with
// the operator's credentials, on the say-so of unreviewed content. A
// candidate's age is its author's to set, so age alone never vouches for the
// origin it names.
type UnfetchedError struct {
	URL string
	Ref string
}

func (e *UnfetchedError) Error() string {
	return fmt.Sprintf("%s@%s is introduced by a candidate version and was not fetched", e.URL, e.Ref)
}

// ReachStatus is a live-resolved source's own standing under the cooldown.
type ReachStatus string

const (
	// ReachEligible means the version is at least as old as the cooldown.
	ReachEligible ReachStatus = "eligible"
	// ReachWaiting means the version is younger than the cooldown; it
	// becomes eligible at Reached.EligibleAt.
	ReachWaiting ReachStatus = "waiting"
)

// Reached is a source no lock row covers, resolved live the way `agtk lock`
// would pin it: a tag to the commit it points at, a branch to its head, a
// commit SHA to itself.
type Reached struct {
	URL string
	Ref string
	SHA string
	// Branch reports that Ref is a branch rather than a tag.
	Branch bool
	// Date is the version's age reference: a tag's (the later of its commit
	// and annotated-tag dates), or the committer date of a branch head or of
	// the commit a SHA names.
	Date       time.Time
	EligibleAt time.Time
	Status     ReachStatus
}

// Live resolves the sources no lock row covers. One Live is shared by both
// sides of a comparison, so a row-less source resolves to the same commit on
// each and is probed once.
type Live struct {
	prober   Prober
	now      time.Time
	cooldown time.Duration
	refs     map[string]sourcestore.RemoteRefs
	reached  map[srcKey]Reached
}

// NewLive returns a Live that judges what it resolves against now and
// cooldown.
func NewLive(prober Prober, now time.Time, cooldown time.Duration) *Live {
	return &Live{
		prober:   prober,
		now:      now,
		cooldown: cooldown,
		refs:     map[string]sourcestore.RemoteRefs{},
		reached:  map[srcKey]Reached{},
	}
}

// has reports whether the source has already been resolved.
func (l *Live) has(url, ref string) bool {
	_, ok := l.reached[srcKey{URL: url, Ref: ref}]
	return ok
}

// resolve resolves a source no lock row covers. A source written without a
// ref resolves to the head of the remote's default branch, reported under
// that branch's name.
func (l *Live) resolve(url, ref string) (Reached, error) {
	key := srcKey{URL: url, Ref: ref}
	if r, ok := l.reached[key]; ok {
		return r, nil
	}
	if ref == "" {
		branch, err := l.prober.DefaultBranch(url)
		if err != nil {
			return Reached{}, err
		}
		r, err := l.resolve(url, branch)
		if err != nil {
			return Reached{}, err
		}
		l.reached[key] = r
		return r, nil
	}
	refs, ok := l.refs[url]
	if !ok {
		var err error
		if refs, err = l.prober.ListRefs(url); err != nil {
			return Reached{}, err
		}
		l.refs[url] = refs
	}
	r := Reached{URL: url, Ref: ref}
	switch {
	case lockfile.IsCommitSHA(ref):
		date, err := l.prober.DateCommit(url, ref)
		if err != nil {
			return Reached{}, err
		}
		r.SHA, r.Date = ref, date
	case hasRef(refs.Tags, ref):
		d, err := l.prober.DateTag(url, ref)
		if err != nil {
			return Reached{}, err
		}
		r.SHA, r.Date = d.SHA, d.Date()
	case hasRef(refs.Heads, ref):
		c, err := l.prober.FindBranchCandidate(url, ref, "", l.now.Add(-l.cooldown))
		if err != nil {
			return Reached{}, err
		}
		r.SHA, r.Date, r.Branch = c.Head, c.HeadCommitted, true
	default:
		return Reached{}, fmt.Errorf("%s advertises no tag or branch %q", url, ref)
	}
	r.EligibleAt = eligibleAt(r.Date, l.cooldown)
	r.Status = ReachWaiting
	if Eligible(r.Date, l.now, l.cooldown) {
		r.Status = ReachEligible
	}
	l.reached[key] = r
	return r, nil
}

func hasRef(refs []sourcestore.RemoteRef, name string) bool {
	for _, r := range refs {
		if r.Name == name {
			return true
		}
	}
	return false
}

// Provider is the resolver.SourceProvider one side of a comparison resolves
// through. A source matching the Move's lock row gets the candidate commit,
// reported under the candidate ref; any other source with a lock row goes to
// the frozen provider; a source with no lock row is resolved live, unless the Move
// is waiting or the source is a repository no lock row pins, and the shared
// Live has not already resolved it, in which case it is refused with an
// *UnfetchedError. With no
// Move it is the base side: every lock row frozen.
type Provider struct {
	frozen resolver.SourceProvider
	live   *Live
	move   *Move
	rows   map[srcKey]lockfile.ResolvedSource
	byURL  map[string][]lockfile.ResolvedSource

	// requested maps what the resolver asked for to the key it resolved to,
	// resolved maps that key to its filesystem, and liveKeys lists the keys
	// that were resolved live.
	requested map[srcKey]srcKey
	resolved  map[srcKey]fs.FS
	liveKeys  map[srcKey]bool
	// lockedRows are the lock rows the resolution asked for, whichever
	// provider served them.
	lockedRows map[srcKey]lockfile.ResolvedSource
}

// NewProvider returns the provider for one side of a comparison. move is nil
// for the base side.
func NewProvider(frozen resolver.SourceProvider, lock *lockfile.Lockfile, live *Live, move *Move) *Provider {
	p := &Provider{
		frozen:    frozen,
		live:      live,
		move:      move,
		rows:      map[srcKey]lockfile.ResolvedSource{},
		byURL:     map[string][]lockfile.ResolvedSource{},
		requested: map[srcKey]srcKey{},
		resolved:  map[srcKey]fs.FS{},
		liveKeys:  map[srcKey]bool{},

		lockedRows: map[srcKey]lockfile.ResolvedSource{},
	}
	if lock != nil {
		for _, s := range lock.Sources {
			p.rows[srcKey{URL: s.URL, Ref: s.Ref}] = s
			p.byURL[s.URL] = append(p.byURL[s.URL], s)
		}
	}
	return p
}

// Provide resolves s as described on Provider.
func (p *Provider) Provide(s sourceref.Source) (fs.FS, resolver.ResolvedRef, error) {
	fsys, rr, isLive, err := p.provide(s)
	if err != nil {
		return nil, resolver.ResolvedRef{}, err
	}
	fsys = guardLinks(fsys)
	key := srcKey{URL: s.URL, Ref: rr.Ref}
	p.requested[srcKey{URL: s.URL, Ref: s.Ref}] = key
	p.resolved[key] = fsys
	if isLive {
		p.liveKeys[key] = true
	} else if row, ok := p.lookup(s); ok {
		p.lockedRows[srcKey{URL: row.URL, Ref: row.Ref}] = row
	}
	return fsys, rr, nil
}

func (p *Provider) provide(s sourceref.Source) (fs.FS, resolver.ResolvedRef, bool, error) {
	row, locked := p.lookup(s)
	if locked && p.move != nil && row.URL == p.move.URL && row.Ref == p.move.Ref {
		fsys, err := p.live.prober.Fetch(s.URL, p.move.CandidateRef, p.move.CandidateSHA)
		if err != nil {
			return nil, resolver.ResolvedRef{}, false, err
		}
		return fsys, resolver.ResolvedRef{Ref: p.move.CandidateRef, SHA: p.move.CandidateSHA}, false, nil
	}
	if locked {
		fsys, rr, err := p.frozen.Provide(s)
		return fsys, rr, false, err
	}
	if p.move != nil && !p.live.has(s.URL, s.Ref) && (p.move.Waiting || !p.pinnedOrigin(s.URL)) {
		return nil, resolver.ResolvedRef{}, false, &UnfetchedError{URL: s.URL, Ref: s.Ref}
	}
	r, err := p.live.resolve(s.URL, s.Ref)
	if err != nil {
		return nil, resolver.ResolvedRef{}, false, err
	}
	fsys, err := p.live.prober.Fetch(s.URL, r.Ref, r.SHA)
	if err != nil {
		return nil, resolver.ResolvedRef{}, false, err
	}
	return fsys, resolver.ResolvedRef{Ref: r.Ref, SHA: r.SHA}, true, nil
}

// pinnedOrigin reports whether url is the repository of some lock row. A
// source at any other repository is never contacted on a candidate's word,
// even on a host a row pins: the operator's credentials may read repositories
// the consumer never chose.
func (p *Provider) pinnedOrigin(url string) bool {
	if _, ok := originOf(url); !ok {
		return false
	}
	for _, row := range p.rows {
		if row.URL == url {
			return true
		}
	}
	return false
}

// originOf returns the lower-cased scheme and host of a source url as
// sourcestore.TransportURL rewrites it, so the origin is the one git contacts.
// After the rewrite a url is either a URI or the scp-like user@host:path; a
// scheme-less host/path has been given an https scheme. A file:// url has no
// host to trust, so its origin is the whole url and only a lock row at that
// same repository pins it. It reports false for a url with no host, and for a
// url git and curl could read a different host from than this does: one
// holding '?', '#', a backslash or whitespace, or whose parsed host differs
// from the authority's own host part.
func originOf(url string) (string, bool) {
	url = sourcestore.TransportURL(url)
	if strings.ContainsAny(url, "?#\\") || strings.ContainsFunc(url, unicode.IsSpace) {
		return "", false
	}
	if scheme, rest, ok := strings.Cut(url, "://"); ok {
		return uriOrigin(url, strings.ToLower(scheme), rest)
	}
	return scpOrigin(url)
}

// uriOrigin is originOf for a url written scheme://authority/path, rest being
// everything after the scheme.
func uriOrigin(url, scheme, rest string) (string, bool) {
	if scheme == "file" {
		return url, true
	}
	u, err := neturl.Parse(url)
	if err != nil {
		return "", false
	}
	auth, _, _ := strings.Cut(rest, "/")
	auth = auth[strings.LastIndexByte(auth, '@')+1:]
	// The host as the authority spells it: a bracketed address up to its
	// closing bracket, otherwise everything before the last ':'.
	naive := auth
	if inner, ok := strings.CutPrefix(auth, "["); ok {
		naive, _, _ = strings.Cut(inner, "]")
	} else if tail := auth[strings.LastIndexByte(auth, ':')+1:]; tail != auth {
		naive = auth[:len(auth)-len(tail)-1]
	}
	host := u.Hostname()
	if !strings.EqualFold(host, naive) || host == "" {
		return "", false
	}
	return scheme + "://" + strings.ToLower(host), true
}

// scpOrigin is originOf for the scp-like user@host:path, which TransportURL
// leaves alone only when its '@' comes before any '/'. A form with no ':' in
// front of its first '/' names no host.
func scpOrigin(url string) (string, bool) {
	hostPart, _, ok := strings.Cut(url, ":")
	if !ok || strings.Contains(hostPart, "/") {
		return "", false
	}
	host := hostPart[strings.LastIndexByte(hostPart, '@')+1:]
	if host == "" {
		return "", false
	}
	return "ssh://" + strings.ToLower(host), true
}

// lookup finds s's lock row the way the frozen provider does: by exact
// (url, ref), or, for a source written without a ref, by the url's only row.
func (p *Provider) lookup(s sourceref.Source) (lockfile.ResolvedSource, bool) {
	if row, ok := p.rows[srcKey{URL: s.URL, Ref: s.Ref}]; ok {
		return row, true
	}
	if s.Ref == "" && len(p.byURL[s.URL]) == 1 {
		return p.byURL[s.URL][0], true
	}
	return lockfile.ResolvedSource{}, false
}

// Reached returns the sources this provider resolved live, sorted by url
// and ref.
func (p *Provider) Reached() []Reached {
	out := make([]Reached, 0, len(p.liveKeys))
	for k := range p.liveKeys {
		out = append(out, p.live.reached[k])
	}
	slices.SortFunc(out, func(a, b Reached) int {
		return cmp.Or(strings.Compare(a.URL, b.URL), strings.Compare(a.Ref, b.Ref))
	})
	return out
}

// LockedRows returns the lock rows this provider resolved a source to,
// sorted by url and ref. A row reached only through a stack another stack
// extends is listed here and not by Reached.
func (p *Provider) LockedRows() []lockfile.ResolvedSource {
	out := make([]lockfile.ResolvedSource, 0, len(p.lockedRows))
	for _, row := range p.lockedRows {
		out = append(out, row)
	}
	slices.SortFunc(out, func(a, b lockfile.ResolvedSource) int {
		return cmp.Or(strings.Compare(a.URL, b.URL), strings.Compare(a.Ref, b.Ref))
	})
	return out
}

// reachedLive reports the live resolution behind key, if key was resolved
// live through this provider.
func (p *Provider) reachedLive(key srcKey) (Reached, bool) {
	if !p.liveKeys[key] {
		return Reached{}, false
	}
	return p.live.reached[key], true
}

// srcKey identifies a source by url and ref.
type srcKey struct {
	URL string
	Ref string
}
