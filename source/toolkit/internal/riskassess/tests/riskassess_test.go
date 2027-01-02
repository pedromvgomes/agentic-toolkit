package tests

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/riskassess"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
	"go.pedromvgomes.dev/agentic-toolkit/github"
	"go.pedromvgomes.dev/agentic-toolkit/prwait"
)

const head = "head-sha"

func appReview(state, sha, at string) github.SubmittedReview {
	return github.SubmittedReview{Author: "review-app[bot]", Bot: true, State: state, CommitSHA: sha, SubmittedAt: at}
}

// clean is a pull request no rule fires on.
func clean() riskassess.Facts {
	return riskassess.Facts{
		Settings: &stack.MergeConfig{
			Ceiling: "low", ReviewApp: "review-app", DangerousPaths: []string{"release/**"},
			Assessment: &stack.MergeAssessment{Prompt: "./prompts/merge[1].md"},
		},
		Head:         prwait.HeadReading{HeadSHA: head},
		Reviews:      []github.SubmittedReview{appReview("APPROVED", head, "2026-01-02T00:00:00Z")},
		ChangedFiles: []string{"main.go", ".github/CODEOWNERS", ".agentic-toolkit/repo.md", "docs/.lydite/x"},
	}
}

func TestAssess(t *testing.T) {
	const (
		t1 = "2026-01-01T00:00:00Z"
		t2 = "2026-01-02T00:00:00Z"
		t3 = "2026-01-03T00:00:00Z"
	)
	type facts = riskassess.Facts
	reviews := func(r ...github.SubmittedReview) func(*facts) {
		return func(f *facts) { f.Reviews = r }
	}
	changed := func(path string) func(*facts) {
		return func(f *facts) { f.ChangedFiles = append(f.ChangedFiles, path) }
	}
	dangerous := func(pattern string) func(*facts) {
		return func(f *facts) { f.Settings.DangerousPaths = []string{pattern} }
	}
	prompt := func(path string) func(*facts) {
		return func(f *facts) { f.Settings.Assessment.Prompt = path }
	}
	approvedAt := func(at, baseChanged string) func(*facts) {
		return func(f *facts) {
			changed, err := time.Parse(time.RFC3339, baseChanged)
			if err != nil {
				t.Fatal(err)
			}
			f.Reviews, f.BaseChangedAt = []github.SubmittedReview{appReview("APPROVED", head, at)}, changed
		}
	}
	// The approval is after the change of base, so only the check can fire.
	checkedAt := func(at, baseChanged string) func(*facts) {
		return func(f *facts) {
			approvedAt(t3, baseChanged)(f)
			checked, err := time.Parse(time.RFC3339, at)
			if err != nil {
				t.Fatal(err)
			}
			f.Head.OldestPullRequestCheckAt = checked
		}
	}
	user := appReview("APPROVED", head, t2)
	user.Author, user.Bot = "review-app", false
	otherApp := appReview("APPROVED", head, t2)
	otherApp.Author = "other-app[bot]"
	bareSlug := appReview("APPROVED", head, t2)
	bareSlug.Author = "review-app"

	// An empty rule means that none fires; otherwise exactly one reason does,
	// with detail in it.
	for name, tc := range map[string]struct {
		change func(*facts)
		rule   riskassess.Rule
		detail string
	}{
		"nothing fires":    {change: func(*facts) {}},
		"no assessment":    {change: func(f *facts) { f.Settings.Assessment = nil }},
		"no prompt":        {change: prompt("")},
		"referral pending": {change: func(f *facts) { f.Head.ReferralPending = true }},

		"no merge block": {func(f *facts) { f.Settings = nil }, riskassess.RuleMergeBlock, "no merge block"},

		"failing check": {func(f *facts) {
			f.Head.Failing = []prwait.Item{{Kind: "check-run", Name: "te\nst", State: "failure"}}
		}, riskassess.RuleChecks, "te\nst is failure"},
		"pending status": {func(f *facts) {
			f.Head.Pending = []prwait.Item{{Kind: "status", Name: "ci", State: "pending"}}
		}, riskassess.RuleChecks, "ci is pending"},
		"running check": {func(f *facts) {
			f.Head.Pending = []prwait.Item{{Kind: "check-run", Name: "ci", State: "in_progress"}}
		}, riskassess.RuleChecks, "ci is in_progress"},
		"no checks": {func(f *facts) {
			f.Head.NoChecks = true
			f.Head.Pending = []prwait.Item{{Kind: "none", Name: "placeholder", State: "pending"}}
		}, riskassess.RuleChecks, "no check"},

		"check before the base changed":        {checkedAt(t1, t2), riskassess.RuleChecks, "before the base branch was changed"},
		"check in the second the base changed": {checkedAt(t2, t2), riskassess.RuleChecks, "before the base branch was changed"},
		"check after the base changed":         {change: checkedAt(t3, t2)},
		"check on a base that never changed": {change: func(f *facts) {
			checkedAt(t1, t2)(f)
			f.BaseChangedAt = time.Time{}
		}},

		"unresolved thread": {func(f *facts) {
			f.Head.UnresolvedThreads = []prwait.Thread{{Path: "a.go", Excerpt: "why?"}}
		}, riskassess.RuleThreads, "a.go: why?"},

		"no review":              {reviews(), riskassess.RuleApproval, "has not approved"},
		"user holding the slug":  {reviews(user), riskassess.RuleApproval, "has not approved"},
		"another App":            {reviews(otherApp), riskassess.RuleApproval, "has not approved"},
		"only a comment":         {reviews(appReview("COMMENTED", head, t2)), riskassess.RuleApproval, "has not approved"},
		"changes requested":      {reviews(appReview("CHANGES_REQUESTED", head, t2)), riskassess.RuleApproval, "CHANGES_REQUESTED"},
		"approval dismissed":     {reviews(appReview("DISMISSED", head, t2)), riskassess.RuleApproval, "DISMISSED"},
		"approval of old commit": {reviews(appReview("APPROVED", "old-sha", t2)), riskassess.RuleApproval, "approved old-sha"},
		"superseded approval, newest first": {
			reviews(appReview("CHANGES_REQUESTED", head, t3), appReview("APPROVED", head, t1)), riskassess.RuleApproval, "CHANGES_REQUESTED"},
		"tie goes to the later position": {
			reviews(appReview("APPROVED", head, t2), appReview("CHANGES_REQUESTED", head, t2)), riskassess.RuleApproval, "CHANGES_REQUESTED"},
		"approval after changes requested":  {change: reviews(appReview("APPROVED", head, t2), appReview("CHANGES_REQUESTED", head, t1))},
		"comment after the approval":        {change: reviews(appReview("APPROVED", head, t2), appReview("COMMENTED", head, t3))},
		"App named by its bare slug":        {change: reviews(bareSlug)},
		"user's rejection is not the App's": {change: reviews(appReview("APPROVED", head, t2), github.SubmittedReview{Author: "review-app", State: "CHANGES_REQUESTED", SubmittedAt: t3})},

		"approval before the base changed":         {approvedAt(t1, t2), riskassess.RuleApproval, "before the base branch was changed"},
		"approval in the second the base changed":  {approvedAt(t2, t2), riskassess.RuleApproval, "before the base branch was changed"},
		"approval after the base changed":          {change: approvedAt(t3, t2)},
		"approval earlier, in another time offset": {approvedAt("2026-01-02T01:00:00+02:00", t2), riskassess.RuleApproval, "before the base branch was changed"},
		"approval with an unreadable time":         {reviews(appReview("APPROVED", head, "soon")), riskassess.RuleApproval, `unreadable time "soon"`},

		"workflow":          {changed(".github/workflows/ci.yml"), riskassess.RuleDangerousPath, ".github/workflows/ci.yml"},
		"action":            {changed(".github/actions/changes/affected.sh"), riskassess.RuleDangerousPath, ".github/actions/changes/affected.sh"},
		"lydite":            {changed(".lydite/components.yml"), riskassess.RuleDangerousPath, ".lydite/components.yml"},
		"entry manifest":    {changed(".agentic-toolkit/manifest.yaml"), riskassess.RuleDangerousPath, ".agentic-toolkit/manifest.yaml"},
		"assessment prompt": {changed(".agentic-toolkit/prompts/merge[1].md"), riskassess.RuleDangerousPath, "merge[1].md"},
		"repository's own":  {changed("release/notes/v1.md"), riskassess.RuleDangerousPath, "release/notes/v1.md"},
		"file below a plain directory": {func(f *facts) {
			f.Settings.DangerousPaths = []string{"release"}
			f.ChangedFiles = []string{"release/notes/v1.md"}
		}, riskassess.RuleDangerousPath, "release/notes/v1.md"},
		"sibling sharing a plain path's prefix": {change: func(f *facts) {
			f.Settings.DangerousPaths = []string{"release"}
			f.ChangedFiles = []string{"release-notes.md"}
		}},
		"file two levels below a single star": {change: func(f *facts) {
			f.Settings.DangerousPaths = []string{"release/*"}
			f.ChangedFiles = []string{"release/notes/v1.md"}
		}},
		"built-in beside the repository's own": {func(f *facts) {
			f.Settings.DangerousPaths = nil
			f.ChangedFiles = []string{".lydite/components.yml"}
		}, riskassess.RuleDangerousPath, ".lydite/components.yml"},

		"empty glob":             {dangerous(""), riskassess.RuleDangerousPath, `""`},
		"glob with leading /":    {dangerous("/release/**"), riskassess.RuleDangerousPath, `"/release/**"`},
		"glob with trailing /":   {dangerous("release/"), riskassess.RuleDangerousPath, `"release/"`},
		"glob with a . segment":  {dangerous("./release"), riskassess.RuleDangerousPath, `"./release"`},
		"glob with a .. segment": {dangerous("a/../release"), riskassess.RuleDangerousPath, `"a/../release"`},
		"glob with whitespace":   {dangerous("release/** "), riskassess.RuleDangerousPath, `"release/** "`},
		"unclosed class":         {dangerous("release/[a"), riskassess.RuleDangerousPath, `"release/[a"`},
		"braces":                 {dangerous("{a,b}/**"), riskassess.RuleDangerousPath, `"{a,b}/**"`},
		"negation":               {dangerous("!release/**"), riskassess.RuleDangerousPath, `"!release/**"`},
		"** inside a segment":    {dangerous("release/**.md"), riskassess.RuleDangerousPath, `"release/**.md"`},

		"prompt outside the namespace": {prompt("../prompt.md"), riskassess.RuleDangerousPath, `"../prompt.md"`},
		"prompt in a sibling":          {prompt("../.agentic-toolkit-x/p.md"), riskassess.RuleDangerousPath, `"../.agentic-toolkit-x/p.md"`},
		"absolute prompt":              {prompt("/prompt.md"), riskassess.RuleDangerousPath, `"/prompt.md"`},
		"prompt is the namespace":      {prompt("."), riskassess.RuleDangerousPath, `"."`},
	} {
		t.Run(name, func(t *testing.T) {
			f := clean()
			tc.change(&f)
			got := riskassess.Assess(f)
			if got.ReferralPending != f.Head.ReferralPending {
				t.Errorf("referral pending = %v", got.ReferralPending)
			}
			if tc.rule == "" {
				if got.Level != riskassess.Low || len(got.Reasons) != 0 {
					t.Errorf("got %+v, want low with no reason", got)
				}
				return
			}
			if got.Level != riskassess.High || len(got.Reasons) != 1 {
				t.Fatalf("got %+v, want high with one reason", got)
			}
			if r := got.Reasons[0]; r.Rule != tc.rule || r.Level != riskassess.High || !strings.Contains(r.Detail, tc.detail) {
				t.Errorf("reason = %+v, want rule %s and detail holding %q", r, tc.rule, tc.detail)
			}
		})
	}
}

func TestAssessReportsEveryRuleThatFires(t *testing.T) {
	f := clean()
	f.Settings = nil
	f.Head.NoChecks = true
	f.Head.UnresolvedThreads = []prwait.Thread{{Path: "a.go"}}
	f.ChangedFiles = []string{".lydite/a", ".github/workflows/b"}
	if got := riskassess.Assess(f); len(got.Reasons) != 5 {
		t.Errorf("reasons = %+v, want 5", got.Reasons)
	}
}

func TestLevelsAreWrittenByName(t *testing.T) {
	got, err := json.Marshal([]riskassess.Level{riskassess.Low, riskassess.Medium, riskassess.High})
	if want := `["low","medium","high"]`; err != nil || string(got) != want {
		t.Errorf("got %s, %v; want %s", got, err, want)
	}
}

func TestAssessmentJSON(t *testing.T) {
	f := clean()
	f.Head.ReferralPending = true
	low, err := json.Marshal(riskassess.Assess(f))
	if want := `{"level":"low","reasons":[],"referral_pending":true}`; err != nil || string(low) != want {
		t.Errorf("got %s, %v; want %s", low, err, want)
	}
	f = clean()
	f.ChangedFiles = []string{".lydite/a"}
	high, err := json.Marshal(riskassess.Assess(f))
	if want := `{"level":"high","reasons":[{"rule":"dangerous_path","level":"high","detail":".lydite/a"}],"referral_pending":false}`; err != nil || string(high) != want {
		t.Errorf("got %s, %v; want %s", high, err, want)
	}
	if _, err := json.Marshal(riskassess.Assessment{}); err == nil {
		t.Error("an assessment with no level was encoded")
	}
}

// Only a configured prompt under the namespace adds a dangerous path of its own.
func TestWithoutAPromptNoFurtherPathIsDangerous(t *testing.T) {
	f := clean()
	f.Settings.Assessment = nil
	f.ChangedFiles = []string{"lydite", "prompts/merge.md"}
	if got := riskassess.Assess(f); len(got.Reasons) != 0 {
		t.Errorf("reasons = %+v, want none", got.Reasons)
	}
}
