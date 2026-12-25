package reviewrun

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/review"
)

// stackedManifest runs one repo-local reviewer, judge and validator on a panel
// named panel, and excludes exclude.
func stackedManifest(panel, exclude string) string {
	return `version: 1
reviewers:
  correctness: {provider: claudecode, model: sonnet, prompt: "./reviewer.md"}
judge:     {provider: claudecode, model: opus,   prompt: "./judge.md"}
validator: {provider: claudecode, model: sonnet, prompt: "./validator.md"}
panels:
  ` + panel + `: {reviewers: [correctness], validate: true}
defaults:
  worktree: ` + panel + `
  pr:       ` + panel + `
exclude: ["` + exclude + `"]
`
}

// stackedRepo is a change on top of an unmerged one: landing is where both left
// the branch they land on, lower the unmerged change, which rewrites every rule,
// and pushed an earlier commit of the change itself, which rewrites them again.
func stackedRepo(t *testing.T) (r *gitRepo, landing, lower, pushed string) {
	t.Helper()
	r = newGitRepo(t)
	rules := func(who, panel, exclude string) {
		r.write(review.ManifestRelPath, stackedManifest(panel, exclude))
		for _, role := range []string{"reviewer", "judge", "validator"} {
			r.write(review.ManifestDir+"/"+role+".md", who+" "+role+" prompt\n")
		}
		r.write(notePath("rules.md"), "---\ninclude: [docs/RULES.md]\n---\n"+who+" note\n")
		r.write("docs/RULES.md", who+" include\n")
		r.write("docs/THREAT_MODEL.md", who+" document\n")
	}
	rules("LANDING", "strict", "vendor/**")
	r.write(notePath("scoped.md"), "---\npaths: [\"lower.go\"]\n---\nSCOPED TO THE CHANGE BELOW\n")
	landing = r.commit("landing")
	rules("LOWER", "lax", "upper.go")
	r.write("lower.go", "package main\n")
	lower = r.commit("lower")
	rules("UPPER", "own", "upper.go")
	pushed = r.commit("pushed")
	r.write("upper.go", "package main\n\nvar upper = 1\n")
	r.commit("upper")
	return r, landing, lower, pushed
}

// Every rule comes from the rules base in every context, on a narrowed pass
// too, for each role a review runs. What is reviewed stays the change's own.
func TestAReviewWithARulesBaseReadsEveryRuleThere(t *testing.T) {
	r, landing, lower, pushed := stackedRepo(t)
	for name, opts := range map[string]Options{
		"a pull request":          {Context: review.ContextPR, Base: lower, OriginBase: lower},
		"a narrowed pull request": {Context: review.ContextPR, Base: lower, OriginBase: lower, Since: pushed},
		"a local review":          {Context: review.ContextWorktree, Base: lower},
		"a narrowed local review": {Context: review.ContextWorktree, Base: pushed, OriginBase: lower},
	} {
		t.Run(name, func(t *testing.T) {
			inv := &scripted{
				reviewer:  []string{findingJSONFor("upper.go", "correctness", "AMBER", "var upper = 1")},
				validator: []string{`{"verdict":"confirmed","reason":"it holds"}`},
				judge:     `{"findings":[],"good":[]}`,
			}
			opts.Dir, opts.Head, opts.RulesBase, opts.invoker = r.dir, "HEAD", landing, inv
			got, err := Run(context.Background(), opts)
			if err != nil {
				t.Fatal(err)
			}
			if got.Panel != "strict" || got.RulesBase != landing || got.OriginBase != lower {
				t.Errorf("panel %q, rules base %q, origin base %q", got.Panel, got.RulesBase, got.OriginBase)
			}
			ran := map[string]bool{}
			for _, prompt := range inv.seen {
				role := roleOf(prompt)
				ran[role] = true
				// The diff may quote the change's own rewrite of a rule.
				rules, change, _ := strings.Cut(prompt, "# The change")
				for _, want := range []string{"LANDING " + role + " prompt", "LANDING note", "LANDING include"} {
					if !strings.Contains(rules, want) {
						t.Errorf("the %s is not given %q", role, want)
					}
				}
				for _, not := range []string{"LOWER", "UPPER", "SCOPED TO THE CHANGE BELOW"} {
					if strings.Contains(rules, not) {
						t.Errorf("the %s's rules carry %q", role, not)
					}
				}
				if !strings.Contains(change, "+var upper = 1") || strings.Contains(change, "lower.go") {
					t.Errorf("the %s's diff is not the change's own", role)
				}
			}
			if len(ran) != 3 {
				t.Errorf("roles that ran: %v, want all three", ran)
			}
		})
	}
}

// A preview plans the judge from the rules base as well, and a review whose
// caller names no commit for the documents reads them there.
func TestAPreparedReviewReadsTheJudgeAndTheDocumentsAtTheRulesBase(t *testing.T) {
	r, landing, lower, _ := stackedRepo(t)
	plan, _, _, root, err := Prepare(Options{
		Dir: r.dir, Base: lower, RulesBase: landing, Head: "HEAD", Context: review.ContextWorktree,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if plan.RulesBase != landing || !plan.Judged() {
		t.Fatalf("rules base %q, judged %v", plan.RulesBase, plan.Judged())
	}
	for _, run := range plan.Runs {
		if !strings.HasPrefix(run.Prompt, "LANDING "+run.Role+" prompt") {
			t.Errorf("the planned %s starts %.40q", run.Role, run.Prompt)
		}
	}
	got, err := os.ReadFile(filepath.Join(root.BaseDocs, "docs", "THREAT_MODEL.md"))
	if err != nil || string(got) != "LANDING document\n" {
		t.Errorf("the document = %q, %v", got, err)
	}
}

// Without a rules base each kind of rule has its own fallback. On a narrowed
// local pass they are three different commits: the checkout, the diff's base and
// the origin base.
func TestWithoutARulesBaseEachRuleKeepsItsOwnBase(t *testing.T) {
	r, _, lower, pushed := stackedRepo(t)
	r.write(review.ManifestRelPath, stackedManifest("checkout", "vendor/**"))

	plan, _, _, root, err := Prepare(Options{
		Dir: r.dir, Base: pushed, OriginBase: lower, Head: "HEAD", Context: review.ContextWorktree,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if plan.Panel != "checkout" || plan.RulesBase != "" {
		t.Errorf("panel %q, rules base %q", plan.Panel, plan.RulesBase)
	}
	rules, _, _ := strings.Cut(plan.Runs[0].Prompt, "# The change")
	for _, want := range []string{"UPPER reviewer prompt", "LOWER note", "LOWER include"} {
		if !strings.Contains(rules, want) {
			t.Errorf("the reviewer is not given %q", want)
		}
	}
	got, err := os.ReadFile(filepath.Join(root.BaseDocs, "docs", "THREAT_MODEL.md"))
	if err != nil || string(got) != "LOWER document\n" {
		t.Errorf("the document = %q, %v", got, err)
	}
}

// An error about a note read at the rules base sends its reader to that commit.
func TestANoteErrorNamesTheRulesBase(t *testing.T) {
	r := newGitRepo(t)
	r.write(review.ManifestRelPath, stackedManifest("strict", "vendor/**"))
	for _, role := range []string{"reviewer", "judge", "validator"} {
		r.write(review.ManifestDir+"/"+role+".md", role+" prompt\n")
	}
	r.write(notePath("rules.md"), "---\ninclude: [docs]\n---\nnote\n")
	r.write("docs/RULES.md", "include\n")
	landing := r.commit("landing")
	r.write("upper.go", "package main\n")
	r.commit("upper")

	_, _, _, _, err := Prepare(Options{
		Dir: r.dir, Base: landing, RulesBase: landing, Head: "HEAD", Context: review.ContextWorktree,
	})
	if err == nil || !strings.Contains(err.Error(), "is not a file at the rules base") {
		t.Errorf("error = %v", err)
	}
}
