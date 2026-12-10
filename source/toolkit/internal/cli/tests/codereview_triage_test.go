package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
