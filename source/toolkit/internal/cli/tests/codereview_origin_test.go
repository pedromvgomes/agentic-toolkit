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
// pre-existing, so it is refused as a usage error.
func TestAnOriginBaseThatIsNotAnAncestorOfTheBaseIsRefused(t *testing.T) {
	dir, base := reviewRepo(t)
	res := runBinaryIn(t, dir, "", "code-review", "run", "--dry-run", "--base", base, "--origin-base", "HEAD")
	if res.Code != usageErrorExit {
		t.Errorf("exited %d, want %d; stderr: %s", res.Code, usageErrorExit, res.Stderr)
	}
	if !strings.Contains(res.Stderr, "not an ancestor of the base") || res.Stdout != "" {
		t.Errorf("stdout %q, stderr %q", res.Stdout, res.Stderr)
	}
}

// A pull request's origin base is its merge base, so the flag is refused.
func TestTheOriginBaseIsRefusedWithAPullRequest(t *testing.T) {
	dir, base := reviewRepo(t)
	res := runBinaryIn(t, dir, "", "code-review", "run", "--pr", "7", "--origin-base", base)
	if res.Code != usageErrorExit {
		t.Errorf("exited %d, want %d; stderr: %s", res.Code, usageErrorExit, res.Stderr)
	}
	if !strings.Contains(res.Stderr, "--origin-base") {
		t.Errorf("the refusal does not name the flag: %s", res.Stderr)
	}
}
