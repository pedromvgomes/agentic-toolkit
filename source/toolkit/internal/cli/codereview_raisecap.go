package cli

import "go.vipengele.org/cli/spec"

// newCodeReviewRaiseCapSpec is raise-cap, the name `loop raise` is also
// reached by. Raising a phase's cap is a person's decision, so the alias keeps
// loop raise's terminal guard: it runs only with standard input and output
// both a terminal.
func newCodeReviewRaiseCapSpec() *spec.Command {
	return deprecatedAlias("raise-cap", "code-review raise-cap", "code-review loop raise", newCodeReviewLoopRaiseSpec())
}
