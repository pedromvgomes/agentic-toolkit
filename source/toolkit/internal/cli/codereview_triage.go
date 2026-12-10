package cli

import (
	"context"
	"fmt"
	"strings"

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
		"Exit status: 0 the step holds or the command succeeded, 1 the step is\n" +
		"unreliable or the command was refused, 2 a usage error."

	codeReviewTriageRecordSummary = "Check a step's report against git and record it in the ledger"

	codeReviewTriageFindingsUsage = "the pass's review document, holding its findings"
	codeReviewTriageVerdictsUsage = "the Dismissal check's verdicts"
	codeReviewTriageReportUsage   = "the triager's report of the step; required"
)

// newCodeReviewTriageSpec is the triage group: record, and path, begin and
// status, which run their `code-review loop` counterparts.
func newCodeReviewTriageSpec() *spec.Command {
	return &spec.Command{
		Name:        "triage",
		Summary:     codeReviewTriageSummary,
		Description: codeReviewTriageLong,
		Commands: []*spec.Command{
			deprecatedTriageAlias(newCodeReviewLoopPathSpec()), deprecatedTriageAlias(newCodeReviewLoopBeginSpec()),
			newCodeReviewTriageRecordSpec(), deprecatedTriageAlias(newCodeReviewLoopStatusSpec()),
		},
	}
}

// deprecatedTriageAlias is loop's command under triage.
func deprecatedTriageAlias(loop *spec.Command) *spec.Command {
	return deprecatedAlias(loop.Name, "code-review triage "+loop.Name, "code-review loop "+loop.Name, loop)
}

// deprecatedAlias is cmd under name, reached as the command path old, which
// names its replacement new. Skills parse its stdout and act on its exit
// status, so both stay those of cmd; the one line it adds goes to stderr.
func deprecatedAlias(name, old, new string, cmd *spec.Command) *spec.Command {
	alias := *cmd
	alias.Name = name
	alias.Summary = "deprecated: use " + strings.TrimPrefix(new, "code-review ")
	alias.Description = alias.Summary + ".\n\n" + cmd.Description
	run := cmd.Run
	alias.Run = func(ctx context.Context, inv *spec.Invocation) error {
		if _, err := fmt.Fprintf(inv.Env.Stderr, "agtk: %q is deprecated; use %q\n", old, new); err != nil {
			return err
		}
		return run(ctx, inv)
	}
	return &alias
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
