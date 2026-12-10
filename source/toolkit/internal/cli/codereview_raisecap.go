package cli

import (
	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/triagecheck"
)

const (
	codeReviewRaiseCapSummary = "Raise the most passes a review phase may take, in the phase's ledger"
	codeReviewRaiseCapLong    = "Raises the cap stored in the review ledger of the phase: the most triage\n" +
		"passes the phase may take. A phase that stopped capped with its last pass's\n" +
		"fixes unreviewed then reads review, and the loop that reviews it takes\n" +
		"another pass. Raising a cap is the owner's decision: `triage begin` refuses\n" +
		"a --max above the stored cap, and a loop that reaches its cap stops and\n" +
		"reports it.\n" +
		"\n" +
		"The cap is from 1 to 10 and is never lowered: a --max equal to or below\n" +
		"the stored cap changes nothing and says so. A phase with no ledger is\n" +
		"refused; `triage begin --max` sets the cap of a new phase.\n" +
		"\n" +
		"The command is not pre-approved, so it raises a permission prompt.\n" +
		"\n" +
		"Exit status: 0 the cap is raised or already at least --max, 1 the command\n" +
		"was refused, 2 a usage error."

	codeReviewRaiseCapMaxUsage = "the most passes the phase may take, 1 to 10; required"
)

func newCodeReviewRaiseCapSpec() *spec.Command {
	phase := triagePhaseFlag()
	max := spec.IntFlag("max", codeReviewRaiseCapMaxUsage)
	cmd := triageSubcommand("raise-cap", codeReviewRaiseCapSummary, []spec.Flag{phase, max},
		func(inv *spec.Invocation) (triageCall, error) {
			p, err := triageChoice(inv, phase, triagecheck.Phases, "")
			if err != nil {
				return nil, err
			}
			if !max.IsSet(inv) {
				return nil, &flagUsageError{msg: "--max is required"}
			}
			r := triagecheck.RaiseCapOptions{Phase: p, Max: max.Get(inv)}
			return func(o triagecheck.Options) (int, error) { return triagecheck.RaiseCap(o, r) }, nil
		})
	cmd.Description = codeReviewRaiseCapLong
	return cmd
}
