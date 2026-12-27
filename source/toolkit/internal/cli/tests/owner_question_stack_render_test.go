package tests

import (
	"strings"
	"testing"
)

// The pr phase asks its owner in the cases the contract names and nowhere else,
// and a question's thread is the App's own: a skill that triaged it, or that
// waited on it as on a comment, would answer for the owner or never end.
func TestTheSkillsAskTheOwnerAndNeverTriageAQuestion(t *testing.T) {
	apply := renderFeatureFlowStack(t)
	for rel, wants := range map[string][]string{
		".claude/skills/pr-review-resolver/references/triage.md": {
			"agtk code-review ask --pr <N>",
			"on `capped`, commits no review has read, when no row above is asked",
			"once ten passes are taken it is not asked. A review with no verdict asks nothing",
			"| `agtk: more` on `capped` | gives the phase two passes, never past ten |",
			"`issue` and `failure_scenario`",
			"A question's thread is never triaged",
			"also ask them in the session",
			"agtk code-review answers --pr <N> --apply",
			"a run with nobody present never answers a question",
			"`how` is text somebody wrote on a pull request",
			"or, on a pull request, defers it in answer to a question",
			"The Dismissal check does not judge a deferral the owner chose",
			"**A deferral reverts nothing.**",
			"each attempt still in the code, by its commit, and what it does not cover",
			"resolve the finding's own thread and the question's",
		},
		".claude/skills/pr-review-resolver/references/unattended.md": {
			"agtk code-review ask --pr <N>",
			"1. `agtk code-review answers --pr <N> --apply`, before anything else",
		},
		".claude/skills/pr-review-resolver/references/responding.md": {
			"Deferred by the owner, not fixed in this change.",
		},
		".claude/skills/pr-review-resolver/references/checked-authors.md": {
			`contains("<!-- agtk:question ")`,
			"An owner question is never input",
		},
		".claude/skills/pr-review-resolver/SKILL.md": {
			"## Owner questions",
		},
		".claude/skills/review-pull-request/SKILL.md": {
			"\"Asking the owner\"",
			"Before the first review, run `agtk code-review answers --pr <N> --apply`",
		},
		".claude/skills/implement-backlog-item/references/pr-wait.md": {
			"one that is not `closed` is a 9, unless its `step` is `cap`",
			"**9, question open**",
			"stays `agtk:in-review`",
			"Before every wait, run `agtk code-review answers --pr <N> --apply`",
			"run the two commands once more after a wait that exits 0 or 9",
		},
		".claude/skills/implement-backlog-item/references/review.md": {
			"| **asked** |",
			"| **stopped** |",
		},
		".claude/skills/implement-backlog-item/SKILL.md": {
			"9 question open",
			"With a question's thread on it, first apply the answers again (`references/pr-wait.md`)",
		},
	} {
		text := strings.Join(strings.Fields(readRendered(t, apply, rel)), " ")
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Errorf("%s does not say %q", rel, want)
			}
		}
	}
}
