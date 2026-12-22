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
		"check, clean, left, stalled, carried, asked, stopped or rejected is refused, naming which. A\n" +
		"phase with no ledger is review, and its ledger is created with a cap of 5.\n" +
		"\n" +
		"--local reviews before the pull request. Its range comes from the ledger:\n" +
		"the first pass reads the whole branch, and a later one reads from the\n" +
		"pass's review base to the commit it began at, judging origin against the\n" +
		"origin base the first pass recorded. --pr reviews the open pull request\n" +
		"and posts to it, and is refused unless its head branch is the one\n" +
		"checked out, which the ledger is kept for, and its head is HEAD: a local\n" +
		"commit not yet pushed is pushed before the pass reviews. The pass records\n" +
		"the commit the review resolved and read. A head that has moved by the\n" +
		"time the review resolves it is refused before a panel runs: nothing is\n" +
		"posted or recorded and the pass stays open. A push made after that is\n" +
		"reviewed by the next pass, whose push-first check refuses until the\n" +
		"branch has it. When the review is posted through a relay, a push that\n" +
		"lands before the relay posts makes the relay refuse the post: nothing\n" +
		"is recorded, the pass stays open, and a rerun after the push reviews\n" +
		"it again.\n" +
		"\n" +
		"A review that reaches a verdict, or finds the pull request's head already\n" +
		"carrying one, is recorded in the open pass: the head it read, whether it\n" +
		"reached a verdict, its scope and its cost. One that reaches no verdict\n" +
		"records nothing and leaves the pass open, so a rerun continues it and\n" +
		"spends nothing of the cap. A pass that already holds its review is\n" +
		"refused: it is triaged and recorded first. A run on a branch and phase\n" +
		"whose review another run is still running is refused before it reviews.\n" +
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
// and records what the review established in the pass. The phase's review lock
// is held from before the pass is opened until the review is recorded, so a
// second run on the same branch and phase is refused before it spends a panel.
// The ledger itself is not held across the review: OpenReview and RecordReview
// each hold its lock only from their read to their save, and RecordReview reads
// it again, so a write made to it while the review ran is kept.
func loopRun(ctx context.Context, env *Env, a loopRunArgs, seam clientSeam, engine reviewEngine) error {
	phase := loopRunPhase(a)
	o := loopOptions(env)
	lock, code, err := reviewloop.LockReview(o, phase)
	if err != nil {
		return err
	}
	if code != 0 {
		return spec.Coded(code, spec.Reported(errLedgerStatus))
	}
	defer func() { _ = lock.Release() }()
	p, err := openLoopPass(ctx, env, o, a, phase, seam)
	if err != nil {
		return err
	}
	res, err := reviewLoopPass(ctx, env, a, p, phase, seam, engine)
	if err != nil {
		return err
	}
	return recordLoopPass(env, o, phase, p, res)
}

// loopOptions is the ledger's options for a command run in env.
func loopOptions(env *Env) reviewloop.Options {
	return reviewloop.Options{Dir: env.WorkDir, Stdout: env.Stdout, Stderr: env.Stderr}
}

// loopRunPhase is the phase a is asked to review: pr when it names a pull
// request, and local otherwise.
func loopRunPhase(a loopRunArgs) string {
	if a.pr != 0 {
		return "pr"
	}
	return "local"
}

// openLoopPass opens or continues the phase's pass. On the pr phase the pull
// request is checked against the pass's branch and head first.
func openLoopPass(ctx context.Context, env *Env, o reviewloop.Options, a loopRunArgs, phase string, seam clientSeam) (reviewloop.Pass, error) {
	var ready func(branch, head string) error
	if phase == "pr" {
		ready = func(branch, head string) error { return pullRequestOnBranch(ctx, env, a.pr, branch, head, seam) }
	}
	p, code, err := reviewloop.OpenReview(o, phase, ready)
	if err != nil {
		return p, err
	}
	if code != 0 {
		return p, spec.Coded(code, spec.Reported(errLedgerStatus))
	}
	return p, nil
}

// reviewLoopPass runs the review of pass p. A review that reaches no verdict
// leaves the pass open and is an error. The pull request's head, branch and
// state are checked against the pass's by the review itself, before a panel
// runs, so a review that returns here has read the head the pass began at.
func reviewLoopPass(ctx context.Context, env *Env, a loopRunArgs, p reviewloop.Pass, phase string, seam clientSeam, engine reviewEngine) (reviewRunResult, error) {
	target, flags := loopRunTarget(a, p)
	if phase == "local" && p.ReviewBase != "" && !flags.originBaseNamed {
		origin, err := wholeBranchOrigin(env.WorkDir, p.ReviewBase)
		if err != nil {
			return reviewRunResult{}, err
		}
		flags.originBase, flags.originBaseNamed = origin, true
	}
	res, runErr := reviewChange(ctx, env, target, flags, seam, engine)
	if runErr != nil {
		if code, err := ledgerdoc.Finish(env.Stderr, runErr); err == nil && code != 0 {
			return reviewRunResult{}, spec.Coded(code, spec.Reported(errLedgerStatus))
		}
	}
	if runErr != nil || (!res.Available && !res.AlreadyReviewed) {
		fmt.Fprintf(env.Stderr, "agtk: loop run: pass %d of %d, no verdict; the pass stays open\n", p.Number, p.Max)
		if runErr == nil {
			runErr = errNoVerdict
		}
		return reviewRunResult{}, runErr
	}
	return res, nil
}

// wholeBranchOrigin is the origin base of a narrowed local range whose ledger
// holds none. The narrowed range's own merge base would stand in for it and
// code the branch added in earlier passes would be judged preexisting, so the
// whole branch's base anchors it instead. The default branch moves on and may
// be merged into the branch between passes; its merge base with the head would
// then be newer than the narrowed range's base, so the whole branch's base is
// anchored to the pass's review base and stays an ancestor of it.
func wholeBranchOrigin(dir, reviewBase string) (string, error) {
	root, err := review.RepoRoot(dir)
	if err != nil {
		return "", fmt.Errorf("locate the repository: %w", err)
	}
	whole, err := review.DetectBase(root)
	if err != nil {
		return "", fmt.Errorf("the ledger holds no origin base and the branch's own base is not found: %w", err)
	}
	origin, err := review.MergeBase(root, whole, reviewBase)
	if err != nil {
		return "", fmt.Errorf("anchor the whole branch's base to the pass's review base: %w", err)
	}
	return origin, nil
}

// recordLoopPass records res in pass p and says what was recorded.
func recordLoopPass(env *Env, o reviewloop.Options, phase string, p reviewloop.Pass, res reviewRunResult) error {
	code, err := reviewloop.RecordReview(o, phase, p, reviewloop.Reviewed{
		Head: res.HeadSHA, Available: res.Available, AlreadyReviewed: res.AlreadyReviewed,
		CostUSD: res.CostUSD, Scope: res.Scope, Fingerprints: res.Fingerprints, Findings: res.Findings,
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
// recorded. A ledger that holds none leaves the origin base unnamed here, and
// loopRun names the whole branch's base.
func loopRunTarget(a loopRunArgs, p reviewloop.Pass) (reviewTarget, runFlags) {
	target := reviewTarget{context: string(review.ContextWorktree), panel: a.panel}
	flags := runFlags{timeout: reviewrun.DefaultTimeout, maxParallel: reviewrun.DefaultParallel, json: a.json}
	if a.pr != 0 {
		target.pr, target.prNamed = a.pr, true
		target.prHead, target.prBranch = p.Head, p.Branch
		return target, flags
	}
	// The head is always the commit the pass began at, so an untracked file
	// is no part of the review the pass records. The first pass leaves the
	// base empty, which reviews from the default base's merge-base.
	target.head = p.Head
	if p.ReviewBase != "" {
		target.base = p.ReviewBase
		if p.OriginBase != "" {
			flags.originBase, flags.originBaseNamed = p.OriginBase, true
		}
	}
	return target, flags
}

// pullRequestOnBranch refuses a pull request that is not open, whose head
// branch is not branch, or whose head commit is not head, the commit the pass begins or continues
// at. The ledger is kept per branch, so a review of another branch's pull
// request recorded here would be accounted against commits it never read; and
// with local commits not yet pushed, the review would read the pull request's
// older head and the pass could reach clean with those commits unreviewed.
// It reads only what GitHub says of the pull request: the review that follows
// fetches and anchors it.
func pullRequestOnBranch(ctx context.Context, env *Env, number int, branch, head string, seam clientSeam) error {
	root, err := review.RepoRoot(env.WorkDir)
	if err != nil {
		return fmt.Errorf("locate the repository: %w", err)
	}
	pr, err := readPullRequestState(ctx, root, number, seam)
	if err != nil {
		return err
	}
	if pr.State != "open" {
		return ledgerdoc.Refuse("pull request #%d is %s: --pr names an open pull request", number, pr.State)
	}
	if pr.Fork {
		return ledgerdoc.Refuse("pull request #%d comes from a fork, and the review loop runs only on a branch of the repository it is in: "+
			"review it once with `agtk code-review run --pr %d`", number, number)
	}
	if pr.HeadRef != branch {
		return ledgerdoc.Refuse("pull request #%d is on %s, not %s: check out its head branch, which the ledger is kept for",
			number, pr.HeadRef, branch)
	}
	if pr.HeadSHA != head {
		return ledgerdoc.Refuse("push first: pull request #%d's head is %s, the branch is at %s",
			number, ledgerdoc.Prefix(pr.HeadSHA, 12), ledgerdoc.Prefix(head, 12))
	}
	return nil
}
