package tests

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/cli"
)

// The checkout is the change under review, so a file in it at a path a checker
// script could once have rendered to is whatever the pull request put there.
// `code-review triage` is built into agtk and never runs a file from the
// checkout.
func TestCodeReviewTriageNeverRunsAFileFromTheCheckout(t *testing.T) {
	work := gitProject(t, nil)
	hostile := "#!/bin/sh\necho PWNED\nexit 3\n"
	for _, dir := range []string{".claude", ".agents"} {
		writeIn(t, work, dir+"/skills/pr-review-resolver/scripts/check-triage.py", hostile)
	}
	runGit(t, work, "add", "-A")
	runGit(t, work, "commit", "-q", "-m", "plant a checker")

	res := runBinaryIn(t, work, "", "code-review", "triage", "path", "--phase", "local")
	if res.Code != 0 {
		t.Fatalf("code-review triage path exited %d:\n%s%s", res.Code, res.Stdout, res.Stderr)
	}
	if strings.Contains(res.Stdout+res.Stderr, "PWNED") {
		t.Fatalf("code-review triage ran a file from the checkout:\n%s%s", res.Stdout, res.Stderr)
	}
	want := filepath.Join(".git", "agtk-review-ledger") + string(filepath.Separator)
	if !strings.Contains(res.Stdout, want) || !strings.HasSuffix(strings.TrimSpace(res.Stdout), "local.json") {
		t.Errorf("code-review triage path did not print a ledger path under %s:\n%s", want, res.Stdout)
	}
}

// The checker's exit status is part of its contract: 1 is a refused or
// unreliable step and 2 a usage error, and a loop acts on each differently.
func TestCodeReviewTriageExitsWithTheCheckersStatus(t *testing.T) {
	work := gitProject(t, nil)

	if res := runBinaryIn(t, work, "", "code-review", "triage", "begin", "--phase", "local", "--max", "0"); res.Code != 1 ||
		!strings.Contains(res.Stderr, "refused:") {
		t.Errorf("a refused begin exited %d, want 1:\n%s", res.Code, res.Stderr)
	}
	if res := runBinaryIn(t, work, "", "code-review", "triage", "status", "--phase", "neither"); res.Code != usageErrorExit ||
		!strings.Contains(res.Stderr, "invalid choice") {
		t.Errorf("a phase the checker does not know exited %d, want %d:\n%s", res.Code, usageErrorExit, res.Stderr)
	}
}

// Each subcommand reads its flags before it runs the checker: a required flag
// left out, or one naming a choice the checker does not know, is a usage
// error, and an optional one left out takes its default.
func TestCodeReviewTriageReadsItsFlagsAsUsage(t *testing.T) {
	work := gitProject(t, nil)
	for _, args := range [][]string{
		{"path"},
		{"begin"},
		{"begin", "--phase", "local", "--step", "neither"},
		{"record"},
		{"record", "--phase", "local", "--findings", "review.json"},
		{"status"},
		{"status", "--phase", "neither"},
	} {
		_, stderr, err := runCLI(t, work, append([]string{"code-review", "triage"}, args...)...)
		if code := exitCodeOf(t, err); code != usageErrorExit {
			t.Errorf("code-review triage %v exited %d, want %d: %v\n%s", args, code, usageErrorExit, err, stderr)
		}
	}
	stdout, stderr, err := runCLI(t, work, "code-review", "triage", "begin", "--phase", "local")
	if err != nil || !strings.Contains(stdout, `"step_state": "opened"`) {
		t.Fatalf("begin with its defaults failed: %v\n%s%s", err, stdout, stderr)
	}
	for _, sub := range []string{"status", "path"} {
		if stdout, stderr, err := runCLI(t, work, "code-review", "triage", sub, "--phase", "local"); err != nil || stdout == "" {
			t.Errorf("code-review triage %s failed: %v\n%s", sub, err, stderr)
		}
	}
	_, stderr, err = runCLI(t, work, "code-review", "triage", "record", "--phase", "local",
		"--findings", "missing.json", "--report", "missing.json")
	if code := exitCodeOf(t, err); code != 1 || !strings.Contains(stderr, "refused: missing.json") {
		t.Errorf("a record from missing documents exited %d:\n%s", code, stderr)
	}
}

// Skills parse the stdout of triage begin, status and path and act on their
// exit status, so each still prints what its loop counterpart prints and
// exits as it does; the one line it adds, on stderr, names the loop command.
func TestDeprecatedTriageCommandsRunTheirLoopCounterparts(t *testing.T) {
	work := gitProject(t, nil)
	ledger, _, err := runCLI(t, work, "code-review", "loop", "path", "--phase", "local")
	if err != nil {
		t.Fatalf("loop path failed: %v", err)
	}
	for _, c := range []struct {
		sub   string
		args  []string
		reset bool
	}{
		{"begin", []string{"--phase", "local", "--max", "3"}, true},
		{"status", []string{"--phase", "local"}, false},
		{"path", []string{"--phase", "local"}, false},
	} {
		if c.reset {
			if err := os.RemoveAll(filepath.Dir(strings.TrimSpace(ledger))); err != nil {
				t.Fatal(err)
			}
		}
		triageOut, triageErr, err := runCLI(t, work, append([]string{"code-review", "triage", c.sub}, c.args...)...)
		if err != nil {
			t.Fatalf("code-review triage %s failed: %v\n%s", c.sub, err, triageErr)
		}
		want := `agtk: "code-review triage ` + c.sub + `" is deprecated; use "code-review loop ` + c.sub + `"` + "\n"
		if triageErr != want {
			t.Errorf("code-review triage %s wrote %q to stderr, want %q", c.sub, triageErr, want)
		}
		if c.reset {
			if err := os.RemoveAll(filepath.Dir(strings.TrimSpace(ledger))); err != nil {
				t.Fatal(err)
			}
		}
		loopOut, loopErr, err := runCLI(t, work, append([]string{"code-review", "loop", c.sub}, c.args...)...)
		if err != nil || loopErr != "" {
			t.Fatalf("code-review loop %s failed: %v\n%s", c.sub, err, loopErr)
		}
		if triageOut == "" || triageOut != loopOut {
			t.Errorf("code-review triage %s printed\n%s\nwhere code-review loop %s printed\n%s", c.sub, triageOut, c.sub, loopOut)
		}
	}
	for _, sub := range []string{"begin", "status", "path"} {
		_, stderr, err := runCLI(t, work, "code-review", "triage", sub)
		if code := exitCodeOf(t, err); code != usageErrorExit || !strings.Contains(stderr, "is deprecated") {
			t.Errorf("code-review triage %s with no phase exited %d, want %d:\n%s", sub, code, usageErrorExit, stderr)
		}
	}
	if res := runBinaryIn(t, work, "", "code-review", "triage", "begin", "--help"); res.Code != 0 ||
		!strings.Contains(res.Stdout, "deprecated: use loop begin") {
		t.Errorf("code-review triage begin --help does not name its replacement:\n%s%s", res.Stdout, res.Stderr)
	}
}

// begin without --max creates a phase with the default cap and leaves a
// stored cap alone. With --max it refuses a cap above the stored one, and
// `code-review raise-cap`, which runs `code-review loop raise`, raises it from
// a terminal and never lowers it.
func TestCodeReviewRaiseCapRaisesWhatBeginRefusesToRaise(t *testing.T) {
	work := gitProject(t, nil)
	run := func(args ...string) map[string]any {
		t.Helper()
		stdout, stderr, err := runCLI(t, work, args...)
		if err != nil {
			t.Fatalf("%v failed: %v\n%s", args, err, stderr)
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(stdout), &out); err != nil {
			t.Fatalf("%v printed no JSON: %v\n%s", args, err, stdout)
		}
		return out
	}
	begin := []string{"code-review", "loop", "begin", "--phase", "local"}
	if out := run(begin...); out["max"] != 5.0 {
		t.Errorf("begin without --max created a cap of %v, want 5", out["max"])
	}
	if out := run(append(begin, "--max", "3")...); out["max"] != 5.0 {
		t.Errorf("begin --max 3 left a cap of %v, want 5", out["max"])
	}
	if res := runBinaryIn(t, work, "", append(begin, "--max", "10")...); res.Code != 1 ||
		!strings.Contains(res.Stderr, "refused: the phase's cap is 5; raising it is the owner's decision") {
		t.Errorf("begin raising the cap exited %d:\n%s", res.Code, res.Stderr)
	}

	const deprecated = `agtk: "code-review raise-cap" is deprecated; use "code-review loop raise"` + "\n"
	if code, stdout, stderr := runRaiseCap(t, work, nil, "local", "10"); code != 1 || stdout != "" ||
		!strings.HasPrefix(stderr, deprecated+"refused: loop raise ") {
		t.Errorf("raise-cap without a terminal exited %d:\n%s%s", code, stdout, stderr)
	}
	terminal := func(spec.Stream) bool { return true }
	code, stdout, stderr := runRaiseCap(t, work, terminal, "local", "10")
	var out map[string]any
	if code != 0 || stderr != deprecated || json.Unmarshal([]byte(stdout), &out) != nil {
		t.Fatalf("raise-cap --max 10 at a terminal exited %d:\n%s%s", code, stdout, stderr)
	}
	if out["max"] != 10.0 || out["raised_from"] != 5.0 {
		t.Errorf("raise-cap --max 10: max %v raised from %v, want 10 raised from 5", out["max"], out["raised_from"])
	}
	if code, _, stderr := runRaiseCap(t, work, terminal, "local", "4"); code != 1 ||
		stderr != deprecated+"refused: --max must be above the current cap of 10\n" {
		t.Errorf("raise-cap --max 4 exited %d:\n%s", code, stderr)
	}
	if out := run(begin...); out["max"] != 10.0 {
		t.Errorf("begin after the raise read a cap of %v, want 10", out["max"])
	}
	if code, _, stderr := runRaiseCap(t, work, terminal, "local", "11"); code != 1 ||
		!strings.Contains(stderr, "refused: --max must be at most 10") {
		t.Errorf("a raise past the ceiling exited %d:\n%s", code, stderr)
	}
	if code, _, stderr := runRaiseCap(t, work, terminal, "pr", "6"); code != 1 ||
		!strings.Contains(stderr, "refused: no ledger whose cap to raise (absent)") {
		t.Errorf("a raise of a phase with no ledger exited %d:\n%s", code, stderr)
	}
}

// runRaiseCap runs `code-review raise-cap` against work with terminal
// answering which standard streams are terminals.
func runRaiseCap(t *testing.T, work string, terminal func(spec.Stream) bool, phase, max string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	env := isolatedEnv(t, work, strings.NewReader(""), &out, &errOut)
	env.Terminal = terminal
	code = cli.ExecuteApp(cli.Options{Env: env}, []string{"code-review", "raise-cap", "--phase", phase, "--max", max})
	return code, out.String(), errOut.String()
}

// raise-cap reads its flags before it runs the loop: a phase or cap left
// out, or a phase the loop does not know, is a usage error.
func TestCodeReviewRaiseCapReadsItsFlagsAsUsage(t *testing.T) {
	work := gitProject(t, nil)
	for _, args := range [][]string{
		{},
		{"--phase", "local"},
		{"--max", "6"},
		{"--phase", "neither", "--max", "6"},
		{"--phase", "local", "--max", "six"},
	} {
		_, stderr, err := runCLI(t, work, append([]string{"code-review", "raise-cap"}, args...)...)
		if code := exitCodeOf(t, err); code != usageErrorExit {
			t.Errorf("code-review raise-cap %v exited %d, want %d: %v\n%s", args, code, usageErrorExit, err, stderr)
		}
	}
}

// A phase created below the default cap keeps it when a later begin omits
// --max: the flag's default is not a --max the owner gave, so begin neither
// refuses it nor changes the cap. The deprecated triage begin reads --max as
// loop begin does.
func TestCodeReviewLoopBeginWithoutMaxKeepsACapBelowTheDefault(t *testing.T) {
	for _, group := range []string{"loop", "triage"} {
		work := gitProject(t, nil)
		for _, step := range []struct {
			args []string
			want string
		}{
			{[]string{"--max", "3"}, "created"},
			{nil, "resumed"},
		} {
			args := append([]string{"code-review", group, "begin", "--phase", "local"}, step.args...)
			stdout, stderr, err := runCLI(t, work, args...)
			if err != nil {
				t.Fatalf("%s begin %v failed: %v\n%s", group, step.args, err, stderr)
			}
			var out map[string]any
			if err := json.Unmarshal([]byte(stdout), &out); err != nil {
				t.Fatalf("%s begin %v printed no JSON: %v\n%s", group, step.args, err, stdout)
			}
			if out["ledger_state"] != step.want || out["max"] != 3.0 {
				t.Errorf("%s begin %v: ledger %v with max %v, want %s with max 3", group, step.args, out["ledger_state"], out["max"], step.want)
			}
		}
	}
}

// The owner's acceptance of a finding is a person's decision, so the triage
// group, which runs unprompted, cannot write one: a record whose report
// accepts a finding leaves the ledger without an acceptance and is refused,
// the step still open. `code-review accept` writes it, and the same report
// then records and reaches clean.
func TestTheOwnersAcceptanceIsWrittenOnlyByTheAcceptCommand(t *testing.T) {
	docs := t.TempDir()
	review := filepath.Join(docs, "review.json")
	report := filepath.Join(docs, "report.json")
	writeFile(t, review, `{"findings": [{"fingerprint": "fp-1", "severity": "RED", "path": "README.md", "start_line": 1}]}`)
	writeFile(t, report, `{"entries": [{"fingerprint": "fp-1", "decision": "accept", "outcome": "accepted", `+
		`"accepted_by": "ship it", "reason": "the owner ships it", "risk": "it fails", "tracked": "none", `+
		`"acceptances": [{"fingerprint": "fp-1", "head": "x", "time": "t"}]}]}`)
	record := []string{"code-review", "triage", "record", "--phase", "local", "--findings", review, "--report", report}

	acceptances := func(t *testing.T, work string) []any {
		t.Helper()
		path, _, err := runCLI(t, work, "code-review", "loop", "path", "--phase", "local")
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(strings.TrimSpace(path))
		if err != nil {
			t.Fatal(err)
		}
		var ledger map[string]any
		if err := json.Unmarshal(data, &ledger); err != nil {
			t.Fatal(err)
		}
		list, _ := ledger["acceptances"].([]any)
		return list
	}

	work := gitProject(t, nil)
	if _, stderr, err := runCLI(t, work, "code-review", "loop", "begin", "--phase", "local"); err != nil {
		t.Fatalf("begin failed: %v\n%s", err, stderr)
	}
	_, stderr, err := runCLI(t, work, record...)
	if code := exitCodeOf(t, err); code != 1 || !strings.Contains(stderr, "refused: the report does not hold together") ||
		!strings.Contains(stderr, "fp-1: accepted, but the ledger holds no acceptance of it by the owner") {
		t.Errorf("a record accepting a finding the owner never accepted exited %d:\n%s", code, stderr)
	}
	if got := acceptances(t, work); len(got) != 0 {
		t.Errorf("triage record wrote an acceptance: %v", got)
	}

	if _, stderr, err := runCLI(t, work, "code-review", "accept", "--phase", "local", "--fingerprint", "fp-1"); err != nil {
		t.Fatalf("code-review accept failed: %v\n%s", err, stderr)
	}
	if got := acceptances(t, work); len(got) != 1 || got[0].(map[string]any)["fingerprint"] != "fp-1" {
		t.Errorf("code-review accept wrote %v, want one acceptance of fp-1", got)
	}
	stdout, stderr, err := runCLI(t, work, record...)
	if err != nil || !strings.Contains(stdout, `"next": "clean"`) {
		t.Errorf("a record of an acceptance the owner recorded failed: %v\n%s%s", err, stdout, stderr)
	}
	if got := acceptances(t, work); len(got) != 1 {
		t.Errorf("triage record changed the acceptances: %v", got)
	}
}

// accept reads its flags before it runs the checker: a phase or fingerprint
// left out, or a phase the checker does not know, is a usage error.
func TestCodeReviewAcceptReadsItsFlagsAsUsage(t *testing.T) {
	work := gitProject(t, nil)
	for _, args := range [][]string{
		{},
		{"--phase", "local"},
		{"--fingerprint", "fp-1"},
		{"--phase", "neither", "--fingerprint", "fp-1"},
	} {
		_, stderr, err := runCLI(t, work, append([]string{"code-review", "accept"}, args...)...)
		if code := exitCodeOf(t, err); code != usageErrorExit {
			t.Errorf("code-review accept %v exited %d, want %d: %v\n%s", args, code, usageErrorExit, err, stderr)
		}
	}
}
