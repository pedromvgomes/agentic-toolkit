package tests

import (
	"encoding/json"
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

// begin without --max creates a phase with the default cap and leaves a
// stored cap alone; with --max it raises the stored cap, never lowering it.
func TestCodeReviewTriageBeginRaisesTheCapOnlyWhenMaxIsGiven(t *testing.T) {
	work := gitProject(t, nil)
	begin := func(args ...string) map[string]any {
		t.Helper()
		stdout, stderr, err := runCLI(t, work, append([]string{"code-review", "triage", "begin", "--phase", "local"}, args...)...)
		if err != nil {
			t.Fatalf("begin %v failed: %v\n%s", args, err, stderr)
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(stdout), &out); err != nil {
			t.Fatalf("begin %v printed no JSON: %v\n%s", args, err, stdout)
		}
		return out
	}
	for _, step := range []struct {
		args       []string
		max        float64
		raisedFrom any
	}{
		{nil, 5, nil},
		{[]string{"--max", "3"}, 5, nil},
		{[]string{"--max", "10"}, 10, 5.0},
		{nil, 10, nil},
	} {
		out := begin(step.args...)
		if out["max"] != step.max || out["max_raised_from"] != step.raisedFrom {
			t.Errorf("begin %v: max %v raised from %v, want %v raised from %v",
				step.args, out["max"], out["max_raised_from"], step.max, step.raisedFrom)
		}
	}
	if res := runBinaryIn(t, work, "", "code-review", "triage", "begin", "--phase", "local", "--max", "11"); res.Code != 1 ||
		!strings.Contains(res.Stderr, "refused: --max must be between 1 and 10") {
		t.Errorf("a --max past the ceiling exited %d:\n%s", res.Code, res.Stderr)
	}
}

// A phase created below the default cap keeps it when a later begin omits
// --max: the flag's default is not a --max the owner gave, so it raises nothing.
func TestCodeReviewTriageBeginWithoutMaxKeepsACapBelowTheDefault(t *testing.T) {
	work := gitProject(t, nil)
	for _, step := range []struct {
		args []string
		want string
	}{
		{[]string{"--max", "3"}, "created"},
		{nil, "resumed"},
	} {
		args := append([]string{"code-review", "triage", "begin", "--phase", "local"}, step.args...)
		stdout, stderr, err := runCLI(t, work, args...)
		if err != nil {
			t.Fatalf("begin %v failed: %v\n%s", step.args, err, stderr)
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(stdout), &out); err != nil {
			t.Fatalf("begin %v printed no JSON: %v\n%s", step.args, err, stdout)
		}
		if out["ledger_state"] != step.want || out["max"] != 3.0 {
			t.Errorf("begin %v: ledger %v with max %v, want %s with max 3", step.args, out["ledger_state"], out["max"], step.want)
		}
		if raised, ok := out["max_raised_from"]; ok {
			t.Errorf("begin %v raised the cap from %v", step.args, raised)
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
		path, _, err := runCLI(t, work, "code-review", "triage", "path", "--phase", "local")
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
	if _, stderr, err := runCLI(t, work, "code-review", "triage", "begin", "--phase", "local"); err != nil {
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
