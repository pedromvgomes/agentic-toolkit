package cli

import (
	"context"
	"errors"
	"fmt"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
	"github.com/pedromvgomes/agentic-toolkit/internal/review"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewrun"
)

const (
	codeReviewLoopRunSummary = "Review the phase's pass: open it when one is due, run the review, record it"
	codeReviewLoopRunLong    = "Runs the review of a phase's pass and records it in the ledger.\n" +
		"\n" +
		"When a pass is open and holds no review yet, the review runs in it.\n" +
		"Otherwise a pass is opened as `loop begin --step pass` opens one, and\n" +
		"only when the phase is review: a phase that is capped, due a Dismissal\n" +
		"check, clean, left, stalled or unreliable is refused, naming which. A\n" +
		"phase with no ledger is review, and its ledger is created with a cap of 5.\n" +
		"\n" +
		"--local reviews before the pull request. Its range comes from the ledger:\n" +
		"the first pass reads the whole branch, and a later one reads from the\n" +
		"pass's review base to the commit it began at, judging origin against the\n" +
		"origin base the first pass recorded. --pr reviews the open pull request\n" +
		"and posts to it, and is refused unless its head branch is the one\n" +
		"checked out, which the ledger is kept for.\n" +
		"\n" +
		"A review that reaches a verdict, or finds the pull request's head already\n" +
		"carrying one, is recorded in the open pass: the head it read, whether it\n" +
		"reached a verdict, its scope and its cost. One that reaches no verdict\n" +
		"records nothing and leaves the pass open, so a rerun continues it and\n" +
		"spends nothing of the cap. A pass that already holds its review is\n" +
		"refused: it is triaged and recorded first.\n" +
		"\n" +
		"--base, --head, --origin-base, --force, --full, --dry-run and --no-post are\n" +
		"not accepted. The range is the ledger's to choose, and the others review a\n" +
		"head again or do not review at all, which is what the loop exists to stop.\n" +
		"\n" +
		"With --json, standard output carries the review's JSON and nothing else.\n" +
		"Standard error ends with one line naming the pass and what was recorded.\n" +
		"\n" +
		"Exit status: 0 the review was recorded, 1 the review was refused or did\n" +
		"not reach a verdict, 2 a usage error."

	codeReviewLoopRunLocalUsage = "review the local phase: the branch before its pull request"
	codeReviewLoopRunPRUsage    = "review the pr phase: this open pull request, whose head branch is the one checked out"
)

// loopRunArgs are what `loop run` was asked to review.
type loopRunArgs struct {
	// pr is the pull request the pr phase reviews, and zero for the local
	// phase.
	pr    int
	panel string
	json  bool
}

func newCodeReviewLoopRunSpec() *spec.Command {
	local := spec.BoolFlag("local", codeReviewLoopRunLocalUsage)
	pr := spec.IntFlag("pr", codeReviewLoopRunPRUsage)
	panel := spec.StringFlag("panel", reviewPanelUsage)
	jsonOut := spec.BoolFlag("json", codeReviewRunJSONUsage)
	return &spec.Command{
		Name:        "run",
		Summary:     codeReviewLoopRunSummary,
		Description: codeReviewLoopRunSummary + ".\n\n" + codeReviewLoopRunLong,
		Flags:       []spec.Flag{local, pr, panel, jsonOut},
		FlagGroups:  []spec.FlagGroup{{Kind: spec.MutuallyExclusive, Flags: []string{"local", "pr"}}},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			if !local.Get(inv) && !pr.IsSet(inv) {
				return &flagUsageError{msg: "give one of --local or --pr"}
			}
			if pr.IsSet(inv) && pr.Get(inv) < 1 {
				return &flagUsageError{msg: fmt.Sprintf("--pr %d: name an open pull request by its number", pr.Get(inv))}
			}
			a := loopRunArgs{pr: pr.Get(inv), panel: panel.Get(inv), json: jsonOut.Get(inv)}
			return loopRun(ctx, invocationEnv(inv), a, clientSeam{}, reviewrun.Run)
		},
	}
}

// errNoVerdict is a loop run whose review reached no verdict and returned no
// error of its own saying so.
var errNoVerdict = errors.New("the review reached no verdict")

// loopRun opens or continues the phase's pass, runs its review through engine
// and records what the review established in the pass. The ledger is not held
// across the review: RecordReview reads it again, so a write made to it while
// the review ran is kept.
func loopRun(ctx context.Context, env *Env, a loopRunArgs, seam clientSeam, engine reviewEngine) error {
	phase := "local"
	if a.pr != 0 {
		phase = "pr"
	}
	o := reviewloop.Options{Dir: env.WorkDir, Stdout: env.Stdout, Stderr: env.Stderr}
	var ready func(string) error
	if phase == "pr" {
		ready = func(branch string) error { return pullRequestOnBranch(ctx, env, a.pr, branch, seam) }
	}
	p, code, err := reviewloop.OpenReview(o, phase, ready)
	if err != nil {
		return err
	}
	if code != 0 {
		return spec.Coded(code, spec.Reported(errLedgerStatus))
	}

	target, flags := loopRunTarget(a, p)
	res, runErr := reviewChange(ctx, env, target, flags, seam, engine)
	if runErr != nil || (!res.Available && !res.AlreadyReviewed) {
		fmt.Fprintf(env.Stderr, "agtk: loop run: pass %d of %d, no verdict; the pass stays open\n", p.Number, p.Max)
		if runErr == nil {
			runErr = errNoVerdict
		}
		return runErr
	}
	if phase == "pr" && res.HeadRef != p.Branch {
		fmt.Fprintf(env.Stderr, "refused: pull request #%d is on %s, not %s, the branch this ledger is kept for; nothing was recorded\n",
			a.pr, res.HeadRef, p.Branch)
		return spec.Coded(1, spec.Reported(errLedgerStatus))
	}
	head := res.HeadSHA
	if head == "" {
		// A first local pass reviews the working tree, which ends at no
		// commit; the pass began at HEAD with no tracked file modified, so the
		// tree it read is that commit's.
		head = p.Head
	}
	code, err = reviewloop.RecordReview(o, phase, p, reviewloop.Reviewed{
		Head: head, Available: res.Available, AlreadyReviewed: res.AlreadyReviewed,
		CostUSD: res.CostUSD, Scope: res.Scope,
	})
	if err != nil {
		return err
	}
	if code != 0 {
		return spec.Coded(code, spec.Reported(errLedgerStatus))
	}
	what := "review recorded"
	if res.AlreadyReviewed {
		what = "review recorded: the head already carried one"
	}
	fmt.Fprintf(env.Stderr, "agtk: loop run: pass %d of %d, %s\n", p.Number, p.Max, what)
	return nil
}

// loopRunTarget is the review of pass p: the open pull request on the pr
// phase, and on the local phase the range the ledger gives it — the whole
// branch on the first pass, and from the pass's review base to the commit it
// began at on a later one, judged against the origin base the first pass
// recorded.
func loopRunTarget(a loopRunArgs, p reviewloop.Pass) (reviewTarget, runFlags) {
	target := reviewTarget{context: string(review.ContextWorktree), panel: a.panel}
	flags := runFlags{timeout: reviewrun.DefaultTimeout, maxParallel: reviewrun.DefaultParallel, json: a.json}
	if a.pr != 0 {
		target.pr, target.prNamed = a.pr, true
		return target, flags
	}
	if p.ReviewBase != "" {
		target.base, target.head = p.ReviewBase, p.Head
		if p.OriginBase != "" {
			flags.originBase, flags.originBaseNamed = p.OriginBase, true
		}
	}
	return target, flags
}

// pullRequestOnBranch refuses a pull request whose head branch is not branch.
// The ledger is kept per branch, so a review of another branch's pull request
// recorded here would be accounted against commits it never read.
func pullRequestOnBranch(ctx context.Context, env *Env, number int, branch string, seam clientSeam) error {
	root, err := review.RepoRoot(env.WorkDir)
	if err != nil {
		return fmt.Errorf("locate the repository: %w", err)
	}
	t, err := readPullRequest(ctx, root, number, seam)
	if err != nil {
		return err
	}
	if t.pr.HeadRef != branch {
		return ledgerdoc.Refuse("pull request #%d is on %s, not %s: check out its head branch, which the ledger is kept for",
			number, t.pr.HeadRef, branch)
	}
	return nil
}
