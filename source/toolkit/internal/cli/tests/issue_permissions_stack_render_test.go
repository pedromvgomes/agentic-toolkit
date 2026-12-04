package tests

import "testing"

// The backlog skills edit an issue's body, title and labels and comment on it
// from a session that may run unattended; without these grants each call
// stops on a permission prompt nobody answers.
func TestTheDefaultStackLetsAnAgentEditAndCommentOnIssues(t *testing.T) {
	allow := allowList(t, renderDefaultStack(t))

	for _, want := range []string{
		"Bash(gh issue edit *)",
		"Bash(gh issue comment *)",
	} {
		if !hasRule(allow, want) {
			t.Errorf("the default stack does not pre-approve %q:\n%v", want, allow)
		}
	}
}

// Creating an issue and deleting a label are not part of editing one: they
// keep asking.
func TestTheDefaultStackDoesNotPreApproveCreatingIssuesOrDeletingLabels(t *testing.T) {
	allow := allowList(t, renderDefaultStack(t))

	for _, rule := range []string{
		"Bash(gh issue create *)",
		"Bash(gh issue delete *)",
		"Bash(gh label delete *)",
	} {
		if hasRule(allow, rule) {
			t.Errorf("the default stack pre-approves %q", rule)
		}
	}
}
