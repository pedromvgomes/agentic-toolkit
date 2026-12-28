package sourcestore

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
)

// Prober reads what a remote offers beyond a lockfile pin: the tags and
// branches it advertises, when a tag became usable, and which commit of a
// branch is old enough to move to. It never writes a lockfile and never
// resolves a source for rendering; the only thing it puts in the cache is a
// candidate commit handed to Fetch, under the same layout the providers use.
//
// Dates are commit and tagger dates, which the author of the commit or tag
// sets. They are not push times: a commit made long ago and pushed today, or any
// tag placed on an old commit, reads as old and passes any age check.
type Prober struct {
	cache *Cache
}

// NewProber returns a prober that fetches candidates into cache.
func NewProber(cache *Cache) *Prober {
	return &Prober{cache: cache}
}

// TransportURL returns repoURL as git is given it: the form every probe and
// fetch contacts, so a check on where a url points reads the same url.
func TransportURL(repoURL string) string {
	return gitTransportURL(repoURL)
}

// RemoteRef is one advertised ref of a remote.
type RemoteRef struct {
	// Name is the ref without its refs/tags/ or refs/heads/ prefix.
	Name string
	// SHA is the commit the ref points at. An annotated tag is peeled, so
	// the SHA is what a fetch of the tag checks out, never the tag object.
	SHA string
}

// RemoteRefs is what a remote advertises, each list sorted by name.
type RemoteRefs struct {
	Tags  []RemoteRef
	Heads []RemoteRef
}

// Lookup finds the tag or branch a ref stands for, short or qualified
// (`heads/main`, `refs/tags/v1.0.0`), in the order git resolves a ref name,
// and returns its name without the refs/tags/ or refs/heads/ prefix.
func (r RemoteRefs) Lookup(ref string) (name string, branch, ok bool) {
	for _, full := range fullNames(ref) {
		if name, cut := strings.CutPrefix(full, "refs/tags/"); cut && advertised(r.Tags, name) {
			return name, false, true
		}
		if name, cut := strings.CutPrefix(full, "refs/heads/"); cut && advertised(r.Heads, name) {
			return name, true, true
		}
	}
	return "", false, false
}

func advertised(refs []RemoteRef, name string) bool {
	return slices.ContainsFunc(refs, func(r RemoteRef) bool { return r.Name == name })
}

// ListRefs lists the tags and branches url advertises. url may carry an
// in-repo path after `.git/`; only the repository half is contacted.
func (p *Prober) ListRefs(url string) (RemoteRefs, error) {
	repoURL, _ := splitURL(url)
	if err := checkRemoteURL(repoURL); err != nil {
		return RemoteRefs{}, err
	}
	out, err := runProbeGit(p.cache.ctx, "", "ls-remote", "--tags", "--heads", "--", gitTransportURL(repoURL))
	if err != nil {
		return RemoteRefs{}, fmt.Errorf("ls-remote %s: %w", repoURL, err)
	}
	return parseRemoteRefs(out), nil
}

// DefaultBranch returns the branch name url's HEAD points at. It fails when
// the remote advertises no symbolic HEAD, which leaves no branch to name.
func (p *Prober) DefaultBranch(url string) (string, error) {
	repoURL, _ := splitURL(url)
	_, branch, _, err := gitResolveRef(p.cache.ctx, repoURL, "")
	if err != nil {
		return "", fmt.Errorf("resolve default branch of %s: %w", repoURL, err)
	}
	if branch == "" {
		return "", fmt.Errorf("%s advertises no default branch", repoURL)
	}
	return branch, nil
}

// parseRemoteRefs reads `ls-remote --tags --heads` output. A peeled
// `<tag>^{}` line replaces its tag's object SHA with the commit, whichever
// order the two lines arrive in.
func parseRemoteRefs(out string) RemoteRefs {
	objects := map[string]string{}
	peeled := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		if name, ok := strings.CutSuffix(fields[1], "^{}"); ok {
			peeled[name] = fields[0]
			continue
		}
		objects[fields[1]] = fields[0]
	}
	var refs RemoteRefs
	for full, sha := range objects {
		if commit, ok := peeled[full]; ok {
			sha = commit
		}
		if name, ok := strings.CutPrefix(full, "refs/tags/"); ok {
			refs.Tags = append(refs.Tags, RemoteRef{Name: name, SHA: sha})
		} else if name, ok := strings.CutPrefix(full, "refs/heads/"); ok {
			refs.Heads = append(refs.Heads, RemoteRef{Name: name, SHA: sha})
		}
	}
	byName := func(rs []RemoteRef) {
		slices.SortFunc(rs, func(a, b RemoteRef) int { return strings.Compare(a.Name, b.Name) })
	}
	byName(refs.Tags)
	byName(refs.Heads)
	return refs
}

// TagDate is when a tag's commit was made and, for an annotated tag, when
// the tag itself was.
type TagDate struct {
	// SHA is the commit the tag points at.
	SHA string
	// Committed is the commit's committer date.
	Committed time.Time
	// Tagged is the annotated tag's tagger date. It is zero for a
	// lightweight tag, which has no date of its own.
	Tagged time.Time
}

// Date is the tag's age reference: the later of its commit date and its
// tagger date. An annotated tag placed on an old commit is as young as the
// tag; a tag dated before its commit is as young as the commit.
func (d TagDate) Date() time.Time {
	if d.Tagged.After(d.Committed) {
		return d.Tagged
	}
	return d.Committed
}

// DateTag dates one tag; see DateTags.
func (p *Prober) DateTag(url, tag string) (TagDate, error) {
	dates, err := p.DateTags(url, []string{tag})
	if err != nil {
		return TagDate{}, err
	}
	d, ok := dates[tag]
	if !ok {
		return TagDate{}, fmt.Errorf("tag %q of %s does not point at a commit", tag, url)
	}
	return d, nil
}

// DateTags fetches every tag from url in one fetch at depth 1, without blobs,
// into a single scratch repository removed before returning, and reads each
// tag's dates from the objects fetched. Nothing is cached: a tag that turns
// out to be too young is dated again on the next probe. The result is keyed
// by tag name. A tag that does not peel to a commit has no entry.
func (p *Prober) DateTags(url string, tags []string) (map[string]TagDate, error) {
	repoURL, _ := splitURL(url)
	dates := make(map[string]TagDate, len(tags))
	if len(tags) == 0 {
		return dates, nil
	}
	err := p.withScratch(repoURL, func(dir string) error {
		args := []string{"--depth", "1"}
		for _, tag := range tags {
			local := "refs/tags/" + tag
			args = append(args, "+"+local+":"+local)
		}
		if err := fetchBlobless(p.cache.ctx, dir, args...); err != nil {
			return fmt.Errorf("fetch %d tags from %s: %w", len(tags), repoURL, err)
		}
		for _, tag := range tags {
			d, err := readTagDate(p.cache.ctx, dir, repoURL, tag)
			if errors.Is(err, errNotCommit) {
				continue
			}
			if err != nil {
				return err
			}
			dates[tag] = d
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return dates, nil
}

// errNotCommit marks a tag whose target is not a commit, such as a tag of a
// tree or blob.
var errNotCommit = errors.New("tag does not point at a commit")

// readTagDate reads tag's dates and commit from the scratch repository dir.
func readTagDate(ctx context.Context, dir, repoURL, tag string) (TagDate, error) {
	var d TagDate
	local := "refs/tags/" + tag
	out, err := runProbeGit(ctx, dir, "for-each-ref",
		"--format=%(objecttype) %(taggerdate:unix) %(*committerdate:unix) %(committerdate:unix)", local)
	if err != nil {
		return d, err
	}
	fields := strings.Fields(out)
	var committed, tagged string
	switch {
	case len(fields) == 3 && fields[0] == "tag":
		tagged, committed = fields[1], fields[2]
	case len(fields) == 2 && fields[0] == "tag":
		// An annotated tag with no tagger line carries no date of its own.
		committed = fields[1]
	case len(fields) == 2 && fields[0] == "commit":
		committed = fields[1]
	default:
		return d, fmt.Errorf("tag %q from %s: %w: %q", tag, repoURL, errNotCommit, strings.TrimSpace(out))
	}
	if d.Committed, err = unixTime(committed); err != nil {
		return d, err
	}
	if tagged != "" {
		if d.Tagged, err = unixTime(tagged); err != nil {
			return d, err
		}
	}
	sha, err := runProbeGit(ctx, dir, "rev-parse", local+"^{commit}")
	if err != nil {
		return d, err
	}
	d.SHA = strings.TrimSpace(sha)
	return d, nil
}

// BranchCandidate is a branch's head and the commit on it a move may go to.
type BranchCandidate struct {
	// Head is the branch's current commit, HeadCommitted its committer date.
	Head          string
	HeadCommitted time.Time
	// SHA is the newest commit on the branch's first-parent line whose
	// committer date is at or before the cutoff, Committed its date. Both
	// are zero when no commit on that line is old enough.
	SHA       string
	Committed time.Time
	// LockedCommitted is the committer date of the locked commit passed to
	// FindBranchCandidate, zero when none was given or the fetched branch
	// does not contain it.
	LockedCommitted time.Time
	// LockedDiverged reports that the locked commit and SHA lie on different
	// lines: SHA does not descend from the locked commit, and the locked commit
	// does not descend from SHA. A branch force-pushed away from the locked
	// commit is such a branch, and moving to SHA would move the lock backwards
	// or sideways. It is false when SHA is empty.
	LockedDiverged bool
}

// branchWindows are how far before the cutoff each successive fetch of a
// branch reaches. A commit's date need not be monotone along first parents,
// so the first window keeps a margin before the cutoff; a branch quiet for
// longer than a window is deepened rather than fetched whole at the start.
var branchWindows = []time.Duration{
	14 * 24 * time.Hour,
	90 * 24 * time.Hour,
	365 * 24 * time.Hour,
	5 * 365 * 24 * time.Hour,
}

// FindBranchCandidate fetches branch from url without blobs or tags into a
// scratch repository removed before returning, and picks the newest commit
// on its first-parent line committed at or before cutoff. Following first
// parents only keeps to commits the branch itself pointed at: a commit made
// on a side branch and merged later is never a candidate, however old its
// date. The fetch reaches back only as far as a window before the cutoff and
// deepens while no commit on the line is old enough, so its cost follows the
// branch's recent history rather than all of it; a host that refuses the blob
// filter gets the unfiltered branch, still within the window, and a host that
// refuses date-bounded fetches gets the whole branch.
// locked, when not empty, is the commit a move starts from: its date is
// reported so a caller can refuse a candidate that is not newer than it. A
// locked commit older than the fetched window is not contained, which only
// happens when the candidate is newer than it. The fetch is deepened to the
// whole branch to tell that apart from a locked commit the branch no longer
// contains, which is reported as LockedDiverged.
func (p *Prober) FindBranchCandidate(url, branch, locked string, cutoff time.Time) (BranchCandidate, error) {
	repoURL, _ := splitURL(url)
	var c BranchCandidate
	if locked != "" && !lockfile.IsCommitSHA(locked) {
		return c, fmt.Errorf("locked commit %q is not a full commit SHA", locked)
	}
	err := p.withScratch(repoURL, func(dir string) error {
		local := "refs/heads/" + branch
		refspec := "+" + local + ":" + local
		if err := findBranchCandidate(p.cache.ctx, dir, local, refspec, branch, repoURL, locked, cutoff, &c); err != nil {
			return err
		}
		return checkLockedLine(p.cache.ctx, dir, refspec, locked, &c)
	})
	return c, err
}

// findBranchCandidate fills c from branch fetched into dir, deepening the
// fetch until a commit old enough for cutoff appears.
func findBranchCandidate(ctx context.Context, dir, local, refspec, branch, repoURL, locked string, cutoff time.Time, c *BranchCandidate) error {
	for _, w := range branchWindows {
		since := "--shallow-since=@" + strconv.FormatInt(cutoff.Add(-w).Unix(), 10)
		if err := fetchBlobless(ctx, dir, since, refspec); err != nil {
			// A head older than the window selects no commits, which git
			// reports as a failure; the next window reaches further.
			continue
		}
		found, err := readBranchCandidate(ctx, dir, local, locked, cutoff, c)
		if err != nil {
			return err
		}
		if found || !isShallow(ctx, dir) {
			return nil
		}
	}
	args := []string{refspec}
	if isShallow(ctx, dir) {
		args = append([]string{"--unshallow"}, args...)
	}
	if err := fetchBlobless(ctx, dir, args...); err != nil {
		return fmt.Errorf("fetch branch %q from %s: %w", branch, repoURL, err)
	}
	_, err := readBranchCandidate(ctx, dir, local, locked, cutoff, c)
	return err
}

// checkLockedLine sets c.LockedDiverged. The locked commit is looked for in
// the history already fetched; when it is not an ancestor of the candidate
// there, the branch is fetched whole and the question asked again, because a
// shallow fetch cannot tell a locked commit older than the window from one
// the branch dropped.
func checkLockedLine(ctx context.Context, dir, refspec, locked string, c *BranchCandidate) error {
	if locked == "" || c.SHA == "" || locked == c.SHA || isAncestor(ctx, dir, locked, c.SHA) {
		return nil
	}
	if isAncestor(ctx, dir, c.SHA, locked) {
		// The window already holds both commits and the locked one is ahead of
		// the candidate, as a branch locked inside the cooldown is; deepening
		// would fetch the whole history to learn what this shows. Its date was
		// read with the candidate.
		return nil
	}
	if isShallow(ctx, dir) {
		if err := fetchBlobless(ctx, dir, "--unshallow", refspec); err != nil {
			return fmt.Errorf("deepen branch to place locked commit: %w", err)
		}
		if _, d, err := commitAndDate(ctx, dir, locked+"^{commit}"); err == nil {
			c.LockedCommitted = d
		}
		if isAncestor(ctx, dir, locked, c.SHA) {
			return nil
		}
	}
	c.LockedDiverged = !isAncestor(ctx, dir, c.SHA, locked)
	return nil
}

// isAncestor reports whether ancestor is reachable from descendant in dir. A
// commit dir does not hold is not an ancestor of anything.
func isAncestor(ctx context.Context, dir, ancestor, descendant string) bool {
	_, err := runProbeGit(ctx, dir, "merge-base", "--is-ancestor", "--end-of-options", ancestor, descendant)
	return err == nil
}

// isShallow reports whether the repository at dir lacks part of the history
// of what it fetched.
func isShallow(ctx context.Context, dir string) bool {
	out, err := runProbeGit(ctx, dir, "rev-parse", "--is-shallow-repository")
	return err == nil && strings.TrimSpace(out) == "true"
}

// readBranchCandidate fills c from the fetched branch local in dir and
// reports whether a commit old enough for cutoff was found on its
// first-parent line.
func readBranchCandidate(ctx context.Context, dir, local, locked string, cutoff time.Time, c *BranchCandidate) (bool, error) {
	head, headDate, err := commitAndDate(ctx, dir, local)
	if err != nil {
		return false, err
	}
	c.Head, c.HeadCommitted = head, headDate
	if locked != "" {
		if _, d, err := commitAndDate(ctx, dir, locked+"^{commit}"); err == nil {
			c.LockedCommitted = d
		}
	}
	out, err := runProbeGit(ctx, dir, "rev-list", "-1", "--first-parent",
		"--before=@"+strconv.FormatInt(cutoff.Unix(), 10), "--end-of-options", local)
	if err != nil {
		return false, err
	}
	sha := strings.TrimSpace(out)
	if sha == "" {
		return false, nil
	}
	_, date, err := commitAndDate(ctx, dir, sha)
	if err != nil {
		return false, err
	}
	c.SHA, c.Committed = sha, date
	return true, nil
}

// DateCommit returns the committer date of the commit sha of url, fetching it
// into the cache when it is not there yet.
func (p *Prober) DateCommit(url, sha string) (time.Time, error) {
	if _, err := p.Fetch(url, sha, sha); err != nil {
		return time.Time{}, err
	}
	repoURL, _ := splitURL(url)
	_, date, err := commitAndDate(p.cache.ctx, p.cache.shaDir(repoURL, sha), sha)
	return date, err
}

// Fetch returns the tree of sha in url, fetching it into the cache when it
// is not there yet. ref is the tag or branch sha was found under, and is
// what the fetch falls back to when the host will not serve sha directly.
// The returned fs.FS is rooted at url's in-repo path, as a provider's is.
func (p *Prober) Fetch(url, ref, sha string) (fs.FS, error) {
	repoURL, subPath := splitURL(url)
	if !p.cache.has(repoURL, sha) {
		if err := gitFetch(p.cache.ctx, repoURL, ref, sha, p.cache.shaDir(repoURL, sha)); err != nil {
			return nil, err
		}
	}
	return p.cache.open(repoURL, sha, subPath)
}

// withScratch runs fn in an empty bare repository whose origin is repoURL,
// and removes the repository afterwards whatever fn returns.
func (p *Prober) withScratch(repoURL string, fn func(dir string) error) error {
	if err := checkRemoteURL(repoURL); err != nil {
		return err
	}
	dir, err := p.cache.scratchDir()
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir) // #nosec G104 -- best-effort removal of a scratch repo nothing reads again
	if _, err := runProbeGit(p.cache.ctx, dir, "init", "--quiet", "--bare"); err != nil {
		return err
	}
	if _, err := runProbeGit(p.cache.ctx, dir, "remote", "add", "origin", "--", gitTransportURL(repoURL)); err != nil {
		return err
	}
	return fn(dir)
}

// commitAndDate resolves rev to a commit and its committer date.
func commitAndDate(ctx context.Context, dir, rev string) (string, time.Time, error) {
	out, err := runProbeGit(ctx, dir, "log", "-1", "--format=%H %ct", "--end-of-options", rev)
	if err != nil {
		return "", time.Time{}, err
	}
	fields := strings.Fields(out)
	if len(fields) != 2 {
		return "", time.Time{}, fmt.Errorf("read commit %q: unexpected output %q", rev, strings.TrimSpace(out))
	}
	date, err := unixTime(fields[1])
	if err != nil {
		return "", time.Time{}, err
	}
	return fields[0], date, nil
}

// unixTime parses git's `:unix` date form into a UTC time.
func unixTime(s string) (time.Time, error) {
	secs, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse git date %q: %w", s, err)
	}
	return time.Unix(secs, 0).UTC(), nil
}
