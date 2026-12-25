package tests

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

// originPlan is what --dry-run --json says about the two bases.
type originPlan struct {
	Base       string `json:"base"`
	OriginBase string `json:"origin_base"`
	Runs       []struct {
		Prompt string `json:"prompt"`
	} `json:"runs"`
}

func dryRunPlan(t *testing.T, dir string, args ...string) originPlan {
	t.Helper()
	argv := append([]string{"code-review", "run", "--dry-run", "--json"}, args...)
	stdout, stderr, err := runCLI(t, dir, argv...)
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	var plan originPlan
	if err := json.Unmarshal([]byte(stdout), &plan); err != nil {
		t.Fatalf("--json is not valid JSON: %v\n%s", err, stdout)
	}
	return plan
}

func revParse(t *testing.T, dir, ref string) string {
	t.Helper()
	cmd := exec.Command("git", "rev-parse", ref)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git rev-parse %s: %v", ref, err)
	}
	return strings.TrimSpace(string(out))
}

// With no --origin-base, origin is decided against the base itself.
func TestTheOriginBaseDefaultsToTheResolvedBase(t *testing.T) {
	dir, base := reviewRepo(t)
	t.Setenv("PATH", gitOnlyPath(t))

	plan := dryRunPlan(t, dir, "--base", base)
	if plan.Base != base || plan.OriginBase != base {
		t.Errorf("base %q and origin base %q, want both %q", plan.Base, plan.OriginBase, base)
	}
	if len(plan.Runs) == 0 || !strings.Contains(plan.Runs[0].Prompt, "the origin base, "+base) {
		t.Error("the reviewer's prompt does not name the origin base")
	}
}

// --origin-base is anchored to the head the way --base is: a branch that
// forked from the change's history names the commit it forked at.
func TestTheOriginBaseIsTheMergeBaseOfTheNamedRefAndTheHead(t *testing.T) {
	dir, first := reviewRepo(t)
	runGit(t, dir, "branch", "side", first)
	writeIn(t, dir, "b.go", "package main\n")
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-q", "-m", "a later commit")
	runGit(t, dir, "checkout", "-q", "side")
	writeIn(t, dir, "c.go", "package main\n")
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-q", "-m", "off to one side")
	runGit(t, dir, "checkout", "-q", "main")
	t.Setenv("PATH", gitOnlyPath(t))

	base := revParse(t, dir, "HEAD~1")
	plan := dryRunPlan(t, dir, "--base", "HEAD~1", "--origin-base", "side")
	if plan.Base != base {
		t.Errorf("base is %q, want %q", plan.Base, base)
	}
	if plan.OriginBase != first {
		t.Errorf("origin base is %q, want the fork point %q", plan.OriginBase, first)
	}
	prompt := plan.Runs[0].Prompt
	for _, want := range []string{"measured against " + base, "the origin base, " + first} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the prompt omits %q", want)
		}
	}
}

// An origin base newer than the base would call code the diff shows
// pre-existing, and one that names no commit anchors to nothing, so each is
// refused as a usage error.
func TestAnOriginBaseThatIsNotAnAncestorOfTheBaseIsRefused(t *testing.T) {
	dir, base := reviewRepo(t)
	for ref, want := range map[string]string{
		"HEAD":        "--origin-base HEAD resolves to ",
		"no-such-ref": "--origin-base no-such-ref: anchor it to the head: ",
	} {
		stdout, _, err := runCLI(t, dir, "code-review", "run", "--dry-run", "--base", base, "--origin-base", ref)
		if code := exitCodeOf(t, err); code != usageErrorExit {
			t.Errorf("--origin-base %s exited %d, want %d: %v", ref, code, usageErrorExit, err)
		}
		if err == nil || !strings.Contains(err.Error(), want) || stdout != "" {
			t.Errorf("--origin-base %s: stdout %q, error %v, want it to say %q", ref, stdout, err, want)
		}
	}
	if _, _, err := runCLI(t, dir, "code-review", "run", "--dry-run", "--base", base, "--origin-base", "HEAD"); err == nil ||
		!strings.Contains(err.Error(), "not an ancestor of the base") {
		t.Errorf("an origin base past the base was not refused as one: %v", err)
	}
}

// A pull request's origin base is its merge base, so the flag is refused
// before anything is read from GitHub.
func TestTheOriginBaseIsRefusedWithAPullRequest(t *testing.T) {
	dir, base := reviewRepo(t)
	_, _, err := runCLI(t, dir, "code-review", "run", "--pr", "7", "--origin-base", base)
	if code := exitCodeOf(t, err); code != usageErrorExit {
		t.Errorf("exited %d, want %d: %v", code, usageErrorExit, err)
	}
	if err == nil || err.Error() != "--origin-base names the base of a local change; a --pr review judges origin against the pull request's merge base" {
		t.Errorf("the refusal does not name the flag: %v", err)
	}
}

// stackedBranch is a repository with a landing branch, a lower branch that
// weakens the rules and adds a file, and an upper branch, checked out, that
// adds one more. The checkout's own manifest is edited and uncommitted.
func stackedBranch(t *testing.T) (dir, landing string) {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	dir, _ = reviewRepo(t)
	rules := func(who string) {
		writeIn(t, dir, ".agentic-toolkit/code-review/manifest.yaml", `version: 1
reviewers:
  correctness: {provider: claudecode, model: sonnet, prompt: "./reviewer.md"}
panels:
  `+who+`: {reviewers: [correctness], validate: false}
defaults: {worktree: `+who+`, pr: `+who+`}
`)
		writeIn(t, dir, ".agentic-toolkit/code-review/reviewer.md", who+" PROMPT\n")
		writeIn(t, dir, ".agentic-toolkit/code-review/notes/rules.md", who+" NOTE\n")
		writeIn(t, dir, ".agentic-toolkit/manifest.yaml", "stacks:\n  - ./.agentic-toolkit/catalog/stacks/team.yaml\n")
		writeIn(t, dir, ".agentic-toolkit/catalog/stacks/team.yaml", "review-notes:\n  - git\n")
		writeIn(t, dir, ".agentic-toolkit/catalog/review-notes/git.md", who+" STACK NOTE\n")
	}
	commit := func(message string) {
		runGit(t, dir, "add", "-A")
		runGit(t, dir, "commit", "-q", "-m", message)
	}
	rules("landing")
	commit("landing")
	landing = revParse(t, dir, "HEAD")
	runGit(t, dir, "branch", "landing")
	runGit(t, dir, "checkout", "-q", "-b", "lower")
	rules("lower")
	writeIn(t, dir, "lower.go", "package main\n")
	commit("lower")
	runGit(t, dir, "checkout", "-q", "-b", "upper")
	writeIn(t, dir, "upper.go", "package main\n")
	commit("upper")
	rules("checkout")
	runGit(t, dir, "checkout", "-q", "--", ".agentic-toolkit/code-review/reviewer.md",
		".agentic-toolkit/code-review/notes", ".agentic-toolkit/manifest.yaml", ".agentic-toolkit/catalog")
	return dir, landing
}

// A rules base supplies the manifest, the prompts and the notes, while the
// change reviewed stays the one the base names.
func TestARulesBaseSuppliesTheRulesAndLeavesTheDiffAlone(t *testing.T) {
	dir, landing := stackedBranch(t)
	t.Setenv("PATH", gitOnlyPath(t))
	lower := revParse(t, dir, "lower")

	stdout, stderr, err := runCLI(t, dir, "code-review", "run", "--dry-run", "--json",
		"--base", "lower", "--head", "upper", "--rules-base", "landing")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	var plan struct {
		originPlan
		Manifest  string `json:"manifest"`
		RulesBase string `json:"rules_base"`
		Panel     string `json:"panel"`
	}
	if err := json.Unmarshal([]byte(stdout), &plan); err != nil {
		t.Fatalf("--json is not valid JSON: %v\n%s", err, stdout)
	}
	if plan.RulesBase != landing || plan.Base != lower || plan.OriginBase != lower || plan.Panel != "landing" {
		t.Errorf("rules base %q, base %q, origin base %q, panel %q", plan.RulesBase, plan.Base, plan.OriginBase, plan.Panel)
	}
	prompt := plan.Runs[0].Prompt
	for _, want := range []string{"read from the rules base", "landing PROMPT", "landing NOTE", "landing STACK NOTE", "upper.go"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the prompt omits %q", want)
		}
	}
	for _, unwanted := range []string{"lower PROMPT", "lower NOTE", "lower STACK NOTE", "lower.go", "checkout"} {
		if strings.Contains(prompt, unwanted) {
			t.Errorf("the prompt carries %q", unwanted)
		}
	}

	text, _, err := runCLI(t, dir, "code-review", "run", "--dry-run", "--base", "lower", "--rules-base", "landing")
	if err != nil || !strings.Contains(text, "team.yaml at the rules base") {
		t.Errorf("the plan does not say where the stack was read: %v", err)
	}
}

// `explain` and `panels` answer from the manifest at the rules base, in the
// worktree context too, and never from the checkout.
func TestExplainAndPanelsReadTheManifestAtTheRulesBase(t *testing.T) {
	dir, landing := stackedBranch(t)
	for _, command := range []string{"explain", "panels"} {
		stdout, stderr, err := runCLI(t, dir, "code-review", command, "--json", "--base", "lower", "--rules-base", "landing")
		if err != nil {
			t.Fatalf("%s: %v\n%s", command, err, stderr)
		}
		if !strings.Contains(stdout, `"rules_base": "`+landing+`"`) {
			t.Errorf("%s does not name the rules base: %s", command, stdout)
		}
		if !strings.Contains(stdout, `"name": "landing"`) || strings.Contains(stdout, `"name": "checkout"`) {
			t.Errorf("%s did not read the manifest at the rules base: %s", command, stdout)
		}
		plain, _, err := runCLI(t, dir, "code-review", command, "--json", "--base", "lower")
		if err != nil || strings.Contains(plain, "rules_base") || !strings.Contains(plain, `"name": "checkout"`) {
			t.Errorf("%s without the flag: %v %s", command, err, plain)
		}
	}
}

// A rules base that names nothing fails rather than falling back, and a pull
// request takes its own.
func TestARulesBaseThatCannotApplyIsAUsageError(t *testing.T) {
	dir, base := reviewRepo(t)
	for _, args := range [][]string{
		{"run", "--dry-run", "--base", base, "--rules-base", "no-such-ref"},
		{"explain", "--base", base, "--rules-base", "no-such-ref"},
		{"panels", "--base", base, "--rules-base", "no-such-ref"},
		{"run", "--dry-run", "--base", base, "--rules-base", ""},
		{"run", "--pr", "7", "--rules-base", base},
		{"explain", "--pr", "7", "--rules-base", base},
	} {
		stdout, _, err := runCLI(t, dir, append([]string{"code-review"}, args...)...)
		if code := exitCodeOf(t, err); code != usageErrorExit {
			t.Errorf("%v exited %d, want %d: %v", args, code, usageErrorExit, err)
		}
		if err == nil || !strings.Contains(err.Error(), "--rules-base") || stdout != "" {
			t.Errorf("%v: stdout %q, error %v", args, stdout, err)
		}
	}
}
