package cli

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"sync"
	"time"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/bump"
	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourceref"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
	"github.com/pedromvgomes/agentic-toolkit/internal/termsafe"
)

// BumpCheckProposedExitCode is the exit code of `agtk bump check` when at
// least one Pin has a version proposed. It stays clear of 2 (a usage error),
// 8 (`pr wait`'s action needed) and 10 (`update --check`).
const BumpCheckProposedExitCode = 11

// A Pin's statuses. check assigns the first that applies in the order error,
// waiting, upstream-only, proposed, unmanaged, floating, unchanged; the
// summary line counts them in pinStatusOrder.
const (
	pinError        = "error"
	pinProposed     = "proposed"
	pinWaiting      = "waiting"
	pinUpstreamOnly = "upstream-only"
	pinUnmanaged    = "unmanaged"
	pinFloating     = "floating"
	pinUnchanged    = "unchanged"
)

var pinStatusOrder = []string{pinError, pinProposed, pinWaiting, pinUpstreamOnly, pinUnmanaged, pinFloating, pinUnchanged}

// A Pin's flags. None of them changes the exit code.
const (
	flagMajor        = "major"
	flagRetagged     = "retagged"
	flagDiverged     = "diverged"
	flagShadowed     = "shadowed"
	flagExecutable   = "executable"
	flagLockOnly     = "lock-only"
	flagUpstreamOnly = "upstream-only"
	flagChildWaiting = "child-waiting"
)

const bumpCheckLong = "Reads the entry manifest and its lockfile and checks every locked source, a\n" +
	"Pin, against what its remote offers now. A tag that is a full semantic\n" +
	"version (v1.2.3, or pkg/v1.2.3, compared only within its prefix) is compared\n" +
	"with the newer tags, pre-releases only when the Pin is one; a branch with the\n" +
	"commits on it after the locked one. A version is proposed only when it is at\n" +
	"least bump.cooldown_days old (default 7; 0 disables the cooldown) and the\n" +
	"content resting on the Pin differs: the Definitions it provides, the files\n" +
	"their copy actions read, and the stack files read from it. Every other lock\n" +
	"row stays at its locked commit. A newer version still inside the cooldown is\n" +
	"reported waiting, with the date it becomes eligible.\n" +
	"\n" +
	"A tag's age is the later of its commit date and its annotated-tag date, and a\n" +
	"branch commit's age is its committer date. Whoever made the commit or the tag\n" +
	"sets those dates, not the push, so any tag, annotated ones included, can pass\n" +
	"the cooldown.\n" +
	"\n" +
	"Each Pin is reported with the first status that applies:\n" +
	"  error          the Pin could not be checked\n" +
	"  waiting        a newer version changes it and is still inside the cooldown\n" +
	"  upstream-only  a newer eligible version changes it, and only stacks outside\n" +
	"                 this repository reference the Pin\n" +
	"  proposed       a newer eligible version changes the content resting on it,\n" +
	"                 and a stack in this repository references the Pin\n" +
	"  unmanaged      the ref is a tag with no version order (stable, v4, v1.2)\n" +
	"                 or a commit SHA\n" +
	"  floating       the ref is a branch and no newer commit changes anything\n" +
	"  unchanged      nothing newer changes the content resting on it\n" +
	"and with flags: major; retagged (the remote's tag no longer points at the\n" +
	"locked commit); shadowed (another entry overrides a Definition the Pin\n" +
	"provides); executable (a changed or newly reached Definition is a hook, an MCP\n" +
	"server, a settings fragment or a skill carrying hooks, or a Definition whose\n" +
	"changed bundle or copied files include a non-markdown or executable file; the\n" +
	"flag is not complete, so review a change that raises none); lock-only (a branch\n" +
	"move, changing only the locked commit); upstream-only; child-waiting (a\n" +
	"source the newer version newly reaches is still inside the cooldown).\n" +
	"\n" +
	"When the entry manifest sets bump.catalog, every stack file under\n" +
	".agentic-toolkit/catalog/stacks/ (or, when that directory does not exist,\n" +
	"under a root stacks/ holding a .yaml or .yml file) and the Catalog are\n" +
	"scanned too, and each source they reach that no lock row covers joins the\n" +
	"report as a Pin: its ref is resolved live and judged the same way, against\n" +
	"each scanned stack that reaches it. A ref written without one is reported\n" +
	"under the default branch's name. Every scanned stack's root must be the\n" +
	"Catalog, or the check fails.\n" +
	"\n" +
	"Nothing is written to the repository, the lockfile or GitHub. Candidate\n" +
	"commits are fetched into the source cache.\n" +
	"\n" +
	"With --json, stdout is one object: {version, now, cooldown_days, pins,\n" +
	"skipped}, each pin carrying id (git:<url>@<ref>), status, url, ref, kind,\n" +
	"locked_sha, candidate_ref, candidate_sha, candidate_date, eligible_at, flags,\n" +
	"origins, changes, children, shadowed_definitions and executable, with\n" +
	"waiting, retag_sha and error when they apply. skipped lists each {path,\n" +
	"reason} under a root stacks/ the scan did not read as a stack. Dates are\n" +
	"RFC3339 in UTC.\n" +
	"\n" +
	"Exit codes:\n" +
	"  0   nothing is proposed\n" +
	"  11  at least one Pin is proposed\n" +
	"  1   the check could not finish; when a Pin errored, every other Pin is\n" +
	"      still reported"

func newBumpCheckSpec() *spec.Command {
	manifest := NewManifestFlags()
	cache := spec.StringFlag("cache", cacheFlagUsage)
	jsonOut := spec.BoolFlag("json", "emit machine-readable JSON output")
	nowFlag := spec.StringFlag("now", "the time ages are judged at, RFC3339 (default: the current time)")
	return &spec.Command{
		Name:        "check",
		Summary:     "Report every locked pin and whether a newer version of it is proposed",
		Description: bumpCheckLong,
		Flags:       append(manifest.Flags(), cache, jsonOut, nowFlag),
		FlagGroups:  []spec.FlagGroup{manifest.Group()},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			env, err := manifest.Env(inv)
			if err != nil {
				return err
			}
			now := time.Now().UTC()
			if v := nowFlag.Get(inv); v != "" {
				t, err := time.Parse(time.RFC3339, v)
				if err != nil {
					return fmt.Errorf("--now %q is not an RFC3339 time: %w", v, err)
				}
				now = t.UTC()
			}
			return codedExit(runBumpCheck(ctx, env, cache.Get(inv), now, jsonOut.Get(inv)))
		},
	}
}

// bumpChecker checks the Pins of one lockfile against one root, and, in
// catalog mode, the Pins no lock row covers against the roots that reach
// them. Its Live is shared by every Pin, so a remote is listed once and a
// row-less source resolves to the same commit for each.
type bumpChecker struct {
	cache *sourcestore.Cache
	live  *bump.Live
	// liveProber is what every Live of this check probes through. It answers
	// each lookup once however many Lives ask, so Lives resolving in parallel
	// and the shared live replaying their work make one round trip between them.
	liveProber bump.Prober
	// hashes shares the content hashed from a source between the roots that
	// select the same Definitions from it.
	hashes   *bump.HashCache
	now      time.Time
	cooldown time.Duration
	// catalog reports catalog mode; note is what the scan says about the
	// Catalog, "" when it says nothing; skipped are the root `stacks/` files
	// the scan did not read as a stack.
	catalog bool
	note    string
	skipped []bump.SkippedFile
	// consumer is the lockfile the repository commits, as opposed to the
	// per-root lockfiles catalog mode builds over it.
	consumer *lockfile.Lockfile
}

// bumpSide is one root Pins are compared against: the lockfile its
// comparisons freeze, the frozen provider over it, and the locked side they
// share.
type bumpSide struct {
	// name is how the root itself is reported among a Pin's origins.
	name   string
	root   bump.Root
	lock   *lockfile.Lockfile
	frozen *sourcestore.FrozenProvider
	base   *bump.Base
	// scanned reports a root the Catalog scan found; an error comparing
	// against it names it.
	scanned bool
}

func (c *bumpChecker) side(name string, root bump.Root, lock *lockfile.Lockfile, scanned bool) bumpSide {
	frozen := sourcestore.NewFrozenProvider(c.cache, lock)
	return bumpSide{name: name, root: root, lock: lock, frozen: frozen, base: bump.NewBase(root, lock, frozen, c.live, c.hashes), scanned: scanned}
}

// origin names a stack that references a Pin: the side's root by its name,
// any other by the identifier the resolver gives it.
func (s bumpSide) origin(id string) string {
	if id == "" {
		return s.name
	}
	return id
}

// pinJob is one Pin to check and the roots it is compared against. err is
// set when the Pin could not be resolved to a row at all.
type pinJob struct {
	row   lockfile.ResolvedSource
	sides []bumpSide
	err   error
}

// pinResult is what checking one Pin found.
type pinResult struct {
	row      lockfile.ResolvedSource
	status   string
	decision bump.Decision
	// candidate is the version whose content changed, nil when none did.
	// waitingOnly reports that it is the policy's waiting version.
	candidate   *bump.Target
	waitingOnly bool
	// cmp is the comparison against candidate, or the last one made when no
	// version changed anything; nil when none was made. Its origins are
	// already named for the report.
	cmp *bump.Comparison
	err error
	// sideErrs are the published stacks that did not compare at a version of
	// this Pin while the entry manifest's own comparison did.
	sideErrs []error
}

func runBumpCheck(ctx context.Context, env *Env, cacheRoot string, now time.Time, jsonOut bool) error {
	target, err := loadResolveInput(env)
	if err != nil {
		return err
	}
	lock, err := loadLockfileIfPresent(env)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s does not exist: run `agtk lock` first; bump check compares each locked source with its remote", lockfilePath(env))
	}
	if err != nil {
		return err
	}
	cache, err := buildCache(ctx, cacheRoot)
	if err != nil {
		return err
	}
	days := stack.DefaultBumpCooldownDays
	if target.manifest != nil {
		days = target.manifest.BumpCooldownDays()
	}
	cooldown := time.Duration(days) * 24 * time.Hour
	prober := sourcestore.NewProber(cache)
	liveProber := newMemoProber(prober)
	c := &bumpChecker{
		cache:      cache,
		liveProber: liveProber,
		live:       bump.NewLive(liveProber, now, cooldown),
		hashes:     bump.NewHashCache(),
		now:        now,
		cooldown:   cooldown,
		consumer:   lock,
	}
	entry := c.side(target.name, bump.Root{Entry: target.manifest, Stack: target.single, FS: target.fsys, Path: target.name}, lock, false)

	var (
		scanned   []pinJob
		reachedBy map[string][]bumpSide
		unchecked []error
	)
	if catalog := bumpCatalog(target.manifest); catalog != "" {
		var err error
		scanned, reachedBy, unchecked, err = c.catalogJobs(target.fsys, catalog, lock)
		if err != nil {
			return err
		}
		c.catalog = true
	}
	jobs := make([]pinJob, 0, len(lock.Sources)+len(scanned))
	for _, row := range lock.Sources {
		jobs = append(jobs, pinJob{row: row, sides: append([]bumpSide{entry}, reachedBy[pinID(row.URL, row.Ref)]...)})
	}
	jobs = append(jobs, scanned...)
	slices.SortFunc(jobs, func(a, b pinJob) int {
		return cmp.Or(strings.Compare(a.row.URL, b.row.URL), strings.Compare(a.row.Ref, b.row.Ref))
	})
	decisions := c.decideAll(jobs)
	results := make([]pinResult, 0, len(jobs))
	failed, proposed := 0, 0
	for i, job := range jobs {
		r := c.check(job, decisions[i])
		switch r.status {
		case pinError:
			failed++
		case pinProposed:
			proposed++
		}
		results = append(results, r)
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	if jsonOut {
		if err := writeSafeJSON(env, c.reportJSON(results, days)); err != nil {
			return err
		}
		if c.note != "" {
			fmt.Fprintln(env.Stderr, termsafe.Visible(c.note))
		}
	} else {
		var report bytes.Buffer
		c.printReport(&report, results)
		// The report quotes URLs, refs, paths and git's stderr, all taken from
		// content nobody has reviewed; a control character among them could
		// rewrite the line that says a Pin is proposed.
		if _, err := io.WriteString(env.Stdout, termsafe.Visible(report.String())); err != nil {
			return err
		}
	}
	if err := bumpCheckFailure(results, unchecked, failed); err != nil {
		return err
	}
	if proposed > 0 {
		return &exitCodeError{code: BumpCheckProposedExitCode}
	}
	return nil
}

// bumpCheckFailure is the exit-1 error for a run that could not check
// everything: Pins in error, scanned roots that did not resolve, and
// published stacks that did not compare at a candidate version of a Pin. It is
// nil when nothing went unchecked. The messages quote source URLs and git
// stderr from stacks resolved upstream; a control character among them could
// rewrite the terminal line.
func bumpCheckFailure(results []pinResult, unchecked []error, failed int) error {
	var msgs []string
	if failed > 0 {
		msgs = append(msgs, fmt.Sprintf("%d of %d pins could not be checked; each is reported with status %s", failed, len(results), pinError))
	}
	if len(unchecked) > 0 {
		msgs = append(msgs, "a scanned root could not be resolved, so the pins it reaches are not reported: "+errors.Join(unchecked...).Error())
	}
	var uncompared []error
	for _, r := range results {
		for _, e := range r.sideErrs {
			uncompared = append(uncompared, fmt.Errorf("%s: %w", pinID(r.row.URL, r.row.Ref), e))
		}
	}
	if len(uncompared) > 0 {
		msgs = append(msgs, "a published stack could not be compared at a candidate version, so the pin it reaches may break when bumped: "+errors.Join(uncompared...).Error())
	}
	if len(msgs) == 0 {
		return nil
	}
	return &exitCodeError{code: 1, err: errors.New(termsafe.Visible(strings.Join(msgs, "\n")))}
}

// bumpWorkers bounds how many Pins are decided at once: each decision makes
// several git round trips, and a stalled remote must not hold up the Pins
// queued behind it.
const bumpWorkers = 6

// pinDecision is what deciding one Pin yielded.
type pinDecision struct {
	d   bump.Decision
	err error
}

// decideAll decides every job that is not already an error, concurrently, and
// returns the outcomes at the index of their job so the report order does not
// depend on which remote answers first. Only the decision runs concurrently:
// comparing shares unsynchronised state and runs one Pin at a time.
func (c *bumpChecker) decideAll(jobs []pinJob) []pinDecision {
	out := make([]pinDecision, len(jobs))
	idx := make(chan int)
	var wg sync.WaitGroup
	for range min(bumpWorkers, len(jobs)) {
		wg.Go(func() {
			for i := range idx {
				out[i].d, out[i].err = c.decide(jobs[i].row)
			}
		})
	}
	for i, job := range jobs {
		if job.err == nil {
			idx <- i
		}
	}
	close(idx)
	wg.Wait()
	return out
}

// warmLives runs every task, at most bumpWorkers at a time, each with a Live
// of its own over liveProber: a Live's maps are unsynchronised, and one
// stalled remote must not hold up the tasks queued behind it.
func (c *bumpChecker) warmLives(tasks []func(*bump.Live)) {
	idx := make(chan int)
	var wg sync.WaitGroup
	for range min(bumpWorkers, len(tasks)) {
		wg.Go(func() {
			for i := range idx {
				tasks[i](bump.NewLive(c.liveProber, c.now, c.cooldown))
			}
		})
	}
	for i := range tasks {
		idx <- i
	}
	close(idx)
	wg.Wait()
}

// serialProvider lets concurrent resolutions share one provider whose fetches
// into one repository's cache directory must not overlap. Sources of one
// repository, whatever their ref or sub-path, are provided one at a time;
// sources of different repositories are provided in parallel, so a slow fetch
// holds up only its own repository.
type serialProvider struct {
	mu    sync.Mutex
	repos map[string]*sync.Mutex
	p     resolver.SourceProvider
}

func (s *serialProvider) Provide(src sourceref.Source) (fs.FS, resolver.ResolvedRef, error) {
	repo := src.URL
	if before, _, ok := strings.Cut(repo, ".git/"); ok {
		repo = before + ".git"
	}
	s.mu.Lock()
	if s.repos == nil {
		s.repos = map[string]*sync.Mutex{}
	}
	lock, ok := s.repos[repo]
	if !ok {
		lock = &sync.Mutex{}
		s.repos[repo] = lock
	}
	s.mu.Unlock()
	lock.Lock()
	defer lock.Unlock()
	return s.p.Provide(src)
}

// memoProber is a bump.Prober that asks its inner Prober each question once;
// concurrent askers of one question share the first answer, error included.
type memoProber struct {
	inner    bump.Prober
	refs     memo[string, sourcestore.RemoteRefs]
	defaults memo[string, string]
	tagDate  memo[[2]string, sourcestore.TagDate]
	dates    memo[string, map[string]sourcestore.TagDate]
	branches memo[branchKey, sourcestore.BranchCandidate]
	commits  memo[[2]string, time.Time]
	fetches  memo[[2]string, fs.FS]

	mu       sync.Mutex
	fetching map[string]*sync.Mutex
}

func newMemoProber(inner bump.Prober) *memoProber { return &memoProber{inner: inner} }

func (m *memoProber) ListRefs(url string) (sourcestore.RemoteRefs, error) {
	return m.refs.get(url, func() (sourcestore.RemoteRefs, error) { return m.inner.ListRefs(url) })
}

func (m *memoProber) DefaultBranch(url string) (string, error) {
	return m.defaults.get(url, func() (string, error) { return m.inner.DefaultBranch(url) })
}

func (m *memoProber) DateTag(url, tag string) (sourcestore.TagDate, error) {
	return m.tagDate.get([2]string{url, tag}, func() (sourcestore.TagDate, error) { return m.inner.DateTag(url, tag) })
}

func (m *memoProber) DateTags(url string, tags []string) (map[string]sourcestore.TagDate, error) {
	key := url + "\x00" + strings.Join(tags, "\x00")
	return m.dates.get(key, func() (map[string]sourcestore.TagDate, error) { return m.inner.DateTags(url, tags) })
}

func (m *memoProber) DateCommit(url, sha string) (time.Time, error) {
	return m.commits.get([2]string{url, sha}, func() (time.Time, error) { return m.inner.DateCommit(url, sha) })
}

func (m *memoProber) FindBranchCandidate(url, branch, locked string, cutoff time.Time) (sourcestore.BranchCandidate, error) {
	return m.branches.get(branchKey{url, branch, locked, cutoff}, func() (sourcestore.BranchCandidate, error) {
		return m.inner.FindBranchCandidate(url, branch, locked, cutoff)
	})
}

// Fetch is keyed by commit, not ref: the cache directory it fills is a
// function of (repository, commit), so two refs at one commit share one fetch.
// Fetches of one repository run one at a time; a failed fetch is not kept, so
// the next asker retries it.
func (m *memoProber) Fetch(url, ref, sha string) (fs.FS, error) {
	return m.fetches.get([2]string{url, sha}, func() (fs.FS, error) {
		m.mu.Lock()
		if m.fetching == nil {
			m.fetching = map[string]*sync.Mutex{}
		}
		lock, ok := m.fetching[url]
		if !ok {
			lock = &sync.Mutex{}
			m.fetching[url] = lock
		}
		m.mu.Unlock()
		lock.Lock()
		defer lock.Unlock()
		return m.inner.Fetch(url, ref, sha)
	})
}

// check compares the content resting on the decided newer version of a Pin
// with the content at the locked commit. The eligible target is compared
// first; when it changes nothing, the waiting version is.
func (c *bumpChecker) check(job pinJob, dec pinDecision) pinResult {
	row := job.row
	r := pinResult{row: row}
	if job.err != nil {
		r.status, r.err = pinError, job.err
		return r
	}
	d := dec.d
	if dec.err != nil {
		r.status, r.err = pinError, dec.err
		return r
	}
	r.decision = d
	if d.Kind == bump.KindUnmanaged {
		r.status = pinUnmanaged
		return r
	}
	for _, t := range []*bump.Target{d.Target, d.Waiting} {
		if t == nil {
			continue
		}
		cmp, skipped, err := c.compare(job.sides, bump.Move{URL: row.URL, Ref: row.Ref, CandidateRef: t.Ref, CandidateSHA: t.SHA, Waiting: t == d.Waiting})
		for _, e := range skipped {
			r.sideErrs = append(r.sideErrs, fmt.Errorf("compare with %s (%s): %w", t.Ref, shortSHA(t.SHA), e))
		}
		if err != nil {
			r.status, r.err = pinError, fmt.Errorf("compare with %s (%s): %w", t.Ref, shortSHA(t.SHA), err)
			return r
		}
		r.cmp = cmp
		if cmp.Reached && cmp.Changed {
			r.candidate, r.waitingOnly = t, t == d.Waiting
			break
		}
	}
	switch {
	case r.candidate != nil && r.waitingOnly:
		r.status = pinWaiting
	case r.candidate != nil && r.cmp.UpstreamOnly:
		r.status = pinUpstreamOnly
	case r.candidate != nil:
		r.status = pinProposed
	case d.Kind == bump.KindBranch:
		r.status = pinFloating
	default:
		r.status = pinUnchanged
	}
	return r
}

// tagDateBatch is how many tags one fetch dates. Dating runs newest first and
// stops after the batch holding the first tag old enough to move to, so a
// remote with many newer tags is not fetched whole.
const tagDateBatch = 5

// maxDatedTags bounds how many newer tags one Pin dates, so a remote
// advertising thousands of tags inside the cooldown cannot drive thousands of
// scratch fetches. Tags beyond it are not dated and are never proposed.
const maxDatedTags = 50

// decide gathers what the policy needs about row from its remote: a branch's
// head and eligible commit, or the remote's tags with the newer ones dated,
// newest first, until one is eligible. The row's ref may be qualified; the
// policy and the remote are asked by its short name, and a version to move to
// is written in the row's form.
func (c *bumpChecker) decide(row lockfile.ResolvedSource) (bump.Decision, error) {
	refs, err := c.liveProber.ListRefs(row.URL)
	if err != nil {
		return bump.Decision{}, err
	}
	name, branch, found := refs.Lookup(row.Ref)
	if !found {
		if row.Ref != "" && row.Ref != row.SHA {
			return bump.Decision{}, fmt.Errorf("locked ref %s is no longer advertised by %s", row.Ref, row.URL)
		}
		name = row.Ref
	}
	qualifier := strings.TrimSuffix(row.Ref, name)
	decide := func(in bump.Input) bump.Decision {
		d := bump.Decide(in)
		for _, t := range []*bump.Target{d.Target, d.Waiting} {
			if t != nil {
				t.Ref = qualifier + t.Ref
			}
		}
		return d
	}
	in := bump.Input{Ref: name, LockedSHA: row.SHA, Now: c.now, Cooldown: c.cooldown}
	if branch {
		bc, err := c.liveProber.FindBranchCandidate(row.URL, name, row.SHA, c.now.Add(-c.cooldown))
		if err != nil {
			return bump.Decision{}, err
		}
		in.Branch = true
		in.LockedDate = bc.LockedCommitted
		in.LockedDiverged = bc.LockedDiverged
		in.BranchHead = bump.Commit{SHA: bc.Head, Date: bc.HeadCommitted}
		in.BranchEligible = bump.Commit{SHA: bc.SHA, Date: bc.Committed}
		return decide(in), nil
	}
	tags := make([]bump.Tag, 0, len(refs.Tags))
	for _, t := range refs.Tags {
		tags = append(tags, bump.Tag{Name: t.Name, SHA: t.SHA})
	}
	newer := bump.Newer(name, tags)
	newer = newer[:min(len(newer), maxDatedTags)]
	dated := make(map[string]time.Time, len(newer))
	for batch := range slices.Chunk(newer, tagDateBatch) {
		names := make([]string, 0, len(batch))
		for _, t := range batch {
			names = append(names, t.Name)
		}
		tagDates, err := c.liveProber.DateTags(row.URL, names)
		if err != nil {
			return bump.Decision{}, fmt.Errorf("date tags: %w", err)
		}
		found := false
		for name, td := range tagDates {
			dated[name] = td.Date()
			if bump.Eligible(td.Date(), c.now, c.cooldown) {
				found = true
			}
		}
		if found {
			break
		}
	}
	for i := range tags {
		tags[i].Date = dated[tags[i].Name]
	}
	in.Tags = tags
	return decide(in), nil
}

// memo computes the value of each key once; concurrent callers of one key wait
// for the first and share its result. Only a success is retained: a failed
// call is handed to the callers already waiting on it and then forgotten, so a
// later caller asks again instead of inheriting a transient failure.
type memo[K comparable, V any] struct {
	mu sync.Mutex
	m  map[K]*memoEntry[V]
}

type memoEntry[V any] struct {
	once sync.Once
	v    V
	err  error
}

func (m *memo[K, V]) get(k K, fn func() (V, error)) (V, error) {
	m.mu.Lock()
	if m.m == nil {
		m.m = map[K]*memoEntry[V]{}
	}
	e, ok := m.m[k]
	if !ok {
		e = &memoEntry[V]{}
		m.m[k] = e
	}
	m.mu.Unlock()
	e.once.Do(func() {
		e.v, e.err = fn()
		if e.err != nil {
			m.mu.Lock()
			if m.m[k] == e {
				delete(m.m, k)
			}
			m.mu.Unlock()
		}
	})
	return e.v, e.err
}

// branchKey is what a branch candidate is a function of.
type branchKey struct {
	url, branch, locked string
	cutoff              time.Time
}

// flags lists r's flags in a fixed order.
func (r pinResult) flags() []string {
	out := []string{}
	add := func(ok bool, flag string) {
		if ok {
			out = append(out, flag)
		}
	}
	add(r.candidate != nil && r.candidate.Major, flagMajor)
	add(r.decision.Retagged, flagRetagged)
	add(r.decision.Diverged, flagDiverged)
	add(r.cmp != nil && len(r.cmp.Shadowed) > 0, flagShadowed)
	add(r.candidate != nil && r.executable(), flagExecutable)
	add(r.candidate != nil && r.decision.LockOnly, flagLockOnly)
	add(r.cmp != nil && r.cmp.UpstreamOnly, flagUpstreamOnly)
	add(r.candidate != nil && r.childWaiting(), flagChildWaiting)
	return out
}

// executable reports whether the candidate side holds an executable
// Definition. Content behind an unfetched source is never inspected, so it
// counts as executable.
func (r pinResult) executable() bool {
	if len(r.cmp.Unfetched) > 0 {
		return true
	}
	if len(r.cmp.Executable) > 0 {
		return true
	}
	for _, ch := range r.cmp.Children {
		if len(ch.Executable) > 0 {
			return true
		}
	}
	return false
}

func (r pinResult) childWaiting() bool {
	for _, ch := range r.cmp.Children {
		if !ch.Locked && ch.Status == bump.ReachWaiting {
			return true
		}
	}
	return false
}

// alsoWaiting is the policy's waiting version reported beside a proposed
// one, nil when there is none.
func (r pinResult) alsoWaiting() *bump.Target {
	if r.candidate == nil || r.waitingOnly {
		return nil
	}
	return r.decision.Waiting
}

func pinID(url, ref string) string { return "git:" + url + "@" + ref }

// jsonTime formats t as RFC3339 in UTC, "" for the zero time.
func jsonTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// day formats t as a UTC calendar date for the human report.
func day(t time.Time) string { return t.UTC().Format("2006-01-02") }

// compare compares move against every side and folds the comparisons into
// one, its origins named for the report. A Pin the entry manifest reaches is
// compared on the entry side whatever a scanned root does: a scanned root that
// fails to compare is returned in skipped, naming the root, for the caller to
// report, and does not hide the entry's own comparison. A Pin only scanned
// roots reach has no other side, so any failure fails it.
func (c *bumpChecker) compare(sides []bumpSide, move bump.Move) (cmp *bump.Comparison, skipped []error, err error) {
	entryReaches := slices.ContainsFunc(sides, func(s bumpSide) bool { return !s.scanned })
	cmps := make([]*bump.Comparison, 0, len(sides))
	for _, s := range sides {
		one, err := bump.Compare(bump.Request{
			Root:     s.root,
			Lock:     s.lock,
			Consumer: c.consumer,
			Frozen:   s.frozen,
			Live:     c.live,
			Base:     s.base,
			Move:     move,
		})
		if err != nil {
			if s.scanned {
				err = fmt.Errorf("%s: %w", s.name, err)
			}
			if s.scanned && entryReaches {
				skipped = append(skipped, err)
				continue
			}
			return nil, nil, err
		}
		named := *one
		named.Origins = make([]string, 0, len(one.Origins))
		for _, o := range one.Origins {
			named.Origins = append(named.Origins, s.origin(o))
		}
		cmps = append(cmps, &named)
	}
	if len(cmps) == 0 {
		return nil, nil, errors.New("no root could be compared")
	}
	return foldComparisons(cmps), skipped, nil
}

// foldComparisons merges one Move's comparisons against several roots. The
// Pin is reached when any root reaches it, and changed when any root that
// reaches it sees a change; the changes, executables, children and unfetched
// sources are those of every such root, each listed once. Origins and
// shadowed Definitions are gathered from every root. The Pin is upstream-only
// only when every root reaching it does so through stacks outside this
// repository: a Pin one of its own stacks names is the repository's to move.
func foldComparisons(cmps []*bump.Comparison) *bump.Comparison {
	if len(cmps) == 1 {
		return cmps[0]
	}
	out := &bump.Comparison{Move: cmps[0].Move}
	upstream := true
	origins := map[string]bool{}
	children := map[string]bool{}
	for _, c := range cmps {
		for _, o := range c.Origins {
			origins[o] = true
		}
		out.Shadowed = appendNew(out.Shadowed, c.Shadowed...)
		if !c.Reached {
			continue
		}
		out.Reached = true
		upstream = upstream && c.UpstreamOnly
		if !c.Changed {
			continue
		}
		out.Changed = true
		out.Changes = appendNew(out.Changes, c.Changes...)
		out.Executable = appendNew(out.Executable, c.Executable...)
		out.Unfetched = appendNew(out.Unfetched, c.Unfetched...)
		for _, ch := range c.Children {
			if id := pinID(ch.URL, ch.Ref); !children[id] {
				children[id] = true
				out.Children = append(out.Children, ch)
			}
		}
	}
	out.UpstreamOnly = out.Reached && upstream
	for o := range origins {
		out.Origins = append(out.Origins, o)
	}
	slices.Sort(out.Origins)
	return out
}

// appendNew appends each of items that dst does not already hold.
func appendNew[T comparable](dst []T, items ...T) []T {
	for _, it := range items {
		if !slices.Contains(dst, it) {
			dst = append(dst, it)
		}
	}
	return dst
}

// ===== catalog =====

// bumpCatalog is the Catalog m declares, "" when it declares none.
func bumpCatalog(m *stack.EntryManifest) string {
	if m == nil || m.Bump == nil {
		return ""
	}
	return m.Bump.Catalog
}

// scannedRoot is a root the Catalog scan found: a stack file under the
// scan's stacks directory.
type scannedRoot struct {
	name string
	root bump.Root
	// reached are the row-less sources the root's resolution reached, each
	// at the commit it resolved to live.
	reached []lockfile.ResolvedSource
	// locked are the lock rows the root's resolution reached, directly or
	// through a stack it extends.
	locked []lockfile.ResolvedSource
	err    error
}

// joinNotes joins the non-empty notes, one per line.
func joinNotes(notes ...string) string {
	return strings.Join(slices.DeleteFunc(notes, func(n string) bool { return n == "" }), "\n")
}

// catalogJobs scans the Catalog and its stacks directory in fsys and returns a job per
// Pin no row of lock covers. A Pin is every row-less source a scanned root
// reaches, directly or through a stack it extends, at the commit it resolves
// to live, and every unlocked reference the scan found, written without a ref
// or not. Each job is compared against the roots that reach it, under lock
// plus the rows of the Pins that root reaches; nothing is written. A scanned
// root that cannot be resolved fails each Pin it names, and is returned
// among the errors when it names none. A reference a scanned root makes to a
// row of lock is not a Pin; the roots that make it are returned by the row's
// id, so the row is compared against them as well as the entry manifest.
func (c *bumpChecker) catalogJobs(fsys fs.FS, catalog string, lock *lockfile.Lockfile) ([]pinJob, map[string][]bumpSide, []error, error) {
	scan, err := bump.ScanCatalog(fsys, catalog, lock)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("bump.catalog: %w", err)
	}
	c.note = joinNotes(scan.CatalogNote(), scan.SkippedNote())
	c.skipped = scan.Skipped

	roots := c.resolveRoots(fsys, scan, lock)
	cs := newCatalogState(roots, lock)
	cs.collectRootPins()
	cs.collectScannedPins(c.live, scan.Pins)
	sides, lockedSides := c.catalogSides(cs, lock)

	jobs := make([]pinJob, 0, len(cs.pins))
	for _, p := range cs.pins {
		for i := range roots {
			if p.roots[i] {
				p.job.sides = append(p.job.sides, sides[i])
			}
		}
		jobs = append(jobs, p.job)
	}
	return jobs, cs.reachedBy(scan.Locked, lockedSides), cs.unresolved(), nil
}

// resolveRoots builds a root for each scanned stack file, warms the remotes
// they and the scan's Pins reach, and resolves each root through the shared
// live. The remotes are probed
// concurrently, each task through a Live of its own; the shared live then
// resolves the same sources serially from the memoised answers, so its state
// is built in a fixed order and no remote is asked twice.
func (c *bumpChecker) resolveRoots(fsys fs.FS, scan *bump.Scan, lock *lockfile.Lockfile) []*scannedRoot {
	roots := make([]*scannedRoot, 0, len(scan.Stacks))
	for _, st := range scan.Stacks {
		roots = append(roots, &scannedRoot{name: st.Path, root: st.RootIn(fsys)})
	}
	frozen := &serialProvider{p: sourcestore.NewFrozenProvider(c.cache, lock)}
	var warm []func(*bump.Live)
	for _, r := range roots {
		warm = append(warm, func(live *bump.Live) {
			_ = resolveBumpRoot(r.root, bump.NewProvider(frozen, lock, live, nil))
		})
	}
	for _, sp := range scan.Pins {
		warm = append(warm, func(live *bump.Live) { _, _ = live.Current(sp) })
	}
	c.warmLives(warm)
	for _, r := range roots {
		prov := bump.NewProvider(frozen, lock, c.live, nil)
		r.err = resolveBumpRoot(r.root, prov)
		r.locked = prov.LockedRows()
		for _, reached := range prov.Reached() {
			r.reached = append(r.reached, lockfile.ResolvedSource{URL: reached.URL, Ref: reached.Ref, SHA: reached.SHA})
		}
	}
	return roots
}

// catalogPin is an unlocked Pin the scan found and the roots that reach it.
type catalogPin struct {
	job   pinJob
	roots map[int]bool
}

// catalogState gathers which roots reach which Pins and rows of the lock.
type catalogState struct {
	roots  []*scannedRoot
	byName map[string]int
	pins   map[string]*catalogPin
	// locked holds the id of every row of lock; a source resolving to one is
	// that row, compared as a row rather than listed again as a Pin.
	locked map[string]bool
	// lockedRoots holds, per row of lock, the roots that reach it live.
	lockedRoots map[string]map[int]bool
	// failed holds, per root, the Pins naming it that could not be resolved
	// live; each is reported as a Pin, so a root error that only repeats one
	// of them adds nothing.
	failed map[int][]failedPin
}

func newCatalogState(roots []*scannedRoot, lock *lockfile.Lockfile) *catalogState {
	cs := &catalogState{
		roots:       roots,
		byName:      map[string]int{},
		pins:        map[string]*catalogPin{},
		locked:      map[string]bool{},
		lockedRoots: map[string]map[int]bool{},
		failed:      map[int][]failedPin{},
	}
	for i, r := range roots {
		cs.byName[r.name] = i
	}
	for _, row := range lock.Sources {
		cs.locked[pinID(row.URL, row.Ref)] = true
	}
	return cs
}

func (cs *catalogState) reachLocked(id string, root int) {
	if cs.lockedRoots[id] == nil {
		cs.lockedRoots[id] = map[int]bool{}
	}
	cs.lockedRoots[id][root] = true
}

// pin returns the Pin of row, listing it when it is new. A root below zero
// names no root.
func (cs *catalogState) pin(row lockfile.ResolvedSource, root int) *catalogPin {
	id := pinID(row.URL, row.Ref)
	p, ok := cs.pins[id]
	if !ok {
		p = &catalogPin{job: pinJob{row: row}, roots: map[int]bool{}}
		cs.pins[id] = p
	}
	if root >= 0 {
		p.roots[root] = true
	}
	return p
}

// collectRootPins records what each root's own resolution reached.
func (cs *catalogState) collectRootPins() {
	for i, r := range cs.roots {
		for _, row := range r.locked {
			cs.reachLocked(pinID(row.URL, row.Ref), i)
		}
		for _, row := range r.reached {
			if id := pinID(row.URL, row.Ref); cs.locked[id] {
				cs.reachLocked(id, i)
				continue
			}
			cs.pin(row, i)
		}
	}
}

// collectScannedPins records the Pins the scan found, resolved live through
// live; one that does not resolve is listed as a Pin in error.
func (cs *catalogState) collectScannedPins(live *bump.Live, pins []bump.Pin) {
	for _, sp := range pins {
		row, err := live.Current(sp)
		if err != nil {
			for _, o := range sp.Origins {
				if i, ok := cs.byName[o]; ok {
					cs.failed[i] = append(cs.failed[i], failedPin{url: sp.URL, cause: rootCause(err)})
				}
			}
			cs.pin(lockfile.ResolvedSource{URL: sp.URL, Ref: sp.Ref}, -1).job.err = err
			continue
		}
		id := pinID(row.URL, row.Ref)
		for _, o := range sp.Origins {
			i, ok := cs.byName[o]
			if !ok {
				continue
			}
			if cs.locked[id] {
				cs.reachLocked(id, i)
			} else {
				cs.pin(row, -1).roots[i] = true
			}
		}
	}
}

// catalogSides builds, per root, the sides that check the scan's Pins and the
// sides that check the consumer lock's own rows. The first see each root's
// scan rows beside the consumer lock. The second see only the scan rows for
// urls the lock does not hold: a second row for a locked url makes a ref-less
// reference to it ambiguous, so it would resolve live on both sides of the
// comparison and hide the change.
func (c *bumpChecker) catalogSides(cs *catalogState, lock *lockfile.Lockfile) (sides, lockedSides []bumpSide) {
	sides = make([]bumpSide, len(cs.roots))
	lockedSides = make([]bumpSide, len(cs.roots))
	lockedURLs := map[string]bool{}
	for _, row := range lock.Sources {
		lockedURLs[row.URL] = true
	}
	for i, r := range cs.roots {
		build := func(keep func(lockfile.ResolvedSource) bool) bumpSide {
			rows := append([]lockfile.ResolvedSource(nil), lock.Sources...)
			for _, p := range cs.pins {
				if p.roots[i] && p.job.err == nil && keep(p.job.row) {
					rows = append(rows, p.job.row)
				}
			}
			slices.SortFunc(rows, func(a, b lockfile.ResolvedSource) int {
				return cmp.Or(strings.Compare(a.URL, b.URL), strings.Compare(a.Ref, b.Ref), strings.Compare(a.SHA, b.SHA))
			})
			rows = slices.CompactFunc(rows, func(a, b lockfile.ResolvedSource) bool { return a.URL == b.URL && a.Ref == b.Ref })
			return c.side(r.name, r.root, &lockfile.Lockfile{Version: lock.Version, Sources: rows}, true)
		}
		sides[i] = build(func(lockfile.ResolvedSource) bool { return true })
		lockedSides[i] = build(func(row lockfile.ResolvedSource) bool { return !lockedURLs[row.URL] })
	}
	return sides, lockedSides
}

// reachedBy returns, per row of lock, the locked sides of the roots that reach
// it. A published stack that names a locked row is both an origin of the
// scan's pin and a root whose own rows hold it; each root counts once per row.
func (cs *catalogState) reachedBy(scanLocked []bump.Pin, lockedSides []bumpSide) map[string][]bumpSide {
	reached := map[string]map[int]bool{}
	mark := func(id string, root int) {
		if reached[id] == nil {
			reached[id] = map[int]bool{}
		}
		reached[id][root] = true
	}
	for _, lp := range scanLocked {
		for _, o := range lp.Origins {
			if i, ok := cs.byName[o]; ok {
				mark(lp.ID(), i)
			}
		}
	}
	for id, rs := range cs.lockedRoots {
		for i := range rs {
			mark(id, i)
		}
	}
	out := map[string][]bumpSide{}
	for id, set := range reached {
		for i := range cs.roots {
			if set[i] {
				out[id] = append(out[id], lockedSides[i])
			}
		}
	}
	return out
}

// unresolved returns the errors of the roots that did not resolve, less the
// failures already reported as a Pin's own.
func (cs *catalogState) unresolved() []error {
	var out []error
	for i, r := range cs.roots {
		if rest := unreportedFailures(r.err, cs.failed[i]); len(rest) > 0 {
			out = append(out, fmt.Errorf("%s: %w", r.name, errors.Join(rest...)))
		}
	}
	return out
}

// failedPin is a Pin that could not be resolved live: its source and the
// failure it was reported with.
type failedPin struct {
	url   string
	cause string
}

// rootCause is the message of the innermost error in err's chain, the failure
// itself without the stack identifiers resolution wrapped around it.
func rootCause(err error) string {
	for {
		next := errors.Unwrap(err)
		if next == nil {
			return err.Error()
		}
		err = next
	}
}

// unreportedFailures returns the leaf failures of err that are not the
// failure of one of pins, the Pins already reported as failed. A leaf is
// that failure when its innermost cause is the Pin's own and names the Pin's
// url; a url that merely contains the Pin's, or a failure reached through
// another stack of the same repository, is not. It descends joined errors
// only, so a failure reached through a remote stack's own extends is judged
// by its cause rather than by the stack identifiers around it.
func unreportedFailures(err error, pins []failedPin) []error {
	if err == nil {
		return nil
	}
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		var rest []error
		for _, e := range j.Unwrap() {
			rest = append(rest, unreportedFailures(e, pins)...)
		}
		return rest
	}
	cause := rootCause(err)
	if slices.ContainsFunc(pins, func(p failedPin) bool { return p.cause == cause && strings.Contains(cause, p.url) }) {
		return nil
	}
	return []error{err}
}

// resolveBumpRoot resolves the stack of root through p, so p records every
// row-less source the stack reaches. It resolves for the platforms the
// comparison does, so a scan reaches what Compare compares.
func resolveBumpRoot(root bump.Root, p resolver.SourceProvider) error {
	_, err := root.ResolveStack(p)
	return err
}

// ===== JSON =====

type bumpCheckJSON struct {
	Version      int           `json:"version"`
	Now          string        `json:"now"`
	CooldownDays int           `json:"cooldown_days"`
	Pins         []bumpPinJSON `json:"pins"`
	// Skipped are the root `stacks/` files the catalog scan did not read as a
	// stack, written as [] when there is none. Without it a stack the scan
	// misjudges drops its Pins from the body with nothing there to say so.
	Skipped []bumpSkippedJSON `json:"skipped"`
}

type bumpSkippedJSON struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// bumpPinJSON is one Pin. Every array is written as [] when empty, never
// null; the candidate fields are set only when a version changes content.
type bumpPinJSON struct {
	ID                  string           `json:"id"`
	Status              string           `json:"status"`
	URL                 string           `json:"url"`
	Ref                 string           `json:"ref"`
	Kind                string           `json:"kind,omitempty"`
	LockedSHA           string           `json:"locked_sha"`
	CandidateRef        string           `json:"candidate_ref,omitempty"`
	CandidateSHA        string           `json:"candidate_sha,omitempty"`
	CandidateDate       string           `json:"candidate_date,omitempty"`
	EligibleAt          string           `json:"eligible_at,omitempty"`
	Waiting             *bumpVersionJSON `json:"waiting,omitempty"`
	RetagSHA            string           `json:"retag_sha,omitempty"`
	Flags               []string         `json:"flags"`
	Origins             []string         `json:"origins"`
	Changes             []bumpChangeJSON `json:"changes"`
	Children            []bumpChildJSON  `json:"children"`
	Unfetched           []string         `json:"unfetched"`
	ShadowedDefinitions []bumpDefJSON    `json:"shadowed_definitions"`
	Executable          []bumpExecJSON   `json:"executable"`
	Error               string           `json:"error,omitempty"`
}

type bumpVersionJSON struct {
	Ref        string `json:"ref"`
	SHA        string `json:"sha"`
	Date       string `json:"date"`
	EligibleAt string `json:"eligible_at"`
}

type bumpChangeJSON struct {
	Kind      string `json:"kind"`
	Op        string `json:"op"`
	Category  string `json:"category,omitempty"`
	Name      string `json:"name,omitempty"`
	Path      string `json:"path,omitempty"`
	SourceURL string `json:"source_url,omitempty"`
}

// bumpChildJSON is a source the candidate newly reaches. Its status is
// eligible, waiting, or locked for a source a lock row already pins.
type bumpChildJSON struct {
	ID         string         `json:"id"`
	URL        string         `json:"url"`
	Ref        string         `json:"ref"`
	SHA        string         `json:"sha"`
	Status     string         `json:"status"`
	Date       string         `json:"date,omitempty"`
	EligibleAt string         `json:"eligible_at,omitempty"`
	Executable []bumpExecJSON `json:"executable"`
}

type bumpDefJSON struct {
	Category string `json:"category"`
	Name     string `json:"name"`
}

type bumpExecJSON struct {
	Category  string `json:"category"`
	Name      string `json:"name"`
	Reason    string `json:"reason"`
	SourceURL string `json:"source_url"`
	SourceRef string `json:"source_ref"`
}

func (c *bumpChecker) reportJSON(results []pinResult, days int) bumpCheckJSON {
	out := bumpCheckJSON{Version: jsonVersion, Now: jsonTime(c.now), CooldownDays: days, Pins: []bumpPinJSON{}, Skipped: []bumpSkippedJSON{}}
	for _, f := range c.skipped {
		out.Skipped = append(out.Skipped, bumpSkippedJSON{Path: f.Path, Reason: f.Reason})
	}
	for _, r := range results {
		p := bumpPinJSON{
			ID:                  pinID(r.row.URL, r.row.Ref),
			Status:              r.status,
			URL:                 r.row.URL,
			Ref:                 r.row.Ref,
			Kind:                string(r.decision.Kind),
			LockedSHA:           r.row.SHA,
			RetagSHA:            r.decision.RetagSHA,
			Flags:               r.flags(),
			Origins:             []string{},
			Changes:             []bumpChangeJSON{},
			Children:            []bumpChildJSON{},
			Unfetched:           []string{},
			ShadowedDefinitions: []bumpDefJSON{},
			Executable:          []bumpExecJSON{},
		}
		if r.err != nil {
			p.Error = r.err.Error()
		}
		if t := r.candidate; t != nil {
			p.CandidateRef, p.CandidateSHA = t.Ref, t.SHA
			p.CandidateDate, p.EligibleAt = jsonTime(t.Date), jsonTime(t.EligibleAt)
		}
		if w := r.alsoWaiting(); w != nil {
			p.Waiting = &bumpVersionJSON{Ref: w.Ref, SHA: w.SHA, Date: jsonTime(w.Date), EligibleAt: jsonTime(w.EligibleAt)}
		}
		if r.cmp != nil {
			for _, o := range r.cmp.Origins {
				p.Origins = append(p.Origins, o)
			}
			for _, d := range r.cmp.Shadowed {
				p.ShadowedDefinitions = append(p.ShadowedDefinitions, bumpDefJSON{Category: string(d.Category), Name: d.Name})
			}
		}
		if r.candidate != nil {
			for _, ch := range r.cmp.Changes {
				p.Changes = append(p.Changes, bumpChangeJSON{
					Kind: string(ch.Kind), Op: string(ch.Op), Category: string(ch.Category),
					Name: ch.Name, Path: ch.Path, SourceURL: ch.SourceURL,
				})
			}
			p.Executable = execJSON(r.cmp.Executable)
			for _, u := range r.cmp.Unfetched {
				p.Unfetched = append(p.Unfetched, pinID(u.URL, u.Ref))
			}
			for _, ch := range r.cmp.Children {
				child := bumpChildJSON{
					ID: pinID(ch.URL, ch.Ref), URL: ch.URL, Ref: ch.Ref, SHA: ch.SHA,
					Status: childStatus(ch), Executable: execJSON(ch.Executable),
				}
				if !ch.Locked {
					child.Date, child.EligibleAt = jsonTime(ch.Date), jsonTime(ch.EligibleAt)
				}
				p.Children = append(p.Children, child)
			}
		}
		out.Pins = append(out.Pins, p)
	}
	return out
}

func execJSON(es []bump.Executable) []bumpExecJSON {
	out := []bumpExecJSON{}
	for _, e := range es {
		out = append(out, bumpExecJSON{
			Category: string(e.Category), Name: e.Name, Reason: string(e.Reason),
			SourceURL: e.SourceURL, SourceRef: e.SourceRef,
		})
	}
	return out
}

func childStatus(ch bump.Child) string {
	if ch.Locked {
		return "locked"
	}
	return string(ch.Status)
}

// ===== human =====

// printReport writes one block per Pin, then a line counting the Pins by
// status.
func (c *bumpChecker) printReport(w io.Writer, results []pinResult) {
	if len(results) == 0 {
		if c.catalog {
			fmt.Fprintln(w, "no pins")
		} else {
			fmt.Fprintln(w, "no locked pins")
		}
		if c.note != "" {
			fmt.Fprintln(w, c.note)
		}
		return
	}
	counts := map[string]int{}
	for _, r := range results {
		counts[r.status]++
		c.printPin(w, r)
	}
	var parts []string
	for _, s := range pinStatusOrder {
		if counts[s] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", counts[s], s))
		}
	}
	if c.note != "" {
		fmt.Fprintln(w, c.note)
	}
	noun := "pins"
	if len(results) == 1 {
		noun = "pin"
	}
	fmt.Fprintf(w, "%d %s: %s\n", len(results), noun, strings.Join(parts, ", "))
}

func (c *bumpChecker) printPin(w io.Writer, r pinResult) {
	line := pinID(r.row.URL, r.row.Ref) + ": " + r.status
	if r.err != nil {
		line += ": " + r.err.Error()
	}
	if t := r.candidate; t != nil {
		line += fmt.Sprintf(" %s (%s), dated %s", t.Ref, shortSHA(t.SHA), day(t.Date))
		if r.waitingOnly {
			line += ", eligible " + day(t.EligibleAt)
		}
	}
	if fl := r.flags(); len(fl) > 0 {
		line += " [" + strings.Join(fl, ", ") + "]"
	}
	fmt.Fprintln(w, line)
	if r.decision.Retagged {
		fmt.Fprintf(w, "  retagged: the remote's %s points at %s, not the locked %s\n", r.row.Ref, shortSHA(r.decision.RetagSHA), shortSHA(r.row.SHA))
	}
	if r.decision.Diverged {
		fmt.Fprintf(w, "  diverged: %s no longer contains the locked %s, so nothing is proposed\n", r.row.Ref, shortSHA(r.row.SHA))
	}
	if t := r.alsoWaiting(); t != nil {
		fmt.Fprintf(w, "  waiting: %s (%s), eligible %s\n", t.Ref, shortSHA(t.SHA), day(t.EligibleAt))
	}
	if r.cmp == nil {
		return
	}
	if r.candidate != nil {
		for _, ch := range r.cmp.Changes {
			fmt.Fprintf(w, "  %s %s\n", ch.Op, describeChange(ch))
		}
		for _, e := range r.cmp.Executable {
			fmt.Fprintf(w, "  executable: %s/%s (%s)\n", e.Category.CategoryDir(), e.Name, e.Reason)
		}
		for _, u := range r.cmp.Unfetched {
			fmt.Fprintf(w, "  not fetched, introduced by a candidate version: %s\n", pinID(u.URL, u.Ref))
		}
		for _, ch := range r.cmp.Children {
			fmt.Fprintf(w, "  reaches %s: %s", pinID(ch.URL, ch.Ref), childStatus(ch))
			if !ch.Locked && ch.Status == bump.ReachWaiting {
				fmt.Fprintf(w, " until %s", day(ch.EligibleAt))
			}
			fmt.Fprintln(w)
			for _, e := range ch.Executable {
				fmt.Fprintf(w, "    executable: %s/%s (%s)\n", e.Category.CategoryDir(), e.Name, e.Reason)
			}
		}
	}
	for _, d := range r.cmp.Shadowed {
		fmt.Fprintf(w, "  shadowed: %s/%s\n", d.Category.CategoryDir(), d.Name)
	}
	if r.cmp.UpstreamOnly {
		fmt.Fprintf(w, "  referenced only from: %s\n", strings.Join(r.cmp.Origins, ", "))
	}
}

func describeChange(ch bump.Change) string {
	switch ch.Kind {
	case bump.ChangeDefinition:
		return ch.Category.CategoryDir() + "/" + ch.Name
	case bump.ChangeCopy:
		return ch.Category.CategoryDir() + "/" + ch.Name + " copies " + ch.Path
	case bump.ChangeStackFile:
		return "stack " + ch.SourceURL + "/" + ch.Path
	}
	return string(ch.Kind)
}
