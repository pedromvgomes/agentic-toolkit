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
		"issue and an accepted finding's tracked issue, GitHub through gh.\n" +
		"\n" +
		"Exit status: 0 the step holds or the command succeeded, 1 the step is\n" +
		"unreliable or the command was refused, 2 a usage error."

	codeReviewTriagePathSummary   = "Print the phase's ledger path"
	codeReviewTriageBeginSummary  = "Snapshot HEAD and open a triage step; refuses modified tracked files"
	codeReviewTriageRecordSummary = "Check a step's report against git and record it in the ledger"
	codeReviewTriageStatusSummary = "Print the ledger and what the phase does next"

	codeReviewTriagePhaseUsage    = "the review phase: local (before the pull request) or pr (after it); required"
	codeReviewTriageStepUsage     = "the step to open: pass, or check for the Dismissal check (default pass)"
	codeReviewTriageMaxUsage      = "the most passes the phase may take, 1 to 10; sets a new phase's cap, and a phase that has a ledger refuses one above its stored cap (default 5)"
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
			return "", &flagUsageError{msg: fmt.Sprintf("--%s is required", f.Name())} // [lydite:exclude_from_mutation][callers read the choice only when err is nil]
		}
		return fallback, nil
	}
	v := f.Get(inv)
	if !slices.Contains(choices, v) {
		return "", &flagUsageError{msg: fmt.Sprintf("--%s: invalid choice: %q (choose from %s)", // [lydite:exclude_from_mutation][callers read the choice only when err is nil]
			f.Name(), v, strings.Join(choices, ", "))}
	}
	return v, nil
}

// triageCall runs one checker command against where it runs and writes.
type triageCall func(o triagecheck.Options) (int, error)

// triageSubcommand is a triage subcommand: bind reads its flags into the
// checker call it makes, or fails with a usage error before anything runs.
func triageSubcommand(name, summary string, flags []spec.Flag, bind func(inv *spec.Invocation) (triageCall, error)) *spec.Command {
	return &spec.Command{
		Name:        name,
		Summary:     summary,
		Description: summary + ".\n\n" + codeReviewTriageLong,
		Flags:       flags,
		Run: func(_ context.Context, inv *spec.Invocation) error {
			call, err := bind(inv)
			if err != nil {
				return err
			}
			env := invocationEnv(inv)
			status, err := call(triagecheck.Options{Dir: env.WorkDir, Stdout: env.Stdout, Stderr: env.Stderr})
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
		func(inv *spec.Invocation) (triageCall, error) {
			p, err := triageChoice(inv, phase, triagecheck.Phases, "")
			if err != nil {
				return nil, err
			}
			return func(o triagecheck.Options) (int, error) { return triagecheck.Path(o, p) }, nil
		})
}

func newCodeReviewTriageBeginSpec() *spec.Command {
	phase := triagePhaseFlag()
	step := spec.StringFlag("step", codeReviewTriageStepUsage, spec.Complete(spec.CompleteChoices(triagecheck.Steps...)))
	max := spec.IntFlag("max", codeReviewTriageMaxUsage, spec.Default(triagecheck.DefaultMax))
	resume := spec.BoolFlag("resume", codeReviewTriageResumeUsage)
	return triageSubcommand("begin", codeReviewTriageBeginSummary, []spec.Flag{phase, step, max, resume},
		func(inv *spec.Invocation) (triageCall, error) {
			p, err := triageChoice(inv, phase, triagecheck.Phases, "")
			if err != nil {
				return nil, err
			}
			s, err := triageChoice(inv, step, triagecheck.Steps, "pass")
			if err != nil {
				return nil, err
			}
			b := triagecheck.BeginOptions{Phase: p, Step: s, Max: max.Get(inv), MaxGiven: max.IsSet(inv), Resume: resume.Get(inv)}
			return func(o triagecheck.Options) (int, error) { return triagecheck.Begin(o, b) }, nil
		})
}

func newCodeReviewTriageRecordSpec() *spec.Command {
	phase := triagePhaseFlag()
	findings := spec.StringFlag("findings", codeReviewTriageFindingsUsage, spec.Complete(spec.CompleteFiles("json")))
	verdicts := spec.StringFlag("verdicts", codeReviewTriageVerdictsUsage, spec.Complete(spec.CompleteFiles("json")))
	report := spec.StringFlag("report", codeReviewTriageReportUsage, spec.Complete(spec.CompleteFiles("json")))
	return triageSubcommand("record", codeReviewTriageRecordSummary, []spec.Flag{phase, findings, verdicts, report},
		func(inv *spec.Invocation) (triageCall, error) {
			p, err := triageChoice(inv, phase, triagecheck.Phases, "")
			if err != nil {
				return nil, err
			}
			if !report.IsSet(inv) {
				return nil, &flagUsageError{msg: "--report is required"}
			}
			r := triagecheck.RecordOptions{Phase: p, Findings: findings.Get(inv), Verdicts: verdicts.Get(inv), Report: report.Get(inv)}
			return func(o triagecheck.Options) (int, error) { return triagecheck.Record(o, r) }, nil
		})
}

func newCodeReviewTriageStatusSpec() *spec.Command {
	phase := triagePhaseFlag()
	return triageSubcommand("status", codeReviewTriageStatusSummary, []spec.Flag{phase},
		func(inv *spec.Invocation) (triageCall, error) {
			p, err := triageChoice(inv, phase, triagecheck.Phases, "")
			if err != nil {
				return nil, err
			}
			return func(o triagecheck.Options) (int, error) { return triagecheck.Status(o, p) }, nil
		})
}
