package triagecheck

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
)

// repo is a git repository on branch feat whose first commit holds a.go, ten
// lines long, with the documents a step hands the checker kept outside it.
//
// The process environment is narrowed for the test: git reads no
// configuration of the developer's own, and PATH holds git and sh and nothing
// else, so no gh is found unless a test puts its own there. No test that uses
// one runs in parallel.
type repo struct {
	t     *testing.T
	dir   string
	files string
	bin   string
}

func newRepo(t *testing.T) *repo {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal("these tests run git: it is not on PATH")
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal("these tests run a fake gh under sh: it is not on PATH")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, "gitconfig"))
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	for _, who := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+who+"_NAME", "t")
		t.Setenv("GIT_"+who+"_EMAIL", "t@t")
	}
	// git reports a repository's real path, so the expected ledger paths must be
	// built from the real path too: on macOS a temp directory sits behind the
	// /var -> /private/var symlink.
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &repo{t: t, dir: dir, files: t.TempDir(), bin: t.TempDir()}
	for name, target := range map[string]string{"git": git, "git-upload-pack": git, "git-receive-pack": git, "sh": sh} {
		if err := os.Symlink(target, filepath.Join(r.bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", r.bin)
	r.git("init", "--quiet", "-b", "feat")
	r.commit("a.go", 0)
	return r
}

// push publishes HEAD as the branch's head on origin, a bare remote made on first
// use.
func (r *repo) push() {
	r.t.Helper()
	if !strings.Contains(r.git("remote"), "origin") {
		remote := filepath.Join(r.t.TempDir(), "remote.git")
		r.git("init", "--quiet", "--bare", "-b", "feat", remote)
		r.git("remote", "add", "origin", "file://"+remote)
	}
	r.git("push", "--quiet", "--force", "origin", "HEAD:refs/heads/feat")
}

// clone is another machine's checkout of the branch on origin.
func (r *repo) clone() *repo {
	r.t.Helper()
	dir := filepath.Join(r.t.TempDir(), "clone")
	r.git("clone", "--quiet", r.git("remote", "get-url", "origin"), dir)
	return &repo{t: r.t, dir: dir, files: r.t.TempDir(), bin: r.bin}
}

func (r *repo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = r.dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *repo) writeFile(rel, body string) {
	r.t.Helper()
	path := filepath.Join(r.dir, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

// commitFile commits path holding body and returns the commit's sha.
func (r *repo) commitFile(path, body string) string {
	r.t.Helper()
	r.writeFile(path, body)
	r.git("add", "-A")
	r.git("commit", "--quiet", "-m", "fix: change "+path)
	return r.git("rev-parse", "HEAD")
}

// commit rewrites path as ten lines tagged with n, commits it and returns the
// commit's sha.
func (r *repo) commit(path string, n int) string {
	r.t.Helper()
	var body strings.Builder
	for line := 1; line <= 10; line++ {
		fmt.Fprintf(&body, "// %d.%d\n", n, line)
	}
	return r.commitFile(path, body.String())
}

func (r *repo) head() string {
	r.t.Helper()
	return r.git("rev-parse", "HEAD")
}

// doc stores v as JSON outside the repository and returns its path.
func (r *repo) doc(name string, v any) string {
	r.t.Helper()
	body, err := json.Marshal(v)
	if err != nil {
		r.t.Fatal(err)
	}
	path := filepath.Join(r.files, name)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		r.t.Fatal(err)
	}
	return path
}

// result is what one command printed and the status it exited with.
type result struct {
	code           int
	stdout, stderr string
}

// out is the JSON the command printed.
func (res result) out(t *testing.T) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(res.stdout), &out); err != nil {
		t.Fatalf("the command printed no JSON: %v\n%s%s", err, res.stdout, res.stderr)
	}
	return out
}

func (r *repo) run(f func(Options) (int, error)) result {
	r.t.Helper()
	var stdout, stderr bytes.Buffer
	code, err := f(Options{Dir: r.dir, Stdout: &stdout, Stderr: &stderr})
	if err != nil {
		r.t.Fatalf("the command failed: %v", err)
	}
	return result{code, stdout.String(), stderr.String()}
}

func (r *repo) begin(b reviewloop.BeginOptions) result {
	r.t.Helper()
	if b.Phase == "" {
		b.Phase = "local"
	}
	if b.Step == "" {
		b.Step = "pass"
	}
	if b.Max == 0 {
		b.Max = reviewloop.DefaultMax
	}
	return r.run(func(o Options) (int, error) { return reviewloop.Begin(o, b) })
}

// mustBegin opens step, fails the test unless it opened, and returns what
// begin printed.
func (r *repo) mustBegin(step string) map[string]any {
	r.t.Helper()
	res := r.begin(reviewloop.BeginOptions{Step: step})
	if res.code != 0 || res.stderr != "" {
		r.t.Fatalf("begin %s exited %d:\n%s", step, res.code, res.stderr)
	}
	return res.out(r.t)
}

func (r *repo) record(o RecordOptions) result {
	r.t.Helper()
	if o.Phase == "" {
		o.Phase = "local"
	}
	return r.run(func(opts Options) (int, error) { return Record(opts, o) })
}

func (r *repo) recordPass(findings, entries any) result {
	r.t.Helper()
	return r.recordReview(obj{"findings": findings}, entries)
}

func (r *repo) recordReview(review obj, entries any) result {
	r.t.Helper()
	return r.record(RecordOptions{
		Findings: r.doc("review.json", review),
		Report:   r.doc("report.json", obj{"entries": entries})})
}

func (r *repo) recordCheck(verdicts, entries any) result {
	r.t.Helper()
	return r.record(RecordOptions{
		Verdicts: r.doc("verdicts.json", obj{"verdicts": verdicts}),
		Report:   r.doc("check-report.json", obj{"entries": entries})})
}

// mustRecordPass records a pass and fails the test unless it held with
// nothing to warn of.
func (r *repo) mustRecordPass(findings, entries any) map[string]any {
	r.t.Helper()
	return mustHold(r.t, r.recordPass(findings, entries))
}

// mustHold fails the test unless res is a step that held with nothing to
// warn of, and returns what it printed.
func mustHold(t *testing.T, res result) map[string]any {
	t.Helper()
	if res.code != 0 || res.stderr != "" {
		t.Fatalf("the step did not record cleanly (exit %d):\n%s", res.code, res.stderr)
	}
	out := res.out(t)
	if _, ok := out["warnings"]; ok {
		t.Errorf("a step with nothing to warn of printed warnings: %v", out["warnings"])
	}
	return out
}

func (r *repo) status() map[string]any {
	r.t.Helper()
	res := r.run(func(o Options) (int, error) { return reviewloop.Status(o, "local") })
	if res.code != 0 {
		r.t.Fatalf("status exited %d:\n%s", res.code, res.stderr)
	}
	return res.out(r.t)
}

func (r *repo) ledgerFile() string {
	return filepath.Join(r.dir, ".git", "agtk-review-ledger", "feat", "local.json")
}

// ledger is the ledger as it is stored.
func (r *repo) ledger() map[string]any {
	r.t.Helper()
	data, err := os.ReadFile(r.ledgerFile())
	if err != nil {
		r.t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		r.t.Fatal(err)
	}
	return out
}

// entry is the ledger entry of pass for fingerprint.
func entry(t *testing.T, ledger map[string]any, pass float64, fp string) map[string]any {
	t.Helper()
	for _, raw := range ledger["entries"].([]any) {
		if e := raw.(map[string]any); e["fingerprint"] == fp && e["pass"] == pass {
			return e
		}
	}
	t.Fatalf("the ledger has no pass %v entry for %s: %v", pass, fp, ledger["entries"])
	return nil
}

// lastStep is the step the ledger recorded last.
func lastStep(t *testing.T, ledger map[string]any) map[string]any {
	t.Helper()
	steps := ledger["steps"].([]any)
	if len(steps) == 0 {
		t.Fatal("the ledger recorded no step")
	}
	return steps[len(steps)-1].(map[string]any)
}

func finding(fp, severity string) obj {
	return obj{"fingerprint": fp, "severity": severity, "category": "correctness", "path": "a.go", "start_line": 3}
}

func dismissal(fp string) obj {
	return obj{"fingerprint": fp, "decision": "dismiss", "outcome": "dismissed",
		"evidence": []string{"a.go:3"}, "reason": "line 3 stops it", "harm": "none"}
}

func fixedBy(fp, sha string) obj {
	return obj{"fingerprint": fp, "decision": "fix", "outcome": "fixed", "commit": sha, "test": "TestIt", "harm": "none",
		"reachable_by": "a.go:1", "loses": "a caller reads a wrong value", "needs": []any{}}
}

// refusedReport is what record prints for a report that does not hold
// together.
func refusedReport(errs ...string) string {
	return refusedWith("refused: the report does not hold together; the step was not recorded and is still open.\n", errs)
}

// refusedAcceptanceReport is what record prints for a report that does not
// hold together and claims an acceptance the owner never recorded.
func refusedAcceptanceReport(errs ...string) string {
	return refusedWith("refused: the report does not hold together; the step was not recorded and is still open. "+
		"Each acceptance the owner never recorded is noted under refused_acceptances.\n", errs)
}

func refusedWith(head string, errs []string) string {
	out := head + "Correct the report and run record again:\n"
	for _, e := range errs {
		out += "  - " + e + "\n"
	}
	return out
}

// violating is what record prints for a report that contradicts git or the
// contract and can still be corrected.
func violating(errs ...string) string {
	out := "refused: the report contradicts git or the contract; the step was not recorded and is still open. " +
		"The phase is rejected at 3 such reports.\n" +
		"Correct what is wrong, keep every other judgement as it was given, and run record again:\n"
	for _, e := range errs {
		out += "  - " + e + "\n"
	}
	return out
}

// rejectedFor is what record prints once the phase is rejected.
func rejectedFor(reason string, errs ...string) string {
	out := "triage rejected: " + reason + ". The owner decides what happens to the step: ask them.\n"
	for _, e := range errs {
		out += "  - " + e + "\n"
	}
	return out
}

// wantViolations fails unless the phase is open and holds one rejected report
// for each of errs.
func (r *repo) wantViolations(errs ...[]string) {
	r.t.Helper()
	st := r.status()
	if st["next"] != "open" {
		r.t.Errorf("the phase is %v, not open: %v", st["next"], st)
	}
	var got [][]string
	for _, raw := range ledgerdoc.AsList(st["violations"]) {
		got = append(got, ledgerdoc.AsStrings(raw.(map[string]any)["errors"]))
	}
	if !reflect.DeepEqual(got, errs) {
		r.t.Errorf("the open step holds the violations %v, want %v", got, errs)
	}
}

// wantFailure fails unless res exited 1 printing exactly stderr and nothing
// on stdout.
func wantFailure(t *testing.T, what string, res result, stderr string) {
	t.Helper()
	if res.code != 1 || res.stderr != stderr || res.stdout != "" {
		t.Errorf("%s exited %d\nstdout: %s\nstderr:\n%s\nwant stderr:\n%s", what, res.code, res.stdout, res.stderr, stderr)
	}
}

func wantFields(t *testing.T, what string, got map[string]any, want map[string]any) {
	t.Helper()
	for k, v := range want {
		gv, ok := got[k]
		if !ok {
			t.Errorf("%s has no %q, want %v", what, k, v)
			continue
		}
		if !reflect.DeepEqual(gv, v) {
			t.Errorf("%s %q = %#v, want %#v", what, k, gv, v)
		}
	}
}

// A ledger whose last recorded head left the branch's history describes
// commits the branch does not have.
func TestALedgerWhoseHistoryWasRewrittenIsLost(t *testing.T) {
	r := newRepo(t)
	r.commit("a.go", 1)
	r.mustBegin("pass")
	recorded := r.head()
	r.mustRecordPass([]any{}, []any{})
	r.git("reset", "--quiet", "--hard", "HEAD~1")
	r.commit("a.go", 2)
	wantFields(t, "status after a rewrite", r.status(), map[string]any{"ledger_state": "lost",
		"lost_reason": "its last recorded head " + recorded[:12] + " is not in this branch's history"})
}

// A pass that landed commits needs another, reviewing from where it began; a
// clean phase whose HEAD moved on reopens; once the cap is spent the phase is
// capped instead.
func TestThePhaseReviewsWhatNoPassHasAndStopsAtItsCap(t *testing.T) {
	r := newRepo(t)
	if res := r.begin(reviewloop.BeginOptions{Max: 2}); res.code != 0 {
		t.Fatalf("begin exited %d:\n%s", res.code, res.stderr)
	}
	first := r.head()
	sha := r.commit("a.go", 1)
	r.mustRecordPass([]any{finding("fp-1", "RED")}, []any{fixedBy("fp-1", sha)})
	wantFields(t, "a phase whose first pass landed a fix", r.status(),
		map[string]any{"next": "review", "base": first, "head": sha, "passes": 1.0})
	out := r.mustBegin("pass")
	wantFields(t, "the second pass", out, map[string]any{"pass_number": 2.0, "review_base": first, "reopened": false})
	sha2 := r.commit("a.go", 2)
	r.mustRecordPass([]any{finding("fp-2", "RED")}, []any{fixedBy("fp-2", sha2)})
	wantFields(t, "a phase that spent its cap on fixes", r.status(),
		map[string]any{"next": "capped", "unreviewed": []any{sha2}, "passes": 2.0})
	wantFailure(t, "a pass past the cap", r.begin(reviewloop.BeginOptions{}),
		"refused: the phase is capped; a pass begins only when it is review\n")

	r = newRepo(t)
	if res := r.begin(reviewloop.BeginOptions{Max: 2}); res.code != 0 {
		t.Fatalf("begin exited %d:\n%s", res.code, res.stderr)
	}
	clean := r.head()
	r.mustRecordPass([]any{}, []any{})
	wantFields(t, "a pass that found nothing", r.status(), map[string]any{"next": "clean"})
	later := r.commit("a.go", 1)
	wantFields(t, "a clean phase whose HEAD moved on", r.status(),
		map[string]any{"next": "review", "base": clean, "head": later, "reopened": true, "clean_at": clean})
	out = r.mustBegin("pass")
	wantFields(t, "the reopened pass", out, map[string]any{"pass_number": 2.0, "review_base": clean, "reopened": true})
	r.mustRecordPass([]any{}, []any{})
	last := r.commit("a.go", 2)
	wantFields(t, "a clean phase with its cap spent and HEAD moved on", r.status(),
		map[string]any{"next": "capped", "unreviewed": []any{last}, "clean_at": later})
}

// begin runs unprompted, and raising a cap is the owner's decision: a --max
// above the stored cap is refused without naming a command that raises it,
// moving nothing, whether the phase is capped or not.
func TestBeginRefusesToRaiseAnExistingCap(t *testing.T) {
	r := newRepo(t)
	var lastFix string
	for n := 1; n <= reviewloop.DefaultMax; n++ {
		r.mustBegin("pass")
		// Each finding is in a file of its own, so none lands on an earlier fix.
		file, fp := fmt.Sprintf("f%d.go", n), fmt.Sprintf("fp-%d", n)
		lastFix = r.commit(file, n)
		r.mustRecordPass([]any{with(finding(fp, "RED"), obj{"path": file})}, []any{fixedBy(fp, lastFix)})
	}
	capped := map[string]any{"next": "capped", "unreviewed": []any{lastFix},
		"max": float64(reviewloop.DefaultMax), "passes": float64(reviewloop.DefaultMax)}
	wantFields(t, "a phase that spent the default cap", r.status(), capped)
	for _, max := range []int{reviewloop.DefaultMax + 1, reviewloop.Cap} {
		wantFailure(t, fmt.Sprintf("a begin with --max %d on a capped phase", max),
			r.begin(reviewloop.BeginOptions{Max: max, MaxGiven: true}),
			"refused: the phase's cap is 5; raising it is the owner's decision\n")
	}
	wantFailure(t, "a begin past the ceiling", r.begin(reviewloop.BeginOptions{Max: reviewloop.Cap + 1, MaxGiven: true}),
		"refused: --max must be between 1 and 10\n")
	ledger := r.ledger()
	if ledger["max"] != float64(reviewloop.DefaultMax) || ledger["open"] != nil {
		t.Errorf("a refused begin changed the ledger: max %v, open %v", ledger["max"], ledger["open"])
	}
	wantFields(t, "the phase after the refused begins", r.status(), capped)

	r = newRepo(t)
	if res := r.begin(reviewloop.BeginOptions{Max: 3, MaxGiven: true}); res.code != 0 {
		t.Fatalf("begin exited %d:\n%s", res.code, res.stderr)
	}
	r.mustRecordPass([]any{}, []any{})
	r.commit("a.go", 1)
	wantFailure(t, "a begin with --max above the stored cap", r.begin(reviewloop.BeginOptions{Max: 4, MaxGiven: true}),
		"refused: the phase's cap is 3; raising it is the owner's decision\n")
	if got := r.ledger()["open"]; got != nil {
		t.Errorf("a refused begin opened a step: %v", got)
	}
}

// A --max given to begin at or below the stored cap is accepted and changes
// nothing: the cap is never lowered.
func TestBeginWithMaxAtOrBelowTheStoredCapChangesNothing(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.mustRecordPass([]any{}, []any{})
	r.commit("a.go", 1)
	res := r.begin(reviewloop.BeginOptions{Max: 3, MaxGiven: true})
	if res.code != 0 {
		t.Fatalf("a begin with a lower --max exited %d:\n%s", res.code, res.stderr)
	}
	wantFields(t, "a begin with a lower --max", res.out(t), map[string]any{"max": float64(reviewloop.DefaultMax), "step_state": "opened"})
	if got := r.ledger()["max"]; got != float64(reviewloop.DefaultMax) {
		t.Errorf("the stored cap is %v after a lower --max, want %d", got, reviewloop.DefaultMax)
	}
	same := r.begin(reviewloop.BeginOptions{Max: reviewloop.DefaultMax, MaxGiven: true})
	if same.code != 0 {
		t.Fatalf("a begin with --max equal to the stored cap exited %d:\n%s", same.code, same.stderr)
	}
	wantFields(t, "a begin with --max equal to the stored cap", same.out(t),
		map[string]any{"max": float64(reviewloop.DefaultMax), "step_state": "resumed"})
}

// A raise lifts the stored cap, and a capped phase whose last pass landed
// fixes reads review from where that pass began. A cap equal to or below the
// stored one is refused and leaves the stored cap as it was.
func TestARaiseNeverLowersTheCap(t *testing.T) {
	r := newRepo(t)
	if res := r.begin(reviewloop.BeginOptions{Max: 1}); res.code != 0 {
		t.Fatalf("begin exited %d:\n%s", res.code, res.stderr)
	}
	first := r.head()
	sha := r.commit("a.go", 1)
	r.mustRecordPass([]any{finding("fp-1", "RED")}, []any{fixedBy("fp-1", sha)})
	wantFields(t, "a phase at its cap", r.status(), map[string]any{"next": "capped", "unreviewed": []any{sha}})

	unchanged := func(what string, max int, stored float64) {
		t.Helper()
		wantFailure(t, what, r.raise(max), fmt.Sprintf("refused: --max must be above the current cap of %v\n", stored))
		if got := r.ledger()["max"]; got != stored {
			t.Errorf("the stored cap is %v after %s, want %v", got, what, stored)
		}
	}
	unchanged("a raise to the stored cap", 1, 1)
	wantFields(t, "the phase after a refused raise", r.status(), map[string]any{"next": "capped"})

	res := r.raise(2)
	if res.code != 0 || res.stderr != "" {
		t.Fatalf("a raise exited %d:\n%s", res.code, res.stderr)
	}
	wantFields(t, "the raise", res.out(t), map[string]any{"raised_from": 1.0,
		"max": 2.0, "next": "review", "base": first, "head": sha})
	if got := r.ledger()["max"]; got != 2.0 {
		t.Errorf("the stored cap is %v after the raise, want 2", got)
	}
	unchanged("a raise to the cap just raised to", 2, 2)
	unchanged("a lower cap", 1, 2)

	out := r.mustBegin("pass")
	wantFields(t, "the pass after the raise", out, map[string]any{"pass_number": 2.0, "review_base": first, "max": 2.0})

	res = r.raise(reviewloop.Cap)
	if res.code != 0 {
		t.Fatalf("a raise to the ceiling exited %d:\n%s", res.code, res.stderr)
	}
	wantFields(t, "a raise to the ceiling", res.out(t),
		map[string]any{"raised_from": 2.0, "max": float64(reviewloop.Cap)})
}

// A capped phase's unreviewed commits run from its last pass's start to HEAD,
// so a commit made while it sits capped is listed beside the pass's own fix.
func TestACappedPhaseListsCommitsMadeAfterItsLastFix(t *testing.T) {
	r := newRepo(t)
	if res := r.begin(reviewloop.BeginOptions{Max: 1}); res.code != 0 {
		t.Fatalf("begin exited %d:\n%s", res.code, res.stderr)
	}
	fix := r.commit("a.go", 1)
	r.mustRecordPass([]any{finding("fp-1", "RED")}, []any{fixedBy("fp-1", fix)})
	later := r.commit("b.go", 1)
	wantFields(t, "a capped phase with a commit made since", r.status(),
		map[string]any{"next": "capped", "unreviewed": []any{fix, later}})
}

// A phase that ends capped or stalled while dismissals await the Dismissal
// check answers check first, naming the ending it resumes to, and answers that
// ending once the check is recorded: never clean, with every commit no review
// has read listed, an overturn's fix among them.
func TestAPhaseThatEndsCappedOrStalledRunsTheDismissalCheckFirst(t *testing.T) {
	unfixed := heldReal(obj{"fingerprint": "fp-1", "decision": "escalate", "escalation": "reproduced", "outcome": "unfixed"})
	agree := []any{obj{"fingerprint": "fp-2", "verdict": "agree", "reason": "it holds"}}
	for _, c := range []struct {
		name string
		max  int
		// pass lands the phase's only pass and returns the commits it made.
		pass func(r *repo) []string
		// check records the Dismissal check and returns the commits it made.
		check  func(r *repo) []string
		before func(commits []string) map[string]any
		after  func(commits []string) map[string]any
	}{
		{"capped", 1,
			func(r *repo) []string {
				fix := r.commit("a.go", 1)
				r.mustRecordPass([]any{finding("fp-1", "RED"), finding("fp-2", "RED")},
					[]any{fixedBy("fp-1", fix), dismissal("fp-2")})
				return []string{fix}
			},
			func(r *repo) []string {
				mustHold(r.t, r.recordCheck(agree, []any{}))
				return nil
			},
			func(commits []string) map[string]any {
				return map[string]any{"next": "check", "then": "capped", "unreviewed": strs(commits), "dismissals_unchecked": 1.0}
			},
			func(commits []string) map[string]any {
				return map[string]any{"next": "capped", "unreviewed": strs(commits), "dismissals_unchecked": 0.0}
			}},
		{"stalled", reviewloop.DefaultMax,
			func(r *repo) []string {
				r.mustRecordPass([]any{finding("fp-1", "RED"), finding("fp-2", "RED")}, []any{unfixed, dismissal("fp-2")})
				return nil
			},
			func(r *repo) []string {
				mustHold(r.t, r.recordCheck(agree, []any{}))
				return nil
			},
			func([]string) map[string]any {
				return map[string]any{"next": "check", "then": "stalled", "standing": []any{"fp-1"}, "dismissals_unchecked": 1.0}
			},
			func([]string) map[string]any {
				return map[string]any{"next": "stalled", "standing": []any{"fp-1"}, "dismissals_unchecked": 0.0}
			}},
		{"an overturn fixed at the cap", 1,
			func(r *repo) []string {
				fix := r.commit("a.go", 1)
				r.mustRecordPass([]any{finding("fp-1", "RED"), finding("fp-2", "RED")},
					[]any{fixedBy("fp-1", fix), dismissal("fp-2")})
				return []string{fix}
			},
			func(r *repo) []string {
				sha := r.commit("b.go", 1)
				mustHold(r.t, r.recordCheck([]any{obj{"fingerprint": "fp-2", "verdict": "overturn"}},
					[]any{obj{"fingerprint": "fp-2", "outcome": "fixed", "commit": sha, "test": "TestTwo", "fix_files": []string{"b.go"}}}))
				return []string{sha}
			},
			func(commits []string) map[string]any {
				return map[string]any{"next": "check", "then": "capped", "unreviewed": strs(commits)}
			},
			func(commits []string) map[string]any {
				return map[string]any{"next": "capped", "unreviewed": strs(commits)}
			}},
		{"an overturn left unfixed at the cap", 1,
			func(r *repo) []string {
				fix := r.commit("a.go", 1)
				r.mustRecordPass([]any{finding("fp-1", "RED"), finding("fp-2", "RED")},
					[]any{fixedBy("fp-1", fix), dismissal("fp-2")})
				return []string{fix}
			},
			func(r *repo) []string {
				mustHold(r.t, r.recordCheck([]any{obj{"fingerprint": "fp-2", "verdict": "overturn"}},
					[]any{obj{"fingerprint": "fp-2", "outcome": "unfixed"}}))
				return nil
			},
			func(commits []string) map[string]any {
				return map[string]any{"next": "check", "then": "capped", "unreviewed": strs(commits)}
			},
			func([]string) map[string]any {
				return map[string]any{"next": "stalled", "standing": []any{"fp-2"}}
			}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t)
			if res := r.begin(reviewloop.BeginOptions{Max: c.max}); res.code != 0 {
				t.Fatalf("begin exited %d:\n%s", res.code, res.stderr)
			}
			commits := c.pass(r)
			wantFields(t, "the phase before the check", r.status(), c.before(commits))
			wantFailure(t, "a pass before the check", r.begin(reviewloop.BeginOptions{}),
				"refused: the phase is check; a pass begins only when it is review\n")
			wantFields(t, "the check", r.mustBegin("check"), map[string]any{"step_state": "opened", "pass_number": 1.0})
			commits = append(commits, c.check(r)...)
			st := r.status()
			wantFields(t, "the phase after the check", st, c.after(commits))
			if then, ok := st["then"]; ok {
				t.Errorf("the phase after the check still names then %v", then)
			}
			wantFailure(t, "a second check", r.begin(reviewloop.BeginOptions{Step: "check"}),
				fmt.Sprintf("refused: the phase is %s; the check begins only when it is check\n", c.after(commits)["next"]))
		})
	}
}

// A phase with nothing awaiting the Dismissal check answers what it ends as,
// and the check opens on none of them, nor on a phase due a review.
func TestTheDismissalCheckOpensOnlyWhenDismissalsAwaitIt(t *testing.T) {
	for _, c := range []struct {
		name string
		max  int
		pass func(r *repo)
		want map[string]any
	}{
		{"capped", 1, func(r *repo) {
			fix := r.commit("a.go", 1)
			r.mustRecordPass([]any{finding("fp-1", "RED")}, []any{fixedBy("fp-1", fix)})
		}, map[string]any{"next": "capped"}},
		{"review", 2, func(r *repo) {
			fix := r.commit("a.go", 1)
			r.mustRecordPass([]any{finding("fp-1", "RED"), finding("fp-2", "RED")}, []any{fixedBy("fp-1", fix), dismissal("fp-2")})
		}, map[string]any{"next": "review", "dismissals_unchecked": 1.0}},
		{"clean", 1, func(r *repo) {
			r.mustRecordPass([]any{}, []any{})
		}, map[string]any{"next": "clean"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t)
			if res := r.begin(reviewloop.BeginOptions{Max: c.max}); res.code != 0 {
				t.Fatalf("begin exited %d:\n%s", res.code, res.stderr)
			}
			c.pass(r)
			st := r.status()
			wantFields(t, "the phase", st, c.want)
			if then, ok := st["then"]; ok {
				t.Errorf("a phase with nothing awaiting the check names then %v", then)
			}
			wantFailure(t, "the check", r.begin(reviewloop.BeginOptions{Step: "check"}),
				fmt.Sprintf("refused: the phase is %s; the check begins only when it is check\n", c.want["next"]))
		})
	}
}

// strs is commits as status prints them.
func strs(commits []string) []any {
	out := make([]any, len(commits))
	for n, c := range commits {
		out[n] = c
	}
	return out
}

// The pass after a step that landed fixes reviews up to HEAD, not to the head
// that step ended at: a commit made since, while the phase sat capped, is
// otherwise outside every review range, and a next pass that lands nothing
// leaves the phase clean at a head no review read.
func TestAPassAfterARaisedCapReviewsCommitsMadeWhileCapped(t *testing.T) {
	r := newRepo(t)
	if res := r.begin(reviewloop.BeginOptions{Max: 1}); res.code != 0 {
		t.Fatalf("begin exited %d:\n%s", res.code, res.stderr)
	}
	first := r.head()
	fix := r.commit("a.go", 1)
	r.mustRecordPass([]any{finding("fp-1", "RED")}, []any{fixedBy("fp-1", fix)})
	wantFields(t, "a phase at its cap", r.status(), map[string]any{"next": "capped", "unreviewed": []any{fix}})
	later := r.commit("b.go", 1)

	if res := r.raise(2); res.code != 0 {
		t.Fatalf("a raise exited %d:\n%s", res.code, res.stderr)
	}
	wantFields(t, "a raised phase with a commit made while capped", r.status(),
		map[string]any{"next": "review", "base": first, "head": later})

	out := r.mustBegin("pass")
	wantFields(t, "the pass after the raise", out, map[string]any{"pass_number": 2.0, "review_base": first, "began_at": later})
}

// Without --max a resumed ledger keeps its stored cap, whatever the default.
func TestABeginWithoutMaxKeepsTheStoredCap(t *testing.T) {
	for _, max := range []int{3, reviewloop.Cap} {
		r := newRepo(t)
		if res := r.begin(reviewloop.BeginOptions{Max: max, MaxGiven: true}); res.code != 0 {
			t.Fatalf("begin exited %d:\n%s", res.code, res.stderr)
		}
		r.mustRecordPass([]any{}, []any{})
		r.commit("a.go", 1)
		out := r.mustBegin("pass")
		wantFields(t, "a begin without --max", out, map[string]any{"max": float64(max), "ledger_state": "resumed"})
	}
}

func TestRecordRefusesWithNoStepToRecord(t *testing.T) {
	r := newRepo(t)
	wantFailure(t, "a record with no ledger", r.recordPass([]any{}, []any{}), "refused: no ledger to record into (absent)\n")
	r.mustBegin("pass")
	wantFailure(t, "a record of neither document", r.record(RecordOptions{Report: r.doc("r.json", obj{})}),
		"refused: give exactly one of --findings (a pass) or --verdicts (the check)\n")
	wantFailure(t, "a record of both documents", r.record(RecordOptions{Findings: "f", Verdicts: "v", Report: "r"}),
		"refused: give exactly one of --findings (a pass) or --verdicts (the check)\n")
	wantFailure(t, "a check recorded into a pass", r.recordCheck([]any{}, []any{}),
		"refused: the open step is a pass, not a check\n")
	missing := filepath.Join(r.files, "missing.json")
	res := r.record(RecordOptions{Findings: missing, Report: missing})
	wantFailure(t, "a record from a missing review", res, "refused: "+missing+": open "+missing+": no such file or directory\n")
	res = r.record(RecordOptions{Findings: r.doc("f.json", obj{}), Report: missing})
	wantFailure(t, "a record from a missing report", res, "refused: "+missing+": open "+missing+": no such file or directory\n")
	bad := filepath.Join(r.files, "bad.json")
	if err := os.WriteFile(bad, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	wantFailure(t, "a record from a review that does not parse", r.record(RecordOptions{Findings: bad, Report: bad}),
		"refused: "+bad+": unexpected EOF\n")
	r.mustRecordPass([]any{}, []any{})
	wantFailure(t, "a record with nothing open", r.recordPass([]any{}, []any{}), "refused: no step is open: run begin first\n")
	r.writeFile(".git/agtk-review-ledger/feat/local.json", "{")
	wantFailure(t, "a record into a lost ledger", r.recordPass([]any{}, []any{}),
		"refused: no ledger to record into (unreadable: unexpected EOF)\n")
}

// A document named by a relative path is read from the repository, as the
// loop that names it runs there.
func TestARelativeDocumentIsReadFromTheRepository(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.writeFile("../review.json", `{"findings": []}`)
	r.writeFile("../report.json", `[]`)
	res := r.record(RecordOptions{Findings: "../review.json", Report: "../report.json"})
	wantFailure(t, "a report that is not an object", res, violating("the report entries are a NoneType, not a list"))
	r.wantViolations([]string{"the report entries are a NoneType, not a list"})
}
