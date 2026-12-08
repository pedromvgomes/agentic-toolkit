package tests

import (
	"strings"
	"testing"
)

// The backlog skills create an issue, edit its body, title and labels and
// comment on it from a session that may run unattended; without these grants
// each call stops on a permission prompt nobody answers.
func TestTheDefaultStackLetsAnAgentCreateEditAndCommentOnIssues(t *testing.T) {
	allow := allowList(t, renderDefaultStack(t))

	for _, want := range []string{
		"Bash(gh issue edit *)",
		"Bash(gh issue comment *)",
		"Bash(gh issue create *)",
	} {
		if !hasRule(allow, want) {
			t.Errorf("the default stack does not pre-approve %q:\n%v", want, allow)
		}
	}
}

// Deleting an issue or a label cannot be undone from the issue, so it keeps
// asking.
func TestTheDefaultStackDoesNotPreApproveDeletingIssuesOrLabels(t *testing.T) {
	allow := allowList(t, renderDefaultStack(t))

	for _, rule := range []string{
		"Bash(gh issue delete *)",
		"Bash(gh label delete *)",
	} {
		if hasRule(allow, rule) {
			t.Errorf("the default stack pre-approves %q", rule)
		}
	}
}

// The review loops run unattended: a review, the wait on a pull request, the
// backlog reads and the triage checker each stop on a permission prompt nobody
// answers without these grants. The Fixer creates and labels a deferred
// finding's issue through the gh issue grants above.
func TestTheDefaultStackLetsTheReviewLoopsRun(t *testing.T) {
	allow := allowList(t, renderDefaultStack(t))

	for _, want := range []string{
		"Bash(agtk code-review run*)",
		"Bash(agtk pr wait*)",
		"Bash(agtk backlog verify *)",
		"Bash(agtk backlog list*)",
		"Bash(python3 .claude/skills/pr-review-resolver/scripts/check-triage.py *)",
	} {
		if !hasRule(allow, want) {
			t.Errorf("the default stack does not pre-approve %q:\n%v", want, allow)
		}
	}
}

// A `*` in a Bash rule matches any characters, spaces included. Placed between
// an interpreter and its script it also matches the interpreter's own flags, so
// `python3 *x.py *` pre-approves `python3 -c '<any code>' x.py` and every other
// program that merely names the script. An interpreter's first argument is
// therefore always spelled out in full.
func TestTheDefaultStackNeverWildcardsAnInterpretersFirstArgument(t *testing.T) {
	allow := allowList(t, renderDefaultStack(t))
	interpreters := map[string]bool{"python3": true, "python": true, "node": true, "bash": true, "sh": true}

	for _, rule := range allow {
		command, ok := strings.CutPrefix(rule, "Bash(")
		if !ok {
			continue
		}
		fields := strings.Fields(strings.TrimSuffix(command, ")"))
		if len(fields) == 0 || !interpreters[strings.TrimRight(fields[0], "*")] {
			continue
		}
		if strings.Contains(fields[0], "*") || len(fields) > 1 && strings.Contains(fields[1], "*") {
			t.Errorf("the default stack pre-approves %q: its wildcard matches the interpreter's flags", rule)
		}
	}
}

// Approving a pull request and registering a repository are a person's
// decisions, so neither is pre-approved.
func TestTheDefaultStackDoesNotPreApproveApprovingOrRegistering(t *testing.T) {
	allow := allowList(t, renderDefaultStack(t))

	for _, rule := range []string{
		"Bash(agtk code-review approve*)",
		"Bash(agtk code-review register*)",
		"Bash(agtk code-review*)",
	} {
		if hasRule(allow, rule) {
			t.Errorf("the default stack pre-approves %q", rule)
		}
	}
}

// gh api takes any endpoint, method and fields, and a `*` in a Bash rule
// matches spaces and flags, so every pattern over it also matches a call that
// approves or merges a pull request: `gh api -X POST repos/o/r/pulls/7/reviews
// -f event=APPROVE -f body=/issues/1/labels x` matches `gh api -X POST
// repos/*/issues/*/labels *`. No gh api rule is pre-approved.
func TestTheDefaultStackNeverPreApprovesGhAPI(t *testing.T) {
	allow := allowList(t, renderDefaultStack(t))

	for _, rule := range allow {
		if command, ok := strings.CutPrefix(rule, "Bash("); ok && strings.HasPrefix(strings.Join(strings.Fields(command), " "), "gh api") {
			t.Errorf("the default stack pre-approves %q: gh api accepts any endpoint and method", rule)
		}
	}
}
