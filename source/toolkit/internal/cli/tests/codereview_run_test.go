package tests

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// reviewRepo is a repository with a change to review and a rules document.
func reviewRepo(t *testing.T) (dir, base string) {
	t.Helper()
	dir = t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return string(out)
	}
	write := func(path, body string) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	run("init", "-b", "main")
	run("config", "user.email", "test@example.invalid")
	run("config", "user.name", "Test")
	// A contributor whose global config signs commits would otherwise need a
	// signing key present for this fixture to commit at all.
	run("config", "commit.gpgsign", "false")
	write("CLAUDE.md", "# House rules\n\nNever narrate the change.\n")
	write(".agentic-toolkit/code-review/notes/house-rules.md",
		"---\ninclude: [CLAUDE.md]\n---\nThe rules every change here is held to.\n")
	write("a.go", "package main\n\nfunc main() {}\n")
	run("add", "-A")
	run("commit", "-m", "base")
	base = strings.TrimSpace(run("rev-parse", "HEAD"))

	write("a.go", "package main\n\nfunc main() { panic(\"boom\") }\n")
	run("add", "-A")
	run("commit", "-m", "the change")
	return dir, base
}

// --dry-run assembles everything a review would send and starts no process, so
// it works on a machine with no agent CLI installed at all.
func TestCodeReviewRunDryRunSpendsNothingAndNeedsNoCLI(t *testing.T) {
	dir, base := reviewRepo(t)
	t.Setenv("PATH", gitOnlyPath(t))

	stdout, stderr, err := runCLI(t, dir, "code-review", "run", "--dry-run", "--base", base)
	if err != nil {
		t.Fatalf("--dry-run needs something it should not: %v\n%s", err, stderr)
	}
	for _, want := range []string{
		"panel:", "run(s) would be made", "nothing was spent",
		"=== prompt for", "Never narrate the change", "panic(",
		"security:prompt-injection",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("--dry-run omits %q from its output", want)
		}
	}
}

// A panel that validates names, in the preview, the validator each distinct
// candidate finding would be put to.
func TestCodeReviewRunDryRunBindsTheValidatorOnAPanelThatValidates(t *testing.T) {
	dir, base := reviewRepo(t)
	writeIn(t, dir, ".agentic-toolkit/code-review/manifest.yaml", `version: 1
reviewers:
  correctness: {provider: claudecode, model: sonnet, prompt: builtin:correctness}
judge:     {provider: claudecode, model: opus,   prompt: builtin:judge}
validator: {provider: claudecode, model: sonnet, prompt: builtin:validator}
panels:
  only: {reviewers: [correctness], validate: true}
defaults: {worktree: only, pr: only}
`)
	t.Setenv("PATH", gitOnlyPath(t))

	stdout, stderr, err := runCLI(t, dir, "code-review", "run", "--dry-run", "--base", base)
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if !strings.Contains(stdout, "validator run (claudecode, sonnet) is added per distinct candidate finding") {
		t.Errorf("the preview does not bind the validator:\n%s", stdout)
	}
	if strings.Contains(stdout, "does not validate") {
		t.Errorf("a panel that validates is reported as not validating:\n%s", stdout)
	}
}

// The built-in default's local review is one reviewer and nothing after it:
// the preview plans that one run, binds no validator and says no judge runs.
func TestCodeReviewRunDryRunOfTheBuiltInDefaultPlansOneReviewer(t *testing.T) {
	dir, base := reviewRepo(t)
	t.Setenv("PATH", gitOnlyPath(t))

	stdout, stderr, err := runCLI(t, dir, "code-review", "run", "--dry-run", "--base", base)
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	for _, want := range []string{"1 run(s) would be made", "does not validate", "runs no judge"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("the preview omits %q:\n%s", want, stdout)
		}
	}
	if strings.Contains(stdout, "validator run (") {
		t.Errorf("the preview binds a validator the built-in default does not declare:\n%s", stdout)
	}
}

// A panel that does not ask for validation says its findings are not checked,
// in the preview and in explain, rather than leaving a reader to assume a
// validator stands behind them.
func TestCodeReviewPanelWithoutValidateSaysItsFindingsAreNotChecked(t *testing.T) {
	dir, base := reviewRepo(t)
	writeIn(t, dir, ".agentic-toolkit/code-review/manifest.yaml", `version: 1
reviewers:
  correctness: {provider: claudecode, prompt: builtin:correctness}
judge:     {provider: claudecode, prompt: builtin:judge}
validator: {provider: claudecode, prompt: builtin:validator}
panels:
  only: {reviewers: [correctness]}
defaults: {worktree: only, pr: only}
`)
	t.Setenv("PATH", gitOnlyPath(t))

	run, stderr, err := runCLI(t, dir, "code-review", "run", "--dry-run", "--base", base)
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if !strings.Contains(run, "does not validate, so its findings are not checked") {
		t.Errorf("the preview does not say the findings are unchecked:\n%s", run)
	}
	explain, stderr, err := runCLI(t, dir, "code-review", "explain", "--base", base)
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if !strings.Contains(explain, "validate: no — this panel's findings are not checked") {
		t.Errorf("explain does not say the findings are unchecked:\n%s", explain)
	}
}

// The review root is a temporary directory, and a preview that left one behind
// would litter the machine on every invocation.
func TestCodeReviewRunDryRunLeavesNoReviewRootBehind(t *testing.T) {
	dir, base := reviewRepo(t)
	t.Setenv("PATH", gitOnlyPath(t))

	stdout, _, err := runCLI(t, dir, "code-review", "run", "--dry-run", "--base", base)
	if err != nil {
		t.Fatal(err)
	}
	var rootPath string
	for _, line := range strings.Split(stdout, "\n") {
		if strings.HasPrefix(line, "root:") {
			rootPath = strings.TrimSpace(strings.TrimPrefix(line, "root:"))
		}
	}
	if rootPath == "" {
		t.Fatalf("--dry-run did not name its review root:\n%s", stdout)
	}
	if _, err := os.Stat(rootPath); !os.IsNotExist(err) {
		t.Errorf("the review root survives the preview at %s", rootPath)
	}
}

func TestCodeReviewRunDryRunJSONCarriesThePlannedRuns(t *testing.T) {
	dir, base := reviewRepo(t)
	t.Setenv("PATH", gitOnlyPath(t))

	stdout, stderr, err := runCLI(t, dir, "code-review", "run", "--dry-run", "--json", "--base", base)
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	var got struct {
		Version int    `json:"version"`
		Panel   string `json:"panel"`
		Root    string `json:"review_root"`
		WorkDir string `json:"review_workdir"`
		Runs    []struct {
			Label  string `json:"label"`
			Role   string `json:"role"`
			Prompt string `json:"prompt"`
		} `json:"runs"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("--json is not valid JSON: %v\n%s", err, stdout)
	}
	if got.Version != 1 {
		t.Errorf("version is %d", got.Version)
	}
	if got.Panel == "" || len(got.Runs) == 0 {
		t.Fatalf("the plan is empty: %+v", got)
	}
	if got.Root == got.WorkDir {
		t.Error("the review root and the workdir are the same directory")
	}
	if !strings.Contains(got.Runs[0].Prompt, "Never narrate the change") {
		t.Error("the JSON plan's prompt does not carry the repo's rules")
	}
}

// A review needs an agent CLI, so on a machine with none it must refuse by
// saying so rather than reporting a clean review.
func TestCodeReviewRunWithNoCLIInstalledRefusesRatherThanReportingClean(t *testing.T) {
	dir, base := reviewRepo(t)
	t.Setenv("PATH", gitOnlyPath(t))

	stdout, _, err := runCLI(t, dir, "code-review", "run", "--base", base)
	if err == nil {
		t.Fatalf("a review ran with no CLI installed:\n%s", stdout)
	}
	if strings.Contains(stdout, "No findings survived") {
		t.Errorf("a review that could not run reported itself as clean:\n%s", stdout)
	}
}

func TestCodeReviewRunRefusesAnUnknownContext(t *testing.T) {
	dir, base := reviewRepo(t)
	t.Setenv("PATH", gitOnlyPath(t))

	_, _, err := runCLI(t, dir, "code-review", "run", "--dry-run", "--base", base, "--context", "nope")
	if err == nil {
		t.Fatal("an unknown context was accepted")
	}
	if !strings.Contains(err.Error(), "worktree") {
		t.Errorf("the refusal does not list the contexts: %v", err)
	}
}

func TestCodeReviewRunRefusesAnUnknownPanel(t *testing.T) {
	dir, base := reviewRepo(t)
	t.Setenv("PATH", gitOnlyPath(t))

	if _, _, err := runCLI(t, dir, "code-review", "run", "--dry-run", "--base", base, "--panel", "nope"); err == nil {
		t.Fatal("an unknown panel was accepted")
	}
}

// The bare group prints help rather than taking a subcommand name as an
// argument and exiting 0.
func TestCodeReviewRunIsListedOnTheCommandGroup(t *testing.T) {
	stdout, _, err := runCLI(t, t.TempDir(), "code-review", "--help")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"run", "explain", "panels", "signals"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("the command group does not list %q:\n%s", want, stdout)
		}
	}
}

// A panel may run without a judge or a validator, so `run`'s help says each
// step happens where the panel has it rather than describing every review as
// judged and validated.
func TestCodeReviewRunHelpHoldsForAPanelWithOrWithoutAJudge(t *testing.T) {
	stdout, _, err := runCLI(t, t.TempDir(), "code-review", "run", "--help")
	if err != nil {
		t.Fatal(err)
	}
	help := strings.Join(strings.Fields(stdout), " ")
	for _, stale := range []string{"to a validator and then to the judge", "The judge decides what the review says"} {
		if strings.Contains(help, stale) {
			t.Errorf("run's help says %q, which a panel with no judge or validator contradicts:\n%s", stale, stdout)
		}
	}
	for _, want := range []string{"where the panel validates", "where the panel has a judge"} {
		if !strings.Contains(help, want) {
			t.Errorf("run's help does not say %q:\n%s", want, stdout)
		}
	}
}

// `run` and `explain` describe the same change the same way. A run that
// rendered the merge-base commit id would hand back a bare hash where the
// caller wrote a branch name.
func TestCodeReviewRunAndExplainNameTheRangeIdentically(t *testing.T) {
	dir, _ := reviewRepo(t)
	t.Setenv("PATH", gitOnlyPath(t))

	rangeOf := func(out string) string {
		t.Helper()
		for _, line := range strings.Split(out, "\n") {
			if strings.HasPrefix(line, "range:") {
				return strings.TrimSpace(strings.TrimPrefix(line, "range:"))
			}
		}
		t.Fatalf("no range line in:\n%s", out)
		return ""
	}

	explainOut, _, err := runCLI(t, dir, "code-review", "explain", "--base", "main")
	if err != nil {
		t.Fatal(err)
	}
	runOut, _, err := runCLI(t, dir, "code-review", "run", "--dry-run", "--base", "main")
	if err != nil {
		t.Fatal(err)
	}

	want, got := rangeOf(explainOut), rangeOf(runOut)
	if got != want {
		t.Errorf("run reports the range as %q and explain as %q", got, want)
	}
	if !strings.Contains(got, "main") {
		t.Errorf("the range does not name the ref the caller gave: %q", got)
	}
}

// A panel with no judge previews exactly the runs it makes: its reviewer and
// nothing after it, in text and in JSON, and explain reports that a panel
// opting out of validation is not validated.
func TestCodeReviewJudgeLessPanelPreviewsNoJudgeRun(t *testing.T) {
	dir, base := reviewRepo(t)
	writeIn(t, dir, ".agentic-toolkit/code-review/manifest.yaml", `version: 1
reviewers:
  unified: {provider: claudecode, model: opus, prompt: builtin:unified}
panels:
  solo: {reviewers: [unified], validate: false}
defaults: {worktree: solo, pr: solo}
`)
	t.Setenv("PATH", gitOnlyPath(t))

	text, stderr, err := runCLI(t, dir, "code-review", "run", "--dry-run", "--base", base)
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if !strings.Contains(text, "1 run(s) would be made") || !strings.Contains(text, "runs no judge") {
		t.Errorf("the preview does not describe a judge-less panel:\n%s", text)
	}
	if strings.Contains(text, "(judge)") {
		t.Errorf("the preview lists a judge run:\n%s", text)
	}

	stdout, stderr, err := runCLI(t, dir, "code-review", "run", "--dry-run", "--json", "--base", base)
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	var got struct {
		Runs []struct {
			Role string `json:"role"`
		} `json:"runs"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("--json is not valid JSON: %v\n%s", err, stdout)
	}
	if len(got.Runs) != 1 || got.Runs[0].Role != "reviewer" {
		t.Errorf("the JSON plan's runs are %+v, want the one reviewer", got.Runs)
	}

	explain, stderr, err := runCLI(t, dir, "code-review", "explain", "--base", base)
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if !strings.Contains(explain, "validate: no") {
		t.Errorf("explain does not say a panel that opted out is not validated:\n%s", explain)
	}
}
