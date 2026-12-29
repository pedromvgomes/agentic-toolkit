package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
)

const (
	codeReviewLoopSummary = "The review loop: owns the phase's ledger and decides what it does next"
	codeReviewLoopLong    = "Keeps the review loop of a phase. The loop owns the phase's review ledger:\n" +
		"it opens each pass and Dismissal check, holds the pass cap, and decides\n" +
		"from the ledger what the phase does next. `loop run` runs a pass's review\n" +
		"and records it. A triage step is checked and recorded into the ledger by\n" +
		"`code-review triage record`.\n" +
		"\n" +
		"The local phase's ledger is a file of this repository. The pr phase's is on\n" +
		"the branch agtk-state of origin, so every clone reads the same one: a step\n" +
		"stops when it cannot be reached or another machine wrote first, and begin,\n" +
		"run and `triage record` refuse unless HEAD is the branch's head on GitHub.\n" +
		"`path` prints a path in this repository for either phase: the working files\n" +
		"of its steps go beside it.\n" +
		"\n" +
		"`loop raise` lifts a phase's cap, up to ten passes. A person runs it, or an\n" +
		"agent they asked to. The ledger is unauthenticated.\n" +
		"\n" +
		"Exit status: 0 the command succeeded, 1 the command was refused, 2 a usage\n" +
		"error."

	codeReviewLoopPathSummary   = "Print the path the phase's working files go beside, its ledger's on the local phase"
	codeReviewLoopBeginSummary  = "Snapshot HEAD and open a step of the loop; refuses modified tracked files"
	codeReviewLoopStatusSummary = "Print the ledger and what the phase does next"
	codeReviewLoopRaiseSummary  = "Raise a phase's pass cap, on its owner's word"
	codeReviewLoopReportSummary = "Print a markdown account of the phase's ledger, for a pull request comment; writes nothing"

	codeReviewLoopPhaseUsage    = "the review phase: local (before the pull request) or pr (after it); required"
	codeReviewLoopStepUsage     = "the step to open: pass, or check for the Dismissal check (default pass)"
	codeReviewLoopMaxUsage      = "the most passes the phase may take, 1 to 10; sets a new phase's cap, and a phase that has a ledger refuses one above its stored cap (default 5)"
	codeReviewLoopResumeUsage   = "resume the open step HEAD has moved past"
	codeReviewLoopRaiseMaxUsage = "the phase's new cap: above its current one, and at most 10; required"
	codeReviewLoopReportJSON    = "print the report's data as JSON instead of markdown"
)

// errLedgerStatus carries the exit status 1 of a command that was refused or
// whose step was not recorded.
// The loop or the checker has already written its own account to stderr, so
// nothing more is printed for it.
var errLedgerStatus = errors.New("the command was refused or the step was not recorded")

// newCodeReviewLoopSpec is the loop group: path, begin, status, report, raise,
// run.
func newCodeReviewLoopSpec() *spec.Command {
	return &spec.Command{
		Name:        "loop",
		Summary:     codeReviewLoopSummary,
		Description: codeReviewLoopLong,
		Commands: []*spec.Command{
			newCodeReviewLoopPathSpec(), newCodeReviewLoopBeginSpec(),
			newCodeReviewLoopStatusSpec(), newCodeReviewLoopReportSpec(),
			newCodeReviewLoopRaiseSpec(), newCodeReviewLoopRunSpec(),
		},
	}
}

func reviewPhaseFlag() *spec.FlagOf[string] {
	return spec.StringFlag("phase", codeReviewLoopPhaseUsage, spec.Complete(spec.CompleteChoices(reviewloop.Phases...)))
}

// flagChoice reads a flag that takes one of choices. One that is required and
// absent, or that names none of them, is a usage error.
func flagChoice(inv *spec.Invocation, f *spec.FlagOf[string], choices []string, fallback string) (string, error) {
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

// ledgerCall runs one loop or checker command against where it runs and
// writes.
type ledgerCall func(o reviewloop.Options) (int, error)

// ledgerSubcommand is a loop or triage subcommand: bind reads its flags into
// the call it makes, or fails with a usage error before anything runs.
func ledgerSubcommand(name, summary, long string, flags []spec.Flag, bind func(inv *spec.Invocation) (ledgerCall, error)) *spec.Command {
	return &spec.Command{
		Name:        name,
		Summary:     summary,
		Description: summary + ".\n\n" + long,
		Flags:       flags,
		Run: func(_ context.Context, inv *spec.Invocation) error {
			call, err := bind(inv)
			if err != nil {
				return err
			}
			env := invocationEnv(inv)
			status, err := call(reviewloop.Options{Dir: env.WorkDir, Stdout: env.Stdout, Stderr: env.Stderr})
			if err != nil {
				return err
			}
			if status != 0 {
				return spec.Coded(status, spec.Reported(errLedgerStatus))
			}
			return nil
		},
	}
}

func newCodeReviewLoopPathSpec() *spec.Command {
	phase := reviewPhaseFlag()
	return ledgerSubcommand("path", codeReviewLoopPathSummary, codeReviewLoopLong, []spec.Flag{phase},
		func(inv *spec.Invocation) (ledgerCall, error) {
			p, err := flagChoice(inv, phase, reviewloop.Phases, "")
			if err != nil {
				return nil, err
			}
			return func(o reviewloop.Options) (int, error) { return reviewloop.Path(o, p) }, nil
		})
}

func newCodeReviewLoopBeginSpec() *spec.Command {
	phase := reviewPhaseFlag()
	step := spec.StringFlag("step", codeReviewLoopStepUsage, spec.Complete(spec.CompleteChoices(reviewloop.Steps...)))
	max := spec.IntFlag("max", codeReviewLoopMaxUsage, spec.Default(reviewloop.DefaultMax))
	resume := spec.BoolFlag("resume", codeReviewLoopResumeUsage)
	return ledgerSubcommand("begin", codeReviewLoopBeginSummary, codeReviewLoopLong, []spec.Flag{phase, step, max, resume},
		func(inv *spec.Invocation) (ledgerCall, error) {
			p, err := flagChoice(inv, phase, reviewloop.Phases, "")
			if err != nil {
				return nil, err
			}
			s, err := flagChoice(inv, step, reviewloop.Steps, "pass")
			if err != nil {
				return nil, err
			}
			b := reviewloop.BeginOptions{Phase: p, Step: s, Max: max.Get(inv), MaxGiven: max.IsSet(inv), Resume: resume.Get(inv)}
			return func(o reviewloop.Options) (int, error) { return reviewloop.Begin(o, b) }, nil
		})
}

func newCodeReviewLoopStatusSpec() *spec.Command {
	phase := reviewPhaseFlag()
	return ledgerSubcommand("status", codeReviewLoopStatusSummary, codeReviewLoopLong, []spec.Flag{phase},
		func(inv *spec.Invocation) (ledgerCall, error) {
			p, err := flagChoice(inv, phase, reviewloop.Phases, "")
			if err != nil {
				return nil, err
			}
			return func(o reviewloop.Options) (int, error) { return reviewloop.Status(o, p) }, nil
		})
}

func newCodeReviewLoopReportSpec() *spec.Command {
	phase := reviewPhaseFlag()
	jsonOut := spec.BoolFlag("json", codeReviewLoopReportJSON)
	return ledgerSubcommand("report", codeReviewLoopReportSummary, codeReviewLoopLong, []spec.Flag{phase, jsonOut},
		func(inv *spec.Invocation) (ledgerCall, error) {
			p, err := flagChoice(inv, phase, reviewloop.Phases, "")
			if err != nil {
				return nil, err
			}
			r := reviewloop.ReportOptions{Phase: p, JSON: jsonOut.Get(inv)}
			return func(o reviewloop.Options) (int, error) { return reviewloop.Report(o, r) }, nil
		})
}

// newCodeReviewLoopRaiseSpec is raise. Whether a capped loop runs on is its
// owner's call, which the skills hold an agent to; the command asks for no
// terminal, since a cloud session gives its owner none.
func newCodeReviewLoopRaiseSpec() *spec.Command {
	phase := reviewPhaseFlag()
	max := spec.IntFlag("max", codeReviewLoopRaiseMaxUsage)
	return ledgerSubcommand("raise", codeReviewLoopRaiseSummary, codeReviewLoopLong, []spec.Flag{phase, max},
		func(inv *spec.Invocation) (ledgerCall, error) {
			p, err := flagChoice(inv, phase, reviewloop.Phases, "")
			if err != nil {
				return nil, err
			}
			if !max.IsSet(inv) {
				return nil, &flagUsageError{msg: "--max is required"}
			}
			r := reviewloop.RaiseOptions{Phase: p, Max: max.Get(inv)}
			return func(o reviewloop.Options) (int, error) { return reviewloop.Raise(o, r) }, nil
		})
}
