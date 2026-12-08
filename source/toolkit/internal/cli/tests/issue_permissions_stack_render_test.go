package tests

import "testing"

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
// backlog reads, the triage checker and the Fixer's REST writes for a deferred
// finding's issue each stop on a permission prompt nobody answers without these
// grants. The triage contract writes the issue through REST, never GraphQL,
// so the gh issue grants above do not cover it.
func TestTheDefaultStackLetsTheReviewLoopsRunAndLabelADeferredFindingsIssue(t *testing.T) {
	allow := allowList(t, renderDefaultStack(t))

	for _, want := range []string{
		"Bash(agtk code-review run*)",
		"Bash(agtk pr wait*)",
		"Bash(agtk backlog verify *)",
		"Bash(agtk backlog list*)",
		"Bash(python3 *pr-review-resolver/scripts/check-triage.py *)",
		"Bash(gh api repos/*/issues -f title=*)",
		"Bash(gh api -X POST repos/*/issues/*/labels *)",
	} {
		if !hasRule(allow, want) {
			t.Errorf("the default stack does not pre-approve %q:\n%v", want, allow)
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
		"Bash(gh api *)",
	} {
		if hasRule(allow, rule) {
			t.Errorf("the default stack pre-approves %q", rule)
		}
	}
}
