package cli

import (
	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
	"github.com/pedromvgomes/agentic-toolkit/internal/triagecheck"
)

const (
	codeReviewAcceptSummary = "Record the owner's acceptance of a review finding in the phase's ledger"
	codeReviewAcceptLong    = "Records that the owner of the change accepts a finding and ships it\n" +
		"unfixed: its fingerprint, HEAD and the time, in the review ledger of the\n" +
		"phase. A triage pass's accept decision holds only for a finding accepted\n" +
		"here, so the model that triages a review can name an acceptance and never\n" +
		"make one. It takes no text; the triager's report carries the decision, the\n" +
		"remaining risk and where the fix is tracked.\n" +
		"\n" +
		"Only a RED or AMBER finding is accepted, of either origin; a GREEN remark\n" +
		"is not triaged and a prompt-injection finding is left for a person. An\n" +
		"acceptance stands for the rest of the phase: a later pass that reports the\n" +
		"same risk on the same, unchanged lines needs no second one, whatever\n" +
		"fingerprint the review gave it.\n" +
		"\n" +
		"Accepting a finding already accepted in the open step changes nothing. A\n" +
		"phase with no ledger is refused, and so is one with no pass open: only a\n" +
		"pass reads an acceptance, so run it while the pass that decides the\n" +
		"finding is open, after `agtk code-review loop begin`.\n" +
		"\n" +
		"The command is not pre-approved, so it raises a permission prompt. The prompt\n" +
		"shows only the phase and the fingerprint: compare the fingerprint with the\n" +
		"finding's in the review JSON before approving.\n" +
		"\n" +
		"Exit status: 0 the acceptance is recorded, 1 the command was refused, 2 a\n" +
		"usage error."

	codeReviewAcceptFingerprintUsage = "the fingerprint of the finding to accept; required"
)

func newCodeReviewAcceptSpec() *spec.Command {
	phase := reviewPhaseFlag()
	fingerprint := spec.StringFlag("fingerprint", codeReviewAcceptFingerprintUsage)
	return ledgerSubcommand("accept", codeReviewAcceptSummary, codeReviewAcceptLong, []spec.Flag{phase, fingerprint},
		func(inv *spec.Invocation) (ledgerCall, error) {
			p, err := flagChoice(inv, phase, reviewloop.Phases, "")
			if err != nil {
				return nil, err
			}
			if !fingerprint.IsSet(inv) || fingerprint.Get(inv) == "" {
				return nil, &flagUsageError{msg: "--fingerprint is required"}
			}
			a := triagecheck.AcceptOptions{Phase: p, Fingerprint: fingerprint.Get(inv)}
			return func(o reviewloop.Options) (int, error) { return triagecheck.Accept(o, a) }, nil
		})
}
