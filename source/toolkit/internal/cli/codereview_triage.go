package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/triagecheck"
)

const (
	codeReviewTriageSummary = "The triage contract's checker: the review ledger and the checks a step must pass"
	codeReviewTriageLong    = "Runs the checker of the triage contract (pr-review-resolver's\n" +
		"references/triage.md): it checks each triage step against git and is the\n" +
		"only writer of the phase's review ledger. It reads git and, for a deferral's\n" +
		"issue, GitHub through gh.\n" +
		"\n" +
		"Exit status: 0 the step holds or the command succeeded, 1 the step is\n" +
		"unreliable or the command was refused, 2 a usage error."

	codeReviewTriagePathSummary   = "Print the phase's ledger path"
	codeReviewTriageBeginSummary  = "Snapshot HEAD and open a triage step; refuses modified tracked files"
	codeReviewTriageRecordSummary = "Check a step's report against git and record it in the ledger"
	codeReviewTriageStatusSummary = "Print the ledger and what the phase does next"

	codeReviewTriagePhaseUsage    = "the review phase: local (before the pull request) or pr (after it); required"
	codeReviewTriageStepUsage     = "the step to open: pass, or check for the Dismissal check (default pass)"
	codeReviewTriageMaxUsage      = "the most passes the phase may take (default 5)"
	codeReviewTriageResumeUsage   = "resume the open step HEAD has moved past"
	codeReviewTriageFindingsUsage = "the pass's review document, holding its findings"
	codeReviewTriageVerdictsUsage = "the Dismissal check's verdicts"
	codeReviewTriageReportUsage   = "the triager's report of the step; required"
)

// errTriageStatus carries a refused or unreliable step's exit status 1. The
// checker has already written its own account to stderr, so nothing more is
// printed for it.
var errTriageStatus = errors.New("the triage step was refused or is unreliable")

// newCodeReviewTriageSpec is the triage group: path, begin, record, status.
func newCodeReviewTriageSpec() *spec.Command {
	return &spec.Command{
		Name:        "triage",
		Summary:     codeReviewTriageSummary,
		Description: codeReviewTriageLong,
		Commands: []*spec.Command{
			newCodeReviewTriagePathSpec(), newCodeReviewTriageBeginSpec(),
			newCodeReviewTriageRecordSpec(), newCodeReviewTriageStatusSpec(),
		},
	}
}

func triagePhaseFlag() *spec.FlagOf[string] {
	return spec.StringFlag("phase", codeReviewTriagePhaseUsage, spec.Complete(spec.CompleteChoices(triagecheck.Phases...)))
}

// triageChoice reads a flag that takes one of choices. One that is required
// and absent, or that names none of them, is a usage error.
func triageChoice(inv *spec.Invocation, f *spec.FlagOf[string], choices []string, fallback string) (string, error) {
	if !f.IsSet(inv) {
		if fallback == "" {
			return "", &flagUsageError{msg: fmt.Sprintf("--%s is required", f.Name())}
		}
		return fallback, nil
	}
	v := f.Get(inv)
	if !slices.Contains(choices, v) {
		return "", &flagUsageError{msg: fmt.Sprintf("--%s: invalid choice: %q (choose from %s)",
			f.Name(), v, strings.Join(choices, ", "))}
	}
	return v, nil
}

func triageSubcommand(name, summary string, flags []spec.Flag, run func(inv *spec.Invocation, o triagecheck.Options) (int, error)) *spec.Command {
	return &spec.Command{
		Name:        name,
		Summary:     summary,
		Description: summary + ".\n\n" + codeReviewTriageLong,
		Flags:       flags,
		Run: func(_ context.Context, inv *spec.Invocation) error {
			env := invocationEnv(inv)
			status, err := run(inv, triagecheck.Options{Dir: env.WorkDir, Stdout: env.Stdout, Stderr: env.Stderr})
			if err != nil {
				return err
			}
			if status != 0 {
				return spec.Coded(status, spec.Reported(errTriageStatus))
			}
			return nil
		},
	}
}

func newCodeReviewTriagePathSpec() *spec.Command {
	phase := triagePhaseFlag()
	return triageSubcommand("path", codeReviewTriagePathSummary, []spec.Flag{phase},
		func(inv *spec.Invocation, o triagecheck.Options) (int, error) {
			p, err := triageChoice(inv, phase, triagecheck.Phases, "")
			if err != nil {
				return 0, err
			}
			return triagecheck.Path(o, p)
		})
}

func newCodeReviewTriageBeginSpec() *spec.Command {
	phase := triagePhaseFlag()
	step := spec.StringFlag("step", codeReviewTriageStepUsage, spec.Complete(spec.CompleteChoices(triagecheck.Steps...)))
	max := spec.IntFlag("max", codeReviewTriageMaxUsage, spec.Default(triagecheck.Cap))
	resume := spec.BoolFlag("resume", codeReviewTriageResumeUsage)
	return triageSubcommand("begin", codeReviewTriageBeginSummary, []spec.Flag{phase, step, max, resume},
		func(inv *spec.Invocation, o triagecheck.Options) (int, error) {
			p, err := triageChoice(inv, phase, triagecheck.Phases, "")
			if err != nil {
				return 0, err
			}
			s, err := triageChoice(inv, step, triagecheck.Steps, "pass")
			if err != nil {
				return 0, err
			}
			return triagecheck.Begin(o, triagecheck.BeginOptions{Phase: p, Step: s, Max: max.Get(inv), Resume: resume.Get(inv)})
		})
}

func newCodeReviewTriageRecordSpec() *spec.Command {
	phase := triagePhaseFlag()
	findings := spec.StringFlag("findings", codeReviewTriageFindingsUsage, spec.Complete(spec.CompleteFiles("json")))
	verdicts := spec.StringFlag("verdicts", codeReviewTriageVerdictsUsage, spec.Complete(spec.CompleteFiles("json")))
	report := spec.StringFlag("report", codeReviewTriageReportUsage, spec.Complete(spec.CompleteFiles("json")))
	return triageSubcommand("record", codeReviewTriageRecordSummary, []spec.Flag{phase, findings, verdicts, report},
		func(inv *spec.Invocation, o triagecheck.Options) (int, error) {
			p, err := triageChoice(inv, phase, triagecheck.Phases, "")
			if err != nil {
				return 0, err
			}
			if !report.IsSet(inv) {
				return 0, &flagUsageError{msg: "--report is required"}
			}
			return triagecheck.Record(o, triagecheck.RecordOptions{Phase: p,
				Findings: findings.Get(inv), Verdicts: verdicts.Get(inv), Report: report.Get(inv)})
		})
}

func newCodeReviewTriageStatusSpec() *spec.Command {
	phase := triagePhaseFlag()
	return triageSubcommand("status", codeReviewTriageStatusSummary, []spec.Flag{phase},
		func(inv *spec.Invocation, o triagecheck.Options) (int, error) {
			p, err := triageChoice(inv, phase, triagecheck.Phases, "")
			if err != nil {
				return 0, err
			}
			return triagecheck.Status(o, p)
		})
}
