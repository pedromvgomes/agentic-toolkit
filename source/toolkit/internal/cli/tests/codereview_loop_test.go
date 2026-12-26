package tests

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/cli"
)

// Each loop subcommand reads its flags before it touches the ledger: a
// required flag left out, or one naming a choice the loop does not know, is a
// usage error.
func TestCodeReviewLoopReadsItsFlagsAsUsage(t *testing.T) {
	work := gitProject(t, nil)
	for _, args := range [][]string{
		{"path"},
		{"begin"},
		{"begin", "--phase", "local", "--step", "neither"},
		{"status"},
		{"status", "--phase", "neither"},
		{"report"},
		{"report", "--phase", "neither"},
		{"raise"},
		{"raise", "--phase", "local"},
		{"raise", "--phase", "neither", "--max", "6"},
		{"run"},
		{"run", "--local", "--pr", "7"},
		{"run", "--pr", "0"},
		{"run", "--pr", "7", "--base", "main"},
		{"run", "--pr", "7", "--rules-base", "main"},
	} {
		_, stderr, err := runCLI(t, work, append([]string{"code-review", "loop"}, args...)...)
		if code := exitCodeOf(t, err); code != usageErrorExit {
			t.Errorf("code-review loop %v exited %d, want %d: %v\n%s", args, code, usageErrorExit, err, stderr)
		}
	}
}

// loop run takes its range from the ledger and reviews each head once, so the
// flags that name a range, review a head again or do not review are usage
// errors, refused before any ledger is written.
func TestCodeReviewLoopRunRefusesTheFlagsThatBypassTheLoop(t *testing.T) {
	work := gitProject(t, nil)
	for _, flag := range [][]string{
		{"--force"}, {"--full"}, {"--dry-run"}, {"--no-post"},
		{"--head", "HEAD"}, {"--origin-base", "main"},
	} {
		args := append([]string{"code-review", "loop", "run", "--local"}, flag...)
		_, stderr, err := runCLI(t, work, args...)
		if code := exitCodeOf(t, err); code != usageErrorExit || !strings.Contains(fmt.Sprint(err)+stderr, "unknown flag: "+flag[0]) {
			t.Errorf("loop run %s exited %d, want %d naming the flag: %v\n%s", flag[0], code, usageErrorExit, err, stderr)
		}
	}
	path, stderr, err := runCLI(t, work, "code-review", "loop", "path", "--phase", "local")
	if err != nil {
		t.Fatalf("loop path: %v\n%s", err, stderr)
	}
	if _, err := os.Stat(strings.TrimSpace(path)); !os.IsNotExist(err) {
		t.Errorf("a refused loop run wrote a ledger: %v", err)
	}
	stdout, _, _ := runCLI(t, work, "code-review", "loop", "run", "--help")
	if !strings.Contains(stdout, "which is what the loop exists to stop") {
		t.Errorf("loop run's help does not say why those flags are refused:\n%s", stdout)
	}
}

// begin opens a pass in the ledger path names, status reports it, and a
// refused begin exits 1.
func TestCodeReviewLoopBeginsAPassAndReportsIt(t *testing.T) {
	work := gitProject(t, nil)
	if res := runBinaryIn(t, work, "", "code-review", "loop", "begin", "--phase", "local", "--max", "0"); res.Code != 1 ||
		!strings.Contains(res.Stderr, "refused:") {
		t.Errorf("a refused begin exited %d, want 1:\n%s", res.Code, res.Stderr)
	}
	path, stderr, err := runCLI(t, work, "code-review", "loop", "path", "--phase", "local")
	if err != nil || !strings.HasSuffix(strings.TrimSpace(path), "local.json") {
		t.Fatalf("loop path: %v\n%s%s", err, path, stderr)
	}
	stdout, stderr, err := runCLI(t, work, "code-review", "loop", "begin", "--phase", "local")
	if err != nil || !strings.Contains(stdout, `"step_state": "opened"`) || !strings.Contains(stdout, `"max": 5,`) {
		t.Fatalf("begin with its defaults failed: %v\n%s%s", err, stdout, stderr)
	}
	stdout, stderr, err = runCLI(t, work, "code-review", "loop", "status", "--phase", "local")
	if err != nil || !strings.Contains(stdout, `"next": "open"`) || !strings.Contains(stdout, strings.TrimSpace(path)) {
		t.Errorf("status after begin: %v\n%s%s", err, stdout, stderr)
	}
}

// report reads the ledger status reads and prints its markdown account,
// marked for the comment it is posted as, or its data with --json; a phase
// with no ledger is refused with 1.
func TestCodeReviewLoopReportPrintsTheLedgersAccount(t *testing.T) {
	work := gitProject(t, nil)
	if res := runBinaryIn(t, work, "", "code-review", "loop", "report", "--phase", "local"); res.Code != 1 ||
		res.Stderr != "refused: no ledger to report (absent)\n" {
		t.Errorf("a report with no ledger exited %d:\n%s", res.Code, res.Stderr)
	}
	if _, stderr, err := runCLI(t, work, "code-review", "loop", "begin", "--phase", "local"); err != nil {
		t.Fatalf("begin failed: %v\n%s", err, stderr)
	}
	stdout, stderr, err := runCLI(t, work, "code-review", "loop", "report", "--phase", "local")
	if err != nil || !strings.HasPrefix(stdout, "<!-- agtk:loop-report local -->\n## Review loop (local): open\n") {
		t.Errorf("report: %v\n%s%s", err, stdout, stderr)
	}
	stdout, stderr, err = runCLI(t, work, "code-review", "loop", "report", "--phase", "local", "--json")
	if err != nil || !strings.Contains(stdout, `"outcome": "open"`) || !strings.Contains(stdout, `"clean": false`) {
		t.Errorf("report --json: %v\n%s%s", err, stdout, stderr)
	}
}

// runLoopRaise runs `code-review loop raise` against work with terminal
// answering which standard streams are terminals.
func runLoopRaise(t *testing.T, work string, terminal func(spec.Stream) bool, max string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	env := isolatedEnv(t, work, strings.NewReader(""), &out, &errOut)
	env.Terminal = terminal
	code = cli.ExecuteApp(cli.Options{Env: env}, []string{"code-review", "loop", "raise", "--phase", "local", "--max", max})
	return code, out.String(), errOut.String()
}

// Raising a cap lets a review loop run past where it was told to stop, so
// only a person at a terminal raises one: without a terminal on both standard
// input and output, raise refuses with 1 and leaves the cap as it was.
func TestCodeReviewLoopRaiseRefusesWithoutATerminal(t *testing.T) {
	work := gitProject(t, nil)
	if stdout, stderr, err := runCLI(t, work, "code-review", "loop", "begin", "--phase", "local", "--max", "1"); err != nil {
		t.Fatalf("begin failed: %v\n%s%s", err, stdout, stderr)
	}
	for name, terminal := range map[string]func(spec.Stream) bool{
		"neither":     nil,
		"stdin only":  func(s spec.Stream) bool { return s == spec.Stdin },
		"stdout only": func(s spec.Stream) bool { return s == spec.Stdout },
	} {
		code, stdout, stderr := runLoopRaise(t, work, terminal, "3")
		if code != 1 || stdout != "" || !strings.HasPrefix(stderr, "refused: loop raise ") || !strings.Contains(stderr, "a person runs it in a terminal") {
			t.Errorf("raise with a terminal on %s exited %d:\n%s%s", name, code, stdout, stderr)
		}
	}
	stdout, stderr, err := runCLI(t, work, "code-review", "loop", "status", "--phase", "local")
	if err != nil || !strings.Contains(stdout, `"max": 1,`) || strings.Contains(stdout, `"raised"`) {
		t.Errorf("a refused raise changed the cap: %v\n%s%s", err, stdout, stderr)
	}
}

// At a terminal, raise lifts the phase's cap and records the raise.
func TestCodeReviewLoopRaiseLiftsTheCapAtATerminal(t *testing.T) {
	work := gitProject(t, nil)
	if stdout, stderr, err := runCLI(t, work, "code-review", "loop", "begin", "--phase", "local", "--max", "1"); err != nil {
		t.Fatalf("begin failed: %v\n%s%s", err, stdout, stderr)
	}
	terminal := func(spec.Stream) bool { return true }
	code, stdout, stderr := runLoopRaise(t, work, terminal, "8")
	if code != 0 || !strings.Contains(stdout, `"max": 8,`) || !strings.Contains(stdout, `"raised_from": 1,`) {
		t.Fatalf("raise at a terminal exited %d:\n%s%s", code, stdout, stderr)
	}
	stdout, stderr, err := runCLI(t, work, "code-review", "loop", "status", "--phase", "local")
	if err != nil || !strings.Contains(stdout, `"max": 8,`) || !strings.Contains(stdout, `"raised": [`) {
		t.Errorf("status after a raise: %v\n%s%s", err, stdout, stderr)
	}
	if code, _, stderr := runLoopRaise(t, work, terminal, "8"); code != 1 || stderr != "refused: --max must be above the current cap of 8\n" {
		t.Errorf("a raise to the current cap exited %d:\n%s", code, stderr)
	}
}

// A phase that has used every pass its cap allows is capped; raising the cap
// makes its next step a review again.
func TestCodeReviewLoopRaiseReopensACappedPhase(t *testing.T) {
	work := gitProject(t, nil)
	base := strings.TrimSpace(runGitOut(t, work, "rev-parse", "HEAD"))
	writeIn(t, work, "fix.txt", "fixed\n")
	runGit(t, work, "add", "-A")
	runGit(t, work, "commit", "-q", "-m", "fix a finding")
	head := strings.TrimSpace(runGitOut(t, work, "rev-parse", "HEAD"))
	path, stderr, err := runCLI(t, work, "code-review", "loop", "path", "--phase", "local")
	if err != nil {
		t.Fatalf("loop path: %v\n%s", err, stderr)
	}
	writeFile(t, strings.TrimSpace(path), fmt.Sprintf(`{"version": 1, "phase": "local", "branch": "main", "max": 1,
  "unreliable": null, "origin_base": %[1]q, "open": null, "entries": [],
  "steps": [{"step": "pass", "pass": 1, "head_before": %[1]q, "head_after": %[2]q, "commits": [%[2]q], "unfixed": []}]}
`, base, head))
	stdout, stderr, err := runCLI(t, work, "code-review", "loop", "status", "--phase", "local")
	if err != nil || !strings.Contains(stdout, `"next": "capped"`) {
		t.Fatalf("a phase at its cap is not capped: %v\n%s%s", err, stdout, stderr)
	}
	if code, stdout, stderr := runLoopRaise(t, work, func(spec.Stream) bool { return true }, "3"); code != 0 {
		t.Fatalf("raise at a terminal exited %d:\n%s%s", code, stdout, stderr)
	}
	stdout, stderr, err = runCLI(t, work, "code-review", "loop", "status", "--phase", "local")
	if err != nil || !strings.Contains(stdout, `"next": "review"`) || !strings.Contains(stdout, `"max": 3,`) {
		t.Errorf("a raised phase is not due a review: %v\n%s%s", err, stdout, stderr)
	}
}

// --pr 1 names the first pull request, so the flag check lets it through and
// the run goes on to read the branch's head on GitHub: the repository has no
// origin remote, and the run says so.
func TestCodeReviewLoopRunAcceptsPullRequestNumberOne(t *testing.T) {
	work := gitProject(t, nil)
	_, stderr, err := runCLI(t, work, "code-review", "loop", "run", "--pr", "1")
	if err == nil || !strings.Contains(stderr, "git ls-remote origin refs/heads/main") {
		t.Errorf("--pr 1 did not reach the branch on GitHub: %v\n%s", err, stderr)
	}
}

// A loop subcommand run outside a git repository fails with an error of its
// own, not a usage error and not a ledger status.
func TestCodeReviewLoopFailsOutsideAGitRepository(t *testing.T) {
	_, stderr, err := runCLI(t, t.TempDir(), "code-review", "loop", "status", "--phase", "local")
	if err == nil {
		t.Fatal("loop status outside a repository succeeded")
	}
	if code := exitCodeOf(t, err); code == usageErrorExit || code == 0 {
		t.Errorf("loop status outside a repository exited %d: %v\n%s", code, err, stderr)
	}
}

func TestTheOwnersQuestionsTakeAPullRequestNumber(t *testing.T) {
	for _, command := range []string{"ask", "answers"} {
		_, stderr, err := runCLI(t, t.TempDir(), "code-review", command, "--pr", "0")
		if err == nil || !strings.Contains(err.Error()+stderr, "0 is not a pull request number") {
			t.Errorf("code-review %s --pr 0 gave %v\n%s", command, err, stderr)
		}
	}
}

// A pass begin opened records its document's rules base, status and begin print
// it from then on, and loop run refuses the flags it settles.
func TestCodeReviewLoopKeepsTheRulesBaseOfAPassBeginOpened(t *testing.T) {
	r := newTriageRepo(t)
	landing := r.git("rev-parse", "HEAD")
	lower := r.commit("lower.go", 1)
	r.commit("upper.go", 1)
	if _, ok := r.begin("pass")["rules_base"]; ok {
		t.Error("begin prints a rules base before any pass recorded one")
	}
	fix := r.commit("a.go", 1)
	review := r.write("review.json", map[string]any{"origin_base": lower, "rules_base": landing,
		"findings": []any{redFinding("fp-1", "correctness")}})
	if _, stderr, code := r.run("record", "--phase", "local", "--findings", review,
		"--report", r.write("report.json", map[string]any{"entries": []any{fixedBy("fp-1", fix)}})); code != 0 {
		t.Fatalf("pass 1 did not record:\n%s", stderr)
	}
	for _, flag := range []string{"--base", "--rules-base"} {
		if _, stderr, code := r.run("run", "--local", flag, landing); code != usageErrorExit ||
			!strings.Contains(stderr, "the ledger holds what "+flag+" would name") {
			t.Errorf("loop run %s after pass 1 exited %d, want %d:\n%s", flag, code, usageErrorExit, stderr)
		}
	}
	for what, out := range map[string]map[string]any{"status": r.status(), "begin": r.begin("pass")} {
		if out["rules_base"] != landing || out["origin_base"] != lower {
			t.Errorf("%s prints rules_base %v and origin_base %v, want %s and %s", what, out["rules_base"], out["origin_base"], landing, lower)
		}
	}
}
