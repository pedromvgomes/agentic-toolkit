package triagecheck

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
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
	// git reports a repository's real path, so the expected ledger paths must be
	// built from the real path too: on macOS a temp directory sits behind the
	// /var -> /private/var symlink.
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &repo{t: t, dir: dir, files: t.TempDir(), bin: t.TempDir()}
	for name, target := range map[string]string{"git": git, "sh": sh} {
		if err := os.Symlink(target, filepath.Join(r.bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", r.bin)
	r.git("init", "--quiet", "-b", "feat")
	r.commit("a.go", 0)
	return r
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

func (r *repo) begin(b BeginOptions) result {
	r.t.Helper()
	if b.Phase == "" {
		b.Phase = "local"
	}
	if b.Step == "" {
		b.Step = "pass"
	}
	if b.Max == 0 {
		b.Max = DefaultMax
	}
	return r.run(func(o Options) (int, error) { return Begin(o, b) })
}

// mustBegin opens step, fails the test unless it opened, and returns what
// begin printed.
func (r *repo) mustBegin(step string) map[string]any {
	r.t.Helper()
	res := r.begin(BeginOptions{Step: step})
	if res.code != 0 || res.stderr != "" {
		r.t.Fatalf("begin %s exited %d:\n%s", step, res.code, res.stderr)
	}
	return res.out(r.t)
}

func (r *repo) record(o RecordOptions) result {
	r.t.Helper()
	o.Phase = "local"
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
	res := r.run(func(o Options) (int, error) { return Status(o, "local") })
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
	return obj{"fingerprint": fp, "decision": "fix", "outcome": "fixed", "commit": sha, "test": "TestIt", "harm": "none"}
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

// unreliable is what record prints for a step that contradicts git or the
// contract.
func unreliable(errs ...string) string {
	out := "triage unreliable:\n"
	for _, e := range errs {
		out += "  - " + e + "\n"
	}
	return out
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

// A ledger is keyed by branch, so a checkout on no branch has none to keep.
// A command given nowhere to write still reports its refusal by its status.
func TestADetachedHeadHasNoLedger(t *testing.T) {
	r := newRepo(t)
	r.git("checkout", "--quiet", "--detach")
	wantFailure(t, "path on a detached HEAD", r.run(func(o Options) (int, error) { return Path(o, "local") }),
		"refused: HEAD is detached: the ledger is keyed by branch\n")
	if code, err := Path(Options{Dir: r.dir}, "local"); code != 1 || err != nil {
		t.Errorf("path with no streams on a detached HEAD = %d, %v", code, err)
	}
	r.git("checkout", "--quiet", "feat")
	if code, err := Path(Options{Dir: r.dir}, "local"); code != 0 || err != nil {
		t.Errorf("path with no streams = %d, %v", code, err)
	}
}

func TestPathPrintsTheLedgerUnderTheGitDirectory(t *testing.T) {
	r := newRepo(t)
	res := r.run(func(o Options) (int, error) { return Path(o, "pr") })
	want := filepath.Join(r.dir, ".git", "agtk-review-ledger", "feat", "pr.json") + "\n"
	if res.code != 0 || res.stdout != want || res.stderr != "" {
		t.Errorf("path = %d %q %q, want %q", res.code, res.stdout, res.stderr, want)
	}
}

// failingWriter refuses every write.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("the pipe is closed") }

// A command that cannot write what it found fails with the write's error, not
// with a status a loop would read as a step that held.
func TestACommandThatCannotWriteFails(t *testing.T) {
	r := newRepo(t)
	for name, run := range map[string]func(Options) (int, error){
		"path":   func(o Options) (int, error) { return Path(o, "local") },
		"status": func(o Options) (int, error) { return Status(o, "local") },
		"begin":  func(o Options) (int, error) { return Begin(o, BeginOptions{Phase: "local", Step: "pass", Max: Cap}) },
	} {
		code, err := run(Options{Dir: r.dir, Stdout: failingWriter{}})
		if code != 0 || err == nil || err.Error() != "the pipe is closed" {
			t.Errorf("%s with a closed stdout = %d, %v", name, code, err)
		}
	}
}

func TestStatusReportsAnAbsentLedgerAsAPhaseToReview(t *testing.T) {
	r := newRepo(t)
	wantFields(t, "status", r.status(), map[string]any{"ledger_state": "absent", "lost_reason": nil,
		"next": "review", "base": nil, "passes": 0.0, "ledger": r.ledgerFile()})
}

// A ledger the checker cannot read is set aside rather than trusted: status
// says why, and begin moves it out of the way and starts again.
func TestAnUnreadableLedgerIsSetAside(t *testing.T) {
	for _, c := range []struct{ name, body, reason string }{
		{"not JSON", "{", "unreadable: unexpected EOF"},
		{"wrong shape", `{"version": 1}`, "unreadable: the ledger has no 'phase'"},
		{"not a ledger", `[]`, "unreadable: the ledger is a list, not an object"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t)
			r.writeFile(".git/agtk-review-ledger/feat/local.json", c.body)
			wantFields(t, "status", r.status(), map[string]any{"ledger_state": "lost", "lost_reason": c.reason, "next": "review"})
			out := r.mustBegin("pass")
			wantFields(t, "begin", out, map[string]any{"ledger_state": "lost", "lost_reason": c.reason, "pass_number": 1.0})
			lost, _ := filepath.Glob(r.ledgerFile() + ".lost-*")
			if len(lost) != 1 {
				t.Errorf("the unreadable ledger was not set aside: %v", lost)
			}
		})
	}
	r := newRepo(t)
	if err := os.MkdirAll(r.ledgerFile(), 0o750); err != nil {
		t.Fatal(err)
	}
	if st := r.status(); !strings.HasPrefix(fmt.Sprint(st["lost_reason"]), "unreadable: read ") {
		t.Errorf("status of a ledger that is a directory = %v", st)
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

// A refused cap leaves a lost ledger where it is, so the retry still reports
// the phase's ledger lost rather than created.
func TestBeginWithAnInvalidMaxLeavesALostLedgerInPlace(t *testing.T) {
	r := newRepo(t)
	r.writeFile(".git/agtk-review-ledger/feat/local.json", "{")
	wantFailure(t, "a cap above the ceiling on a lost ledger", r.begin(BeginOptions{Max: Cap + 1, MaxGiven: true}),
		"refused: --max must be between 1 and 10\n")
	if lost, _ := filepath.Glob(r.ledgerFile() + ".lost-*"); len(lost) != 0 {
		t.Errorf("a refused begin set the lost ledger aside: %v", lost)
	}
	wantFields(t, "begin with a valid cap", r.mustBegin("pass"),
		map[string]any{"ledger_state": "lost", "lost_reason": "unreadable: unexpected EOF"})
}

// A lost ledger's stored cap cannot be read, so begin replaces it with a
// ledger capped at the default whatever --max it is given. A --max above the
// default is reported as clamped rather than refused, so the recovery takes one
// begin, and the owner raises the new ledger's cap with raise-cap.
func TestBeginReplacesALostLedgerAtTheDefaultCap(t *testing.T) {
	for _, c := range []struct {
		name    string
		b       BeginOptions
		clamped any
		want    int
	}{
		{"no --max", BeginOptions{Max: DefaultMax}, nil, DefaultMax},
		{"a --max not given", BeginOptions{Max: Cap}, nil, DefaultMax},
		{"the default --max", BeginOptions{Max: DefaultMax, MaxGiven: true}, nil, DefaultMax},
		{"a --max below the default", BeginOptions{Max: 1, MaxGiven: true}, nil, 1},
		{"a --max one below the default", BeginOptions{Max: DefaultMax - 1, MaxGiven: true}, nil, DefaultMax - 1},
		{"a --max one above the default", BeginOptions{Max: DefaultMax + 1, MaxGiven: true}, float64(DefaultMax + 1), DefaultMax},
		{"the ceiling --max", BeginOptions{Max: Cap, MaxGiven: true}, float64(Cap), DefaultMax},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t)
			r.writeFile(".git/agtk-review-ledger/feat/local.json", "{")
			res := r.begin(c.b)
			if res.code != 0 || res.stderr != "" {
				t.Fatalf("begin over a lost ledger exited %d:\n%s", res.code, res.stderr)
			}
			out := res.out(t)
			wantFields(t, "begin", out, map[string]any{"ledger_state": "lost",
				"lost_reason": "unreadable: unexpected EOF", "max": float64(c.want)})
			if got, ok := out["max_clamped_from"]; ok != (c.clamped != nil) || got != c.clamped {
				t.Errorf("begin reported max_clamped_from %#v (present %v), want %#v", got, ok, c.clamped)
			}
			if got := r.ledger()["max"]; got != float64(c.want) {
				t.Errorf("the replacement ledger's cap is %v, want %d", got, c.want)
			}
		})
	}
}

// The owner raises the cap of a ledger that replaced a lost one as of any
// other ledger.
func TestTheOwnerRaisesTheCapOfALedgerThatReplacedALostOne(t *testing.T) {
	r := newRepo(t)
	r.writeFile(".git/agtk-review-ledger/feat/local.json", "{")
	if res := r.begin(BeginOptions{Max: Cap, MaxGiven: true}); res.code != 0 {
		t.Fatalf("begin over a lost ledger exited %d:\n%s", res.code, res.stderr)
	}
	if res := r.raiseCap(Cap); res.code != 0 || res.stderr != "" {
		t.Fatalf("raise-cap exited %d:\n%s", res.code, res.stderr)
	}
	if got := r.ledger()["max"]; got != float64(Cap) {
		t.Errorf("the raised cap is %v, want %d", got, Cap)
	}
}

// A phase with no ledger at all takes the --max begin is given, up to the
// ceiling, and reports nothing clamped.
func TestBeginCreatesAMissingLedgerWithTheGivenCap(t *testing.T) {
	r := newRepo(t)
	out := r.begin(BeginOptions{Max: Cap, MaxGiven: true}).out(t)
	wantFields(t, "begin", out, map[string]any{"ledger_state": "created", "max": float64(Cap)})
	if got, ok := out["max_clamped_from"]; ok {
		t.Errorf("begin on a missing ledger reported max_clamped_from %v", got)
	}
	if got := r.ledger()["max"]; got != float64(Cap) {
		t.Errorf("the created ledger's cap is %v, want %d", got, Cap)
	}
}

// path creates the ledger's directory, so a file saved beside the ledger by a
// shell redirect has somewhere to go before any step has begun.
func TestPathCreatesTheLedgerDirectory(t *testing.T) {
	r := newRepo(t)
	res := r.run(func(o Options) (int, error) { return Path(o, "local") })
	if res.code != 0 || res.stderr != "" {
		t.Fatalf("path exited %d:\n%s", res.code, res.stderr)
	}
	dir := filepath.Dir(strings.TrimSpace(res.stdout))
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Errorf("path did not create the ledger's directory %s: %v", dir, err)
	}
	if _, err := os.Stat(r.ledgerFile()); !os.IsNotExist(err) {
		t.Errorf("path created the ledger itself: %v", err)
	}
}

// The directory path creates holds no ledger, so status still reads the phase
// as one with no ledger yet.
func TestStatusReadsAnAbsentLedgerAsAbsentAfterPath(t *testing.T) {
	r := newRepo(t)
	r.run(func(o Options) (int, error) { return Path(o, "local") })
	wantFields(t, "status after path", r.status(), map[string]any{"ledger_state": "absent",
		"lost_reason": nil, "next": "review", "passes": 0.0})
}

func TestBeginRefusesWhatItCannotOpen(t *testing.T) {
	r := newRepo(t)
	for _, max := range []int{-1, Cap + 1} {
		wantFailure(t, fmt.Sprintf("a cap of %d", max), r.begin(BeginOptions{Max: max}),
			"refused: --max must be between 1 and 10\n")
	}
	wantFailure(t, "a check before any pass", r.begin(BeginOptions{Step: "check"}),
		"refused: the phase is review; the check begins only when it is check\n")
	wantFailure(t, "a resume with nothing open", r.begin(BeginOptions{Resume: true}),
		"refused: no step is open to resume; the phase is review\n")
	r.writeFile("a.go", "changed\n")
	wantFailure(t, "a begin over a modified file", r.begin(BeginOptions{}),
		"refused: tracked files are modified: commit before a step begins, so every change in it is a commit\n")
	if _, err := os.Stat(r.ledgerFile()); !os.IsNotExist(err) {
		t.Errorf("a refused begin wrote a ledger: %v", err)
	}
}

// The cap is read when the ledger is created, at either end of its range.
func TestBeginTakesACapFromOneToTen(t *testing.T) {
	for _, max := range []int{1, Cap} {
		r := newRepo(t)
		res := r.begin(BeginOptions{Max: max})
		if res.code != 0 {
			t.Fatalf("a cap of %d was refused:\n%s", max, res.stderr)
		}
		wantFields(t, "begin", res.out(t), map[string]any{"max": float64(max), "phase": "local", "branch": "feat",
			"ledger_state": "created", "step_state": "opened", "pass_number": 1.0, "review_base": nil,
			"reopened": false, "passes": 0.0, "dismissals_unchecked": 0.0, "next": "open", "step": "pass",
			"head_moved": false, "began_at": r.head()})
	}
}

// An open step is resumed, not reopened: the same step at the same HEAD, or
// with --resume past the commits it made since.
func TestAnOpenStepIsResumed(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	if _, ok := r.ledger()["open"].(map[string]any)["resumed"]; ok {
		t.Error("a step that was only opened is marked resumed")
	}
	out := r.mustBegin("pass")
	wantFields(t, "a second begin of the open pass", out, map[string]any{"step_state": "resumed",
		"ledger_state": "resumed", "pass_number": 1.0, "review_base": nil})
	if _, ok := r.ledger()["open"].(map[string]any)["resumed"]; !ok {
		t.Error("the resumed step does not record when it was resumed")
	}
	wantFailure(t, "the check while a pass is open", r.begin(BeginOptions{Step: "check"}),
		"refused: a pass step is open and recorded nothing; begin that step, not a check\n")

	start := r.head()
	r.commit("a.go", 1)
	wantFailure(t, "a begin after HEAD moved", r.begin(BeginOptions{}),
		"refused: a pass step is open and HEAD has moved since it began at "+start[:12]+": begin --step pass "+
			"--resume to keep its start, so the commits made since are accounted for when it is recorded\n")
	res := r.begin(BeginOptions{Resume: true})
	if res.code != 0 {
		t.Fatalf("a resume after HEAD moved exited %d:\n%s", res.code, res.stderr)
	}
	wantFields(t, "a resume after HEAD moved", res.out(t), map[string]any{"step_state": "resumed", "began_at": start, "head_moved": true})
	wantFields(t, "status", r.status(), map[string]any{"next": "open", "step": "pass", "head_moved": true, "began_at": start})

	// The branch is replaced by one that shares no history with the step's
	// start; the ledger has recorded no step, so it is still read.
	r.git("checkout", "--quiet", "--orphan", "other")
	r.commit("a.go", 3)
	r.git("branch", "--quiet", "-f", "feat", "HEAD")
	r.git("checkout", "--quiet", "feat")
	wantFailure(t, "a resume of a step whose start left the history", r.begin(BeginOptions{Resume: true}),
		"refused: the open pass step began at "+start[:12]+", which is not in this branch's history; "+
			"the commits it made cannot be accounted for\n")
}

// A pass that landed commits needs another, reviewing from where it began; a
// clean phase whose HEAD moved on reopens; once the cap is spent the phase is
// capped instead.
func TestThePhaseReviewsWhatNoPassHasAndStopsAtItsCap(t *testing.T) {
	r := newRepo(t)
	if res := r.begin(BeginOptions{Max: 2}); res.code != 0 {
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
	wantFailure(t, "a pass past the cap", r.begin(BeginOptions{}),
		"refused: the phase is capped; a pass begins only when it is review\n")

	r = newRepo(t)
	if res := r.begin(BeginOptions{Max: 2}); res.code != 0 {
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

// raiseCap runs the owner's raise of the local phase's cap to max.
func (r *repo) raiseCap(max int) result {
	r.t.Helper()
	return r.run(func(o Options) (int, error) { return RaiseCap(o, RaiseCapOptions{Phase: "local", Max: max}) })
}

// begin runs unprompted, and raising a cap is the owner's decision: a --max
// above the stored cap is refused without naming a command that raises it,
// moving nothing, whether the phase is capped or not.
func TestBeginRefusesToRaiseAnExistingCap(t *testing.T) {
	r := newRepo(t)
	var lastFix string
	for n := 1; n <= DefaultMax; n++ {
		r.mustBegin("pass")
		lastFix = r.commit("a.go", n)
		fp := fmt.Sprintf("fp-%d", n)
		r.mustRecordPass([]any{finding(fp, "RED")}, []any{fixedBy(fp, lastFix)})
	}
	capped := map[string]any{"next": "capped", "unreviewed": []any{lastFix},
		"max": float64(DefaultMax), "passes": float64(DefaultMax)}
	wantFields(t, "a phase that spent the default cap", r.status(), capped)
	for _, max := range []int{DefaultMax + 1, Cap} {
		wantFailure(t, fmt.Sprintf("a begin with --max %d on a capped phase", max),
			r.begin(BeginOptions{Max: max, MaxGiven: true}),
			"refused: the phase's cap is 5; raising it is the owner's decision\n")
	}
	wantFailure(t, "a begin past the ceiling", r.begin(BeginOptions{Max: Cap + 1, MaxGiven: true}),
		"refused: --max must be between 1 and 10\n")
	ledger := r.ledger()
	if ledger["max"] != float64(DefaultMax) || ledger["open"] != nil {
		t.Errorf("a refused begin changed the ledger: max %v, open %v", ledger["max"], ledger["open"])
	}
	wantFields(t, "the phase after the refused begins", r.status(), capped)

	r = newRepo(t)
	if res := r.begin(BeginOptions{Max: 3, MaxGiven: true}); res.code != 0 {
		t.Fatalf("begin exited %d:\n%s", res.code, res.stderr)
	}
	r.mustRecordPass([]any{}, []any{})
	r.commit("a.go", 1)
	wantFailure(t, "a begin with --max above the stored cap", r.begin(BeginOptions{Max: 4, MaxGiven: true}),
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
	res := r.begin(BeginOptions{Max: 3, MaxGiven: true})
	if res.code != 0 {
		t.Fatalf("a begin with a lower --max exited %d:\n%s", res.code, res.stderr)
	}
	wantFields(t, "a begin with a lower --max", res.out(t), map[string]any{"max": float64(DefaultMax), "step_state": "opened"})
	if got := r.ledger()["max"]; got != float64(DefaultMax) {
		t.Errorf("the stored cap is %v after a lower --max, want %d", got, DefaultMax)
	}
	same := r.begin(BeginOptions{Max: DefaultMax, MaxGiven: true})
	if same.code != 0 {
		t.Fatalf("a begin with --max equal to the stored cap exited %d:\n%s", same.code, same.stderr)
	}
	wantFields(t, "a begin with --max equal to the stored cap", same.out(t),
		map[string]any{"max": float64(DefaultMax), "step_state": "resumed"})
}

// raise-cap raises the stored cap, and a capped phase whose last pass landed
// fixes reads review from where that pass began. A cap equal to or below the
// stored one changes nothing and says so.
func TestRaiseCapRaisesAndNeverLowers(t *testing.T) {
	r := newRepo(t)
	if res := r.begin(BeginOptions{Max: 1}); res.code != 0 {
		t.Fatalf("begin exited %d:\n%s", res.code, res.stderr)
	}
	first := r.head()
	sha := r.commit("a.go", 1)
	r.mustRecordPass([]any{finding("fp-1", "RED")}, []any{fixedBy("fp-1", sha)})
	wantFields(t, "a phase at its cap", r.status(), map[string]any{"next": "capped", "unreviewed": []any{sha}})

	unchanged := func(what string, max int, stored float64) map[string]any {
		t.Helper()
		res := r.raiseCap(max)
		if res.code != 0 || res.stderr != "" {
			t.Fatalf("%s exited %d:\n%s", what, res.code, res.stderr)
		}
		out := res.out(t)
		wantFields(t, what, out, map[string]any{"cap_state": "unchanged", "max": stored})
		if raised, ok := out["max_raised_from"]; ok {
			t.Errorf("%s reported a raise from %v", what, raised)
		}
		if got := r.ledger()["max"]; got != stored {
			t.Errorf("the stored cap is %v after %s, want %v", got, what, stored)
		}
		return out
	}
	out := unchanged("a raise to the stored cap", 1, 1)
	wantFields(t, "the phase after a raise that changed nothing", out, map[string]any{"next": "capped"})

	res := r.raiseCap(2)
	if res.code != 0 || res.stderr != "" {
		t.Fatalf("a raise exited %d:\n%s", res.code, res.stderr)
	}
	wantFields(t, "the raise", res.out(t), map[string]any{"cap_state": "raised", "max_raised_from": 1.0,
		"max": 2.0, "next": "review", "base": first, "head": sha})
	if got := r.ledger()["max"]; got != 2.0 {
		t.Errorf("the stored cap is %v after the raise, want 2", got)
	}
	unchanged("a raise to the cap just raised to", 2, 2)
	unchanged("a lower cap", 1, 2)

	out = r.mustBegin("pass")
	wantFields(t, "the pass after the raise", out, map[string]any{"pass_number": 2.0, "review_base": first, "max": 2.0})

	res = r.raiseCap(Cap)
	if res.code != 0 {
		t.Fatalf("a raise to the ceiling exited %d:\n%s", res.code, res.stderr)
	}
	wantFields(t, "a raise to the ceiling", res.out(t),
		map[string]any{"cap_state": "raised", "max_raised_from": 2.0, "max": float64(Cap)})
}

// A cap outside 1 to Cap is refused, and so is a phase with no ledger or a
// lost one; none of them writes a ledger.
func TestRaiseCapRefusesAboveTheCeilingAndWithoutALedger(t *testing.T) {
	r := newRepo(t)
	wantFailure(t, "a raise with no ledger", r.raiseCap(3),
		"refused: no ledger to raise the cap of (absent): a phase has a cap once a step has begun\n")
	if _, err := os.Stat(r.ledgerFile()); err == nil {
		t.Error("a raise with no ledger created one")
	}

	if err := os.MkdirAll(filepath.Dir(r.ledgerFile()), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.ledgerFile(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	res := r.raiseCap(3)
	if res.code != 1 || res.stdout != "" ||
		!strings.HasPrefix(res.stderr, "refused: no ledger to raise the cap of (unreadable: ") {
		t.Errorf("a raise of a lost ledger exited %d:\n%s%s", res.code, res.stdout, res.stderr)
	}
	if data, err := os.ReadFile(r.ledgerFile()); err != nil || string(data) != "{" {
		t.Errorf("a raise of a lost ledger moved it: %q, %v", data, err)
	}
	if err := os.Remove(r.ledgerFile()); err != nil {
		t.Fatal(err)
	}

	r.mustBegin("pass")
	for _, max := range []int{-1, 0, Cap + 1} {
		wantFailure(t, fmt.Sprintf("a raise to %d", max), r.raiseCap(max), "refused: --max must be between 1 and 10\n")
	}
	if got := r.ledger()["max"]; got != float64(DefaultMax) {
		t.Errorf("a refused raise changed the stored cap to %v", got)
	}
}

// The ledger is keyed by branch, so a raise on a detached HEAD is refused, and
// a ledger directory raise-cap cannot write to is an error, not a raise.
func TestRaiseCapReportsWhatStopsIt(t *testing.T) {
	raise := func(r *repo) (int, string, error) {
		var stdout, stderr bytes.Buffer
		code, err := RaiseCap(Options{Dir: r.dir, Stdout: &stdout, Stderr: &stderr}, RaiseCapOptions{Phase: "local", Max: Cap})
		return code, stdout.String() + stderr.String(), err
	}

	r := newRepo(t)
	r.git("checkout", "--quiet", "--detach")
	wantFailure(t, "a raise on a detached HEAD", r.raiseCap(Cap), "refused: HEAD is detached: the ledger is keyed by branch\n")

	r = newRepo(t)
	dir := filepath.Dir(filepath.Dir(r.ledgerFile()))
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o750) })
	if code, out, err := raise(r); err == nil || code != 0 || out != "" {
		t.Errorf("a raise that cannot take the ledger's lock = %d, %v:\n%s", code, err, out)
	}
	if err := os.Chmod(dir, 0o750); err != nil {
		t.Fatal(err)
	}

	r.mustBegin("pass")
	ledgers := filepath.Dir(r.ledgerFile())
	if err := os.Chmod(ledgers, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(ledgers, 0o750) })
	if code, out, err := raise(r); err == nil || code != 0 || out != "" {
		t.Errorf("a raise that cannot save the ledger = %d, %v:\n%s", code, err, out)
	}
	if err := os.Chmod(ledgers, 0o750); err != nil {
		t.Fatal(err)
	}
	if got := r.ledger()["max"]; got != float64(DefaultMax) {
		t.Errorf("a raise that could not save changed the stored cap to %v", got)
	}
}

// A capped phase's unreviewed commits run from its last pass's start to HEAD,
// so a commit made while it sits capped is listed beside the pass's own fix.
func TestACappedPhaseListsCommitsMadeAfterItsLastFix(t *testing.T) {
	r := newRepo(t)
	if res := r.begin(BeginOptions{Max: 1}); res.code != 0 {
		t.Fatalf("begin exited %d:\n%s", res.code, res.stderr)
	}
	fix := r.commit("a.go", 1)
	r.mustRecordPass([]any{finding("fp-1", "RED")}, []any{fixedBy("fp-1", fix)})
	later := r.commit("b.go", 1)
	wantFields(t, "a capped phase with a commit made since", r.status(),
		map[string]any{"next": "capped", "unreviewed": []any{fix, later}})
}

// The pass after a step that landed fixes reviews up to HEAD, not to the head
// that step ended at: a commit made since, while the phase sat capped, is
// otherwise outside every review range, and a next pass that lands nothing
// leaves the phase clean at a head no review read.
func TestAPassAfterARaisedCapReviewsCommitsMadeWhileCapped(t *testing.T) {
	r := newRepo(t)
	if res := r.begin(BeginOptions{Max: 1}); res.code != 0 {
		t.Fatalf("begin exited %d:\n%s", res.code, res.stderr)
	}
	first := r.head()
	fix := r.commit("a.go", 1)
	r.mustRecordPass([]any{finding("fp-1", "RED")}, []any{fixedBy("fp-1", fix)})
	wantFields(t, "a phase at its cap", r.status(), map[string]any{"next": "capped", "unreviewed": []any{fix}})
	later := r.commit("b.go", 1)

	if res := r.raiseCap(2); res.code != 0 {
		t.Fatalf("a raise exited %d:\n%s", res.code, res.stderr)
	}
	wantFields(t, "a raised phase with a commit made while capped", r.status(),
		map[string]any{"next": "review", "base": first, "head": later})

	out := r.mustBegin("pass")
	wantFields(t, "the pass after the raise", out, map[string]any{"pass_number": 2.0, "review_base": first, "began_at": later})
}

// Without --max a resumed ledger keeps its stored cap, whatever the default.
func TestABeginWithoutMaxKeepsTheStoredCap(t *testing.T) {
	for _, max := range []int{3, Cap} {
		r := newRepo(t)
		if res := r.begin(BeginOptions{Max: max, MaxGiven: true}); res.code != 0 {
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
	wantFailure(t, "a report that is not an object", res, unreliable("the report entries are a NoneType, not a list"))
	wantFields(t, "status", r.status(), map[string]any{"next": "unreliable",
		"reason": "pass 1: the report entries are a NoneType, not a list"})
}

// A git call that fails refuses the command, naming the call and git's own
// complaint.
func TestAFailingGitCallRefusesTheCommand(t *testing.T) {
	r := newRepo(t)
	r.git("checkout", "--quiet", "--orphan", "unborn")
	r.git("rm", "--quiet", "-r", "--cached", ".")
	if err := os.Remove(filepath.Join(r.dir, "a.go")); err != nil {
		t.Fatal(err)
	}
	res := r.begin(BeginOptions{})
	if res.code != 1 || !strings.HasPrefix(res.stderr, "refused: git rev-parse HEAD: fatal: ") || res.stdout != "" {
		t.Errorf("begin on an unborn branch exited %d:\n%s%s", res.code, res.stdout, res.stderr)
	}
}

// A save writes through a file of its own making: a link planted at the name
// beside the ledger is not followed, so what it points at is left alone.
func TestSaveDoesNotWriteThroughASymlinkBesideTheLedger(t *testing.T) {
	dir := t.TempDir()
	ledger := filepath.Join(dir, "ledgers", "local.json")
	if err := os.MkdirAll(filepath.Dir(ledger), 0o750); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "victim.txt")
	if err := os.WriteFile(target, []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, ledger+".tmp"); err != nil {
		t.Fatal(err)
	}
	if err := save(ledger, obj{"version": float64(Version)}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(target); string(got) != "untouched" {
		t.Errorf("the file the link points at was written: %q", got)
	}
	if got, err := os.ReadFile(ledger); err != nil || !strings.Contains(string(got), "version") {
		t.Errorf("the ledger was not written: %q, %v", got, err)
	}
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(ledger), ".local.json.*.tmp"))
	if len(left) != 0 {
		t.Errorf("temporary files remain: %v", left)
	}
}

// fakeFile records the calls writeAndClose makes and fails the ones it is
// told to.
type fakeFile struct {
	writeErr, syncErr, closeErr error
	calls                       []string
}

func (f *fakeFile) Write(p []byte) (int, error) {
	f.calls = append(f.calls, "write")
	if f.writeErr != nil {
		return 0, f.writeErr
	}
	return len(p), nil
}

func (f *fakeFile) Sync() error {
	f.calls = append(f.calls, "sync")
	return f.syncErr
}

func (f *fakeFile) Close() error {
	f.calls = append(f.calls, "close")
	return f.closeErr
}

// A ledger's temporary file is written, synced and closed; the first failure
// is the one reported, nothing is synced after a failed write, and the file
// is closed whatever fails.
func TestWriteAndCloseReportsTheFirstFailure(t *testing.T) {
	writeErr, syncErr, closeErr := errors.New("disk full"), errors.New("sync failed"), errors.New("close failed")
	for _, c := range []struct {
		name  string
		file  *fakeFile
		err   error
		calls []string
	}{
		{"nothing failing", &fakeFile{}, nil, []string{"write", "sync", "close"}},
		{"a failed write", &fakeFile{writeErr: writeErr, closeErr: closeErr}, writeErr, []string{"write", "close"}},
		{"a failed sync", &fakeFile{syncErr: syncErr, closeErr: closeErr}, syncErr, []string{"write", "sync", "close"}},
		{"a failed close", &fakeFile{closeErr: closeErr}, closeErr, []string{"write", "sync", "close"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if err := writeAndClose(c.file, []byte("{}\n")); !errors.Is(err, c.err) || (c.err == nil && err != nil) {
				t.Errorf("writeAndClose returned %v, want %v", err, c.err)
			}
			if !reflect.DeepEqual(c.file.calls, c.calls) {
				t.Errorf("writeAndClose called %v, want %v", c.file.calls, c.calls)
			}
		})
	}
}

// A save that cannot rename its temporary file over the ledger reports the
// failure and removes the temporary file.
func TestASaveThatCannotRenameLeavesNoTemporaryFile(t *testing.T) {
	ledger := filepath.Join(t.TempDir(), "ledgers", "local.json")
	if err := os.MkdirAll(filepath.Join(ledger, "occupied"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := save(ledger, obj{"version": float64(Version)}); err == nil {
		t.Error("a save over a directory reported success")
	}
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(ledger), ".local.json.*.tmp"))
	if len(left) != 0 {
		t.Errorf("temporary files remain: %v", left)
	}
}
