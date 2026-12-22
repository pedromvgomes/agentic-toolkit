package cli

import (
	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
	"github.com/pedromvgomes/agentic-toolkit/internal/triagecheck"
)

const (
	codeReviewTriageSummary = "The triage contract's checker: the checks a step must pass before the ledger records it"
	codeReviewTriageLong    = "Runs the checker of the triage contract (pr-review-resolver's\n" +
		"references/triage.md): it checks each triage step against git and records\n" +
		"it in the phase's review ledger, which `code-review loop` owns. It reads git\n" +
		"and, for a deferral's issue and an accepted finding's tracked issue, GitHub\n" +
		"through gh.\n" +
		"\n" +
		"A report that is refused leaves its step open, to be corrected and recorded\n" +
		"again. One that contradicts git or the contract also locks what it validly\n" +
		"judged, and the third such report leaves the phase rejected, for the owner.\n" +
		"\n" +
		"Exit status: 0 the step holds or the command succeeded, 1 the step was not\n" +
		"recorded or the command was refused, 2 a usage error."

	codeReviewTriageRecordSummary = "Check a step's report against git and record it in the ledger"

	codeReviewTriageFindingsUsage = "the pass's review document, holding its findings"
	codeReviewTriageVerdictsUsage = "the Dismissal check's verdicts"
	codeReviewTriageReportUsage   = "the triager's report of the step; required"
)

// newCodeReviewTriageSpec is the triage group: record, the one command that
// checks a step and writes it into the ledger `code-review loop` owns.
func newCodeReviewTriageSpec() *spec.Command {
	return &spec.Command{
		Name:        "triage",
		Summary:     codeReviewTriageSummary,
		Description: codeReviewTriageLong,
		Commands:    []*spec.Command{newCodeReviewTriageRecordSpec()},
	}
}

func newCodeReviewTriageRecordSpec() *spec.Command {
	phase := reviewPhaseFlag()
	findings := spec.StringFlag("findings", codeReviewTriageFindingsUsage, spec.Complete(spec.CompleteFiles("json")))
	verdicts := spec.StringFlag("verdicts", codeReviewTriageVerdictsUsage, spec.Complete(spec.CompleteFiles("json")))
	report := spec.StringFlag("report", codeReviewTriageReportUsage, spec.Complete(spec.CompleteFiles("json")))
	return ledgerSubcommand("record", codeReviewTriageRecordSummary, codeReviewTriageLong, []spec.Flag{phase, findings, verdicts, report},
		func(inv *spec.Invocation) (ledgerCall, error) {
			p, err := flagChoice(inv, phase, reviewloop.Phases, "")
			if err != nil {
				return nil, err
			}
			if !report.IsSet(inv) {
				return nil, &flagUsageError{msg: "--report is required"}
			}
			r := triagecheck.RecordOptions{Phase: p, Findings: findings.Get(inv), Verdicts: verdicts.Get(inv), Report: report.Get(inv)}
			return func(o reviewloop.Options) (int, error) { return triagecheck.Record(o, r) }, nil
		})
}
