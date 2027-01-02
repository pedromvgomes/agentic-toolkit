// Package riskassess rates the risk of merging a pull request from facts already
// gathered about it and a model's rating of it (ADR 0080). It reads nothing
// itself.
package riskassess

import (
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/review"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
	"go.pedromvgomes.dev/agentic-toolkit/github"
	"go.pedromvgomes.dev/agentic-toolkit/prwait"
)

// Level is a risk level. A higher risk compares greater, and the zero value is
// no level.
type Level int

const (
	Low Level = iota + 1
	Medium
	High
)

// String is the level as the manifest and the JSON output write it.
func (l Level) String() string {
	switch l {
	case Low:
		return "low"
	case Medium:
		return "medium"
	case High:
		return "high"
	}
	return fmt.Sprintf("Level(%d)", int(l))
}

// ParseLevel is the level s names, as String writes it, and false when s names
// none.
func ParseLevel(s string) (Level, bool) {
	for l := Low; l <= High; l++ {
		if l.String() == s {
			return l, true
		}
	}
	return 0, false
}

// MarshalText refuses a value that is not a level.
func (l Level) MarshalText() ([]byte, error) {
	if l < Low || l > High {
		return nil, fmt.Errorf("%s is not a risk level", l)
	}
	return []byte(l.String()), nil
}

// Rule names what forced a level.
type Rule string

const (
	RuleMergeBlock    Rule = "merge_block"
	RuleChecks        Rule = "checks"
	RuleThreads       Rule = "threads"
	RuleApproval      Rule = "approval"
	RuleDangerousPath Rule = "dangerous_path"
	// RuleDiffSize is a diff too large for the model to be given whole.
	RuleDiffSize Rule = "diff_size"
	// RuleHiddenContents is a changed file whose contents the model is not given.
	RuleHiddenContents Rule = "hidden_contents"
)

// Reason is one rule that fired and the lowest level it forces.
type Reason struct {
	Rule  Rule  `json:"rule"`
	Level Level `json:"level"`
	// Detail can hold text from GitHub exactly as it arrived.
	Detail string `json:"detail"`
}

// Facts is what a rating is computed from.
type Facts struct {
	// Settings is the merge block of the branch the change lands on, nil when
	// that branch has none.
	Settings *stack.MergeConfig
	Head     prwait.HeadReading
	// Reviews is every review submitted on the pull request.
	Reviews []github.SubmittedReview
	// BaseChangedAt is when the pull request's base branch last changed, and
	// zero when it never has.
	BaseChangedAt time.Time
	// ChangedFiles is every changed path, relative to the repository root:
	// deleted files and both names of a renamed one included.
	ChangedFiles []string
}

// Assessment is a pull request's rating.
type Assessment struct {
	Level Level `json:"level"`
	// Reasons is empty, never nil, when no rule fired.
	Reasons []Reason `json:"reasons"`
	// ReferralPending reports a pending lydite/referral, which does not bear on
	// Level.
	ReferralPending bool `json:"referral_pending"`
	// ModelLevel is the model's own rating, and zero when it gave none.
	ModelLevel Level `json:"model_level,omitempty"`
	// ModelReasons is text a model wrote, and empty when it gave no rating.
	ModelReasons []string `json:"model_reasons,omitempty"`
	// ModelError says why the model gave no rating of a pull request the facts
	// rate High. It can hold text a model's CLI wrote.
	ModelError string `json:"model_error,omitempty"`
}

// AddModel records a model's rating, which raises Level and never lowers it.
func (a *Assessment) AddModel(level Level, reasons []string) {
	a.ModelLevel, a.ModelReasons = level, reasons
	a.Level = max(a.Level, level)
}

// AddDiffTooLarge records that the model could not be given the diff, which
// rates High.
func (a *Assessment) AddDiffTooLarge(detail string) {
	a.Level = High
	a.Reasons = append(a.Reasons, Reason{Rule: RuleDiffSize, Level: High, Detail: detail})
}

// AddHiddenContents records each file whose contents the model is not given,
// which rates High. The change's author decides what makes a file one, so no
// model's rating covers it.
func (a *Assessment) AddHiddenContents(files []string) {
	for _, file := range files {
		a.Level = High
		a.Reasons = append(a.Reasons, Reason{Rule: RuleHiddenContents, Level: High, Detail: file})
	}
}

// Assess rates a pull request from its facts. The level is the highest any rule forces, and Low
// when none fires.
func Assess(f Facts) Assessment {
	a := Assessment{Level: Low, Reasons: []Reason{}, ReferralPending: f.Head.ReferralPending}
	high := func(rule Rule, detail string) {
		a.Level = High
		a.Reasons = append(a.Reasons, Reason{Rule: rule, Level: High, Detail: detail})
	}

	if f.Settings == nil {
		high(RuleMergeBlock, "the entry manifest has no merge block")
	} else if problem := approvalProblem(f.Reviews, f.Settings.ReviewApp, f.Head.HeadSHA, f.BaseChangedAt); problem != "" {
		high(RuleApproval, problem)
	}

	for _, item := range f.Head.Failing {
		high(RuleChecks, fmt.Sprintf("%s %s is %s", item.Kind, item.Name, item.State))
	}
	if f.Head.NoChecks {
		// Pending holds only a placeholder here.
		high(RuleChecks, "no check ran on the head")
	} else {
		for _, item := range f.Head.Pending {
			high(RuleChecks, fmt.Sprintf("%s %s is %s", item.Kind, item.Name, item.State))
		}
	}

	// A change of base keeps the head's checks, which tested it against the old base.
	// GitHub's times are whole seconds, so one in the same second may be the earlier.
	if at := f.Head.OldestPullRequestCheckAt; !at.IsZero() && !at.After(f.BaseChangedAt) {
		high(RuleChecks, "a check ran before the base branch was changed")
	}

	for _, thread := range f.Head.UnresolvedThreads {
		high(RuleThreads, fmt.Sprintf("unresolved thread on %s: %s", thread.Path, thread.Excerpt))
	}

	patterns, problems := dangerousPatterns(f.Settings)
	for _, problem := range problems {
		high(RuleDangerousPath, problem)
	}
	prompt := PromptPath(f.Settings)
	for _, file := range f.ChangedFiles {
		// The prompt is a file name, so glob characters in it are literal.
		if (prompt != "" && file == prompt) || review.MatchAnyGlob(patterns, file) {
			high(RuleDangerousPath, file)
		}
	}
	return a
}

// approvalProblem says why the review App does not approve head, and is empty
// when it does. An approval counts only when it was submitted after the base
// branch last changed: a change of base keeps the head and its reviews, and
// gives the pull request a diff the App did not see. GitHub's times are whole
// seconds, so an approval in the same second may be the earlier of the two.
func approvalProblem(reviews []github.SubmittedReview, slug, head string, baseChangedAt time.Time) string {
	var latest *github.SubmittedReview
	var latestAt time.Time
	for i := range reviews {
		r := &reviews[i]
		if !r.Bot || !github.SameLogin(r.Author, slug) {
			continue
		}
		switch r.State {
		case "APPROVED", "CHANGES_REQUESTED", "DISMISSED":
			at, err := time.Parse(time.RFC3339, r.SubmittedAt)
			if err != nil {
				return fmt.Sprintf("a review of the review App %s has the unreadable time %q", slug, r.SubmittedAt)
			}
			if latest == nil || !at.Before(latestAt) {
				latest, latestAt = r, at
			}
		}
	}
	switch {
	case latest == nil:
		return fmt.Sprintf("the review App %s has not approved the pull request", slug)
	case latest.State != "APPROVED":
		return fmt.Sprintf("the latest deciding review of the review App %s is %s", slug, latest.State)
	case latest.CommitSHA != head:
		return fmt.Sprintf("the review App %s approved %s, and the head is %s", slug, latest.CommitSHA, head)
	case !latestAt.After(baseChangedAt):
		return fmt.Sprintf("the review App %s approved before the base branch was changed", slug)
	}
	return ""
}

const namespaceDir = ".agentic-toolkit"

// dangerousPatterns is the globs dangerous in every repository and the
// repository's own, where one whose last segment has no wildcard also covers
// everything below it. problems names each setting that cannot match what it is
// meant to protect, so a broken protection forces a level instead of passing
// unseen.
func dangerousPatterns(settings *stack.MergeConfig) (patterns, problems []string) {
	patterns = []string{
		".github/workflows/**",
		".github/actions/**",
		".lydite/**",
		namespaceDir + "/manifest.yaml",
	}
	if settings == nil {
		return patterns, nil
	}
	for _, p := range settings.DangerousPaths {
		if malformed(p) {
			problems = append(problems, fmt.Sprintf("merge.dangerous_paths holds %q, which is not a glob agtk can match", p))
			continue
		}
		patterns = append(patterns, p)
		if !strings.ContainsAny(path.Base(p), "*?") {
			patterns = append(patterns, p+"/**")
		}
	}
	if a := settings.Assessment; a != nil && a.Prompt != "" && PromptPath(settings) == "" {
		problems = append(problems, fmt.Sprintf("merge.assessment.prompt is %q, which is not a file under %s/", a.Prompt, namespaceDir))
	}
	return patterns, problems
}

// malformed reports a pattern review.MatchGlob accepts and matches against
// nothing its author meant: it has no error to return, and compares every
// character but `*` and `?` literally. Brackets, braces, a backslash and a
// leading `!` are syntax in other glob dialects; `?` matches a path that really
// holds one. `**` crosses segments only as a whole segment and acts as `*`
// inside a longer one.
func malformed(pattern string) bool {
	if strings.TrimSpace(pattern) != pattern || strings.HasPrefix(pattern, "!") || strings.ContainsAny(pattern, `[]{}\`) {
		return true
	}
	for _, segment := range strings.Split(pattern, "/") {
		if segment == "" || segment == "." || segment == ".." || (strings.Contains(segment, "**") && segment != "**") {
			return true
		}
	}
	return false
}

// PromptPath is the configured assessment prompt relative to the repository
// root, and empty when none is set or it is not a file under the namespace.
func PromptPath(settings *stack.MergeConfig) string {
	if settings == nil || settings.Assessment == nil || settings.Assessment.Prompt == "" {
		return ""
	}
	prompt := settings.Assessment.Prompt
	full := path.Join(namespaceDir, prompt)
	if path.IsAbs(prompt) || !strings.HasPrefix(full, namespaceDir+"/") {
		return ""
	}
	return full
}
