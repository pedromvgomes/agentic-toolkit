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
