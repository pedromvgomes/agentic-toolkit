package tests

import (
	"regexp"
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
// backlog reads, the triage checker, the question to the owner and the reading of
// its answer each stop on a permission prompt nobody answers without these grants. The checker is granted as `agtk code-review
// triage`, built into agtk. The Fixer creates and labels a deferred finding's
// issue through the gh issue grants above.
func TestTheDefaultStackLetsTheReviewLoopsRun(t *testing.T) {
	allow := allowList(t, renderDefaultStack(t))

	for _, want := range []string{
		"Bash(agtk code-review run*)",
		"Bash(agtk pr wait*)",
		"Bash(agtk pr threads *)",
		"Bash(agtk backlog verify *)",
		"Bash(agtk backlog list*)",
		"Bash(agtk code-review triage *)",
		"Bash(agtk code-review ask *)",
		"Bash(agtk code-review answers *)",
		"Bash(agtk code-review loop begin *)",
		"Bash(agtk code-review loop status *)",
		"Bash(agtk code-review loop report *)",
		"Bash(agtk code-review loop path *)",
	} {
		if !hasRule(allow, want) {
			t.Errorf("the default stack does not pre-approve %q:\n%v", want, allow)
		}
	}
}

// An interpreter runs whatever program it is handed, and a `*` in a Bash rule
// matches any characters, its flags included, so no grant over an interpreter
// is narrow enough for an unattended loop. Every command the skills need is an
// agtk, git or gh command; no allow rule starts with an interpreter.
func TestTheDefaultStackPreApprovesNoInterpreter(t *testing.T) {
	allow := allowList(t, renderDefaultStack(t))
	interpreters := map[string]bool{"python3": true, "python": true, "node": true, "bash": true, "sh": true}

	for _, rule := range allow {
		command, ok := strings.CutPrefix(rule, "Bash(")
		if !ok {
			continue
		}
		fields := strings.Fields(strings.TrimSuffix(command, ")"))
		if len(fields) > 0 && interpreters[strings.TrimRight(fields[0], "*")] {
			t.Errorf("the default stack pre-approves %q, which runs an interpreter", rule)
		}
	}
}

// A grant that names a file in the working tree runs whatever the checkout
// holds at that path, and the checkout is the change under review: a pull
// request that writes there has its own code run with no prompt by every
// unattended loop that calls it. No allow rule names a rendered skill's or a
// scripts/ file.
func TestTheDefaultStackNeverPreApprovesAFileInTheCheckout(t *testing.T) {
	allow := allowList(t, renderDefaultStack(t))

	for _, rule := range allow {
		command, ok := strings.CutPrefix(rule, "Bash(")
		if !ok {
			continue
		}
		for _, field := range strings.Fields(strings.TrimSuffix(command, ")")) {
			field = strings.TrimPrefix(field, "./")
			for _, dir := range []string{".claude/", ".agents/", "scripts/"} {
				if strings.HasPrefix(field, dir) || strings.Contains(field, "/"+dir) {
					t.Errorf("the default stack pre-approves %q: it runs %s from the working tree", rule, field)
				}
			}
		}
	}
}

// bashRuleAllows reports whether a `Bash(...)` permission rule pre-approves
// command. `*` matches any characters, a trailing `:*` matches the prefix alone
// or the prefix followed by arguments, and runs of whitespace compare equal.
func bashRuleAllows(rule, command string) bool {
	pattern, ok := strings.CutPrefix(rule, "Bash(")
	if !ok {
		return false
	}
	pattern = strings.Join(strings.Fields(strings.TrimSuffix(pattern, ")")), " ")
	command = strings.Join(strings.Fields(command), " ")

	expr := ""
	if prefix, ok := strings.CutSuffix(pattern, ":*"); ok {
		expr = regexp.QuoteMeta(prefix) + "( .*)?"
	} else {
		parts := strings.Split(pattern, "*")
		for i, part := range parts {
			parts[i] = regexp.QuoteMeta(part)
		}
		expr = strings.Join(parts, ".*")
	}
	return regexp.MustCompile("^" + expr + "$").MatchString(command)
}

func TestBashRuleAllowsMatchesWildcardGrantsAndNothingNarrower(t *testing.T) {
	const accept = "agtk code-review accept --phase pr --fingerprint 0123456789ab"
	const acceptLocal = "agtk code-review accept --phase local --fingerprint 0123456789ab"
	const approve = "agtk code-review approve --pr 7"
	const register = "agtk code-review register --app-id 1 --key-file k.pem"
	const loopRaise = "agtk code-review loop raise --phase pr --max 10"

	for _, tc := range []struct {
		rule, command string
		want          bool
	}{
		{"Bash(agtk code-review accept:*)", accept, true},
		{"Bash(agtk code-review accept --phase*)", accept, true},
		{"Bash(agtk code-review accept*)", accept, true},
		{"Bash(agtk *)", accept, true},
		{"Bash(agtk  code-review   accept *)", accept, true},
		{"Bash(agtk code-review accept)", accept, false},
		{"Bash(agtk code-review triage *)", accept, false},
		{"Bash(agtk code-review acceptance:*)", accept, false},
		{"Read(agtk *)", accept, false},
		{"Bash(agtk code-review approve --pr*)", approve, true},
		{"Bash(agtk code-review accept --phase local*)", acceptLocal, true},
		{"Bash(agtk code-review register:*)", register, true},
		{"Bash(agtk code-review triage *)", acceptLocal, false},
		{"Bash(agtk code-review triage *)", approve, false},
		{"Bash(agtk code-review triage *)", register, false},
		{"Bash(agtk code-review loop raise:*)", loopRaise, true},
		{"Bash(agtk code-review loop raise --phase pr*)", loopRaise, true},
		{"Bash(agtk code-review triage *)", loopRaise, false},
		{"Bash(agtk code-review loop begin *)", loopRaise, false},
		{"Bash(agtk code-review loop raise --phase local*)", loopRaise, false},
	} {
		if got := bashRuleAllows(tc.rule, tc.command); got != tc.want {
			t.Errorf("bashRuleAllows(%q, %q) = %v, want %v", tc.rule, tc.command, got, tc.want)
		}
	}
}

// Approving a pull request, registering a repository, accepting a review
// finding and raising a review phase's cap are a person's decisions, so no
// allow rule, whatever wildcard form it takes, pre-approves them.
func TestTheDefaultStackDoesNotPreApproveApprovingOrRegistering(t *testing.T) {
	allow := allowList(t, renderDefaultStack(t))

	for _, command := range []string{
		"agtk code-review accept --phase pr --fingerprint 0123456789ab",
		"agtk code-review accept --phase local --fingerprint 0123456789ab",
		"agtk code-review approve --pr 7",
		"agtk code-review loop raise --phase pr --max 10",
		"agtk code-review loop raise --phase local --max 10",
		"agtk code-review register --app-id 1 --key-file k.pem",
	} {
		for _, rule := range allow {
			if bashRuleAllows(rule, command) {
				t.Errorf("the default stack rule %q pre-approves %q", rule, command)
			}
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
