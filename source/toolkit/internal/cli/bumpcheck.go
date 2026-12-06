package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"sort"
	"strings"
	"time"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/bump"
	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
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
	"Nothing is written to the repository, the lockfile or GitHub. Candidate\n" +
	"commits are fetched into the source cache.\n" +
	"\n" +
	"With --json, stdout is one object: {version, now, cooldown_days, pins}, each\n" +
	"pin carrying id (git:<url>@<ref>), status, url, ref, kind, locked_sha,\n" +
	"candidate_ref, candidate_sha, candidate_date, eligible_at, flags, origins,\n" +
	"changes, children, shadowed_definitions and executable, with waiting,\n" +
	"retag_sha and error when they apply. Dates are RFC3339 in UTC.\n" +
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
		Run: func(_ context.Context, inv *spec.Invocation) error {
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
			return codedExit(runBumpCheck(env, cache.Get(inv), now, jsonOut.Get(inv)))
		},
	}
}

// bumpChecker checks the Pins of one lockfile against one root. Its Live and
// frozen provider are shared by every Pin, so a remote is listed once and a
// row-less source resolves to the same commit for each.
type bumpChecker struct {
	root     bump.Root
	lock     *lockfile.Lockfile
	frozen   *sourcestore.FrozenProvider
	live     *bump.Live
	prober   bump.Prober
	now      time.Time
	cooldown time.Duration
	refs     map[string]sourcestore.RemoteRefs
	// base is the locked side every comparison shares.
	base *bump.Base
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
	// version changed anything; nil when none was made.
	cmp *bump.Comparison
	err error
}

func runBumpCheck(env *Env, cacheRoot string, now time.Time, jsonOut bool) error {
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
	cache, err := buildCache(cacheRoot)
	if err != nil {
		return err
	}
	days := stack.DefaultBumpCooldownDays
	if target.manifest != nil {
		days = target.manifest.BumpCooldownDays()
	}
	cooldown := time.Duration(days) * 24 * time.Hour
	prober := sourcestore.NewProber(cache)
	c := &bumpChecker{
		root:     bump.Root{Entry: target.manifest, Stack: target.single, FS: target.fsys, Path: target.name},
		lock:     lock,
		frozen:   sourcestore.NewFrozenProvider(cache, lock),
		live:     bump.NewLive(prober, now, cooldown),
		prober:   prober,
		now:      now,
		cooldown: cooldown,
		refs:     map[string]sourcestore.RemoteRefs{},
	}
	c.base = bump.NewBase(c.root, c.lock, c.frozen, c.live)

	rows := append([]lockfile.ResolvedSource(nil), lock.Sources...)
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].URL != rows[j].URL {
			return rows[i].URL < rows[j].URL
		}
		return rows[i].Ref < rows[j].Ref
	})
	results := make([]pinResult, 0, len(rows))
	failed, proposed := 0, 0
	for _, row := range rows {
		r := c.check(row)
		switch r.status {
		case pinError:
			failed++
		case pinProposed:
			proposed++
		}
		results = append(results, r)
	}

	if jsonOut {
		if err := writeSafeJSON(env, c.reportJSON(results, days)); err != nil {
			return err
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
	if failed > 0 {
		return &exitCodeError{code: 1, err: fmt.Errorf("%d of %d pins could not be checked; each is reported with status %s", failed, len(results), pinError)}
	}
	if proposed > 0 {
		return &exitCodeError{code: BumpCheckProposedExitCode}
	}
	return nil
}

// check decides row's newer version and compares the content resting on it
// at that version with the content at the locked commit. The eligible target
// is compared first; when it changes nothing, the waiting version is.
func (c *bumpChecker) check(row lockfile.ResolvedSource) pinResult {
	r := pinResult{row: row}
	d, err := c.decide(row)
	if err != nil {
		r.status, r.err = pinError, err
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
		cmp, err := bump.Compare(bump.Request{
			Root:   c.root,
			Lock:   c.lock,
			Frozen: c.frozen,
			Live:   c.live,
			Base:   c.base,
			Move:   bump.Move{URL: row.URL, Ref: row.Ref, CandidateRef: t.Ref, CandidateSHA: t.SHA, Waiting: t == d.Waiting},
		})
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
// newest first, until one is eligible.
func (c *bumpChecker) decide(row lockfile.ResolvedSource) (bump.Decision, error) {
	refs, ok := c.refs[row.URL]
	if !ok {
		var err error
		if refs, err = c.prober.ListRefs(row.URL); err != nil {
			return bump.Decision{}, err
		}
		c.refs[row.URL] = refs
	}
	if row.Ref != "" && row.Ref != row.SHA && !hasRemoteRef(refs.Tags, row.Ref) && !hasRemoteRef(refs.Heads, row.Ref) {
		return bump.Decision{}, fmt.Errorf("locked ref %s is no longer advertised by %s", row.Ref, row.URL)
	}
	in := bump.Input{Ref: row.Ref, LockedSHA: row.SHA, Now: c.now, Cooldown: c.cooldown}
	if !hasRemoteRef(refs.Tags, row.Ref) && hasRemoteRef(refs.Heads, row.Ref) {
		bc, err := c.prober.FindBranchCandidate(row.URL, row.Ref, row.SHA, c.now.Add(-c.cooldown))
		if err != nil {
			return bump.Decision{}, err
		}
		in.Branch = true
		in.LockedDate = bc.LockedCommitted
		in.LockedDiverged = bc.LockedDiverged
		in.BranchHead = bump.Commit{SHA: bc.Head, Date: bc.HeadCommitted}
		in.BranchEligible = bump.Commit{SHA: bc.SHA, Date: bc.Committed}
		return bump.Decide(in), nil
	}
	tags := make([]bump.Tag, 0, len(refs.Tags))
	for _, t := range refs.Tags {
		tags = append(tags, bump.Tag{Name: t.Name, SHA: t.SHA})
	}
	newer := bump.Newer(row.Ref, tags)
	if len(newer) > maxDatedTags {
		newer = newer[:maxDatedTags]
	}
	dated := make(map[string]time.Time, len(newer))
	for start := 0; start < len(newer); start += tagDateBatch {
		batch := newer[start:min(start+tagDateBatch, len(newer))]
		names := make([]string, 0, len(batch))
		for _, t := range batch {
			names = append(names, t.Name)
		}
		tagDates, err := c.prober.DateTags(row.URL, names)
		if err != nil {
			return bump.Decision{}, fmt.Errorf("date tags: %w", err)
		}
		found := false
		for name, td := range tagDates {
			dated[name] = td.Date()
			if c.cooldown <= 0 || !td.Date().Add(c.cooldown).After(c.now) {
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
	return bump.Decide(in), nil
}

func hasRemoteRef(refs []sourcestore.RemoteRef, name string) bool {
	for _, r := range refs {
		if r.Name == name {
			return true
		}
	}
	return false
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

// origin names a stack that references a Pin: the root by its path, any
// other by the identifier the resolver gives it.
func (c *bumpChecker) origin(id string) string {
	if id == "" {
		return c.root.Path
	}
	return id
}

// ===== JSON =====

type bumpCheckJSON struct {
	Version      int           `json:"version"`
	Now          string        `json:"now"`
	CooldownDays int           `json:"cooldown_days"`
	Pins         []bumpPinJSON `json:"pins"`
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
	out := bumpCheckJSON{Version: jsonVersion, Now: jsonTime(c.now), CooldownDays: days, Pins: []bumpPinJSON{}}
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
				p.Origins = append(p.Origins, c.origin(o))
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
		fmt.Fprintln(w, "no locked pins")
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
		origins := make([]string, 0, len(r.cmp.Origins))
		for _, o := range r.cmp.Origins {
			origins = append(origins, c.origin(o))
		}
		fmt.Fprintf(w, "  referenced only from: %s\n", strings.Join(origins, ", "))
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
