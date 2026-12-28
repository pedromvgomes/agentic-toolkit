package cli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/review"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewrun"
)

// runFlags are the knobs that bound a review rather than name its target.
type runFlags struct {
	timeout     time.Duration
	maxParallel int
	dryRun      bool
	noPost      bool
	force       bool
	full        bool
	json        bool
	// originBase is the ref --origin-base named, and originBaseNamed says
	// whether the command line named it at all.
	originBase      string
	originBaseNamed bool
}

const (
	codeReviewRunSummary = "Run the panel over a change and report what survives"
	codeReviewRunLong    = "Assembles the diff, the repo's review notes and a detached copy of the code,\n" +
		"runs the panel's reviewers in parallel, and prints what survives.\n" +
		"What they find is put to a validator where the panel validates, and then\n" +
		"to the judge where the panel has a judge. A panel with no judge reports\n" +
		"its reviewers' findings, with findings from different runs that make one\n" +
		"claim about one region folded into one.\n" +
		"\n" +
		"Without --pr nothing is posted at all. A model — the judge, or the reviewers\n" +
		"on a panel with none — decides what the review says and agtk transmits it,\n" +
		"which is why no model in the run holds a GitHub credential.\n" +
		"\n" +
		"--pr reviews an open pull request and posts what survives to it as one\n" +
		"review, with event COMMENT. Nothing else is ever posted: approval is a\n" +
		"separate act with its own subcommand, and no code path from here reaches it.\n" +
		"\n" +
		"On a machine holding no App registration at all, the panel still runs here,\n" +
		"reading the pull request with a plain token instead of the App's; a relay\n" +
		"named by AGTK_CODE_REVIEW_RELAY then posts the review this machine already\n" +
		"computed, through a separate, already-registered machine's own `code-review\n" +
		"post`, and this command waits on that run instead. A token's reads never\n" +
		"carry this installation's own verdicts, so this path always reviews the pull\n" +
		"request whole, exactly as --force and --full ask for whether or not either is\n" +
		"passed; --json still refuses to relay, since a relayed run reports only how\n" +
		"the relay's run ended, not the review --json promises.\n" +
		"\n" +
		"--dry-run prints the assembled prompts and the runs that would be made, and\n" +
		"spends nothing. --no-post runs the panel for real and prints the exact\n" +
		"request it would have made instead of making it.\n" +
		"\n" +
		"A head that already carries a review of the same commit is a no-op that says\n" +
		"so and spends nothing; --force reviews it again. Findings the pull request\n" +
		"already carries are withheld either way, so re-running after a push posts\n" +
		"what is new and nothing else.\n" +
		"\n" +
		"Every finding says whether the change introduced its defect or the defect\n" +
		"was already there, judged against the origin base. --origin-base names it,\n" +
		"anchored to the head the way --base is, and must be an ancestor of the base:\n" +
		"a pass that reviews only the latest commits of a branch passes the base of\n" +
		"the whole branch here, so code the branch added earlier is not read as\n" +
		"pre-existing. It defaults to the base. A --pr review judges origin against\n" +
		"the pull request's merge base and refuses the flag.\n" +
		"\n" +
		"The repo's review notes are the Markdown files directly in\n" +
		".agentic-toolkit/code-review/notes/, read at the origin base, with what\n" +
		"they include. A note whose front matter names paths: reaches the review\n" +
		"only when the change since the origin base touches one of them.\n" +
		"\n" +
		"The stacks the entry manifest names at the origin base may carry review\n" +
		"notes too, given to the reviewers before the repo's own, in name order; a\n" +
		"repo note of the same name replaces a stack's. A remote stack is read at\n" +
		"the pin the lockfile at the origin base holds (this machine's lockfile when\n" +
		"the base commits none), from this machine's source cache, never fetched: a\n" +
		"pin or a commit either lacks fails the review. A pin the base's lockfile\n" +
		"lacks, or a lockfile there that does not parse, is repaired at the base\n" +
		"itself; this branch's lockfile is never read. A base pin the cache lacks is\n" +
		"cached by `agtk fetch` on a checkout of the origin base. With no lockfile at\n" +
		"the base, `agtk sync` here supplies what this machine's lockfile lacks.\n" +
		"\n" +
		"--rules-base is for a local review of a stacked branch, whose base is\n" +
		"unmerged work. Without it the manifest is read from the checkout (from the\n" +
		"base in a context that posts), the prompts from the base, and the notes,\n" +
		"the stacks, the lockfile and the repository's documents from the origin\n" +
		"base. With it, all of those are read where the head left the named ref,\n" +
		"and nothing of the checkout's manifest. The diff, a note's paths: and a\n" +
		"finding's origin follow --base and --origin-base either way. A --pr review\n" +
		"refuses it.\n" +
		"\n" +
		"A --pr review above the lowest of a stack compares with the pull request\n" +
		"below and takes its rules from the branch the stack lands on: the manifest,\n" +
		"the prompts and the notes from where the head left that branch, the\n" +
		"repository's documents from its tip.\n" +
		"\n" +
		"After a push, a --pr review reads only what changed since the last head a\n" +
		"review by this installation reached a verdict on, when that head is still an\n" +
		"ancestor and neither the base nor the branch a stack lands on has been\n" +
		"merged in since. The panel is sized from\n" +
		"that narrower diff. --full reads the whole change regardless."

	codeReviewRunTimeoutUsage  = "how long one run may take"
	codeReviewRunParallelUsage = "how many runs may be in flight at once; a provider that reports its own limit is held to the lower of the two"
	codeReviewRunDryRunUsage   = "print the assembled prompts and the runs that would be made, and spend nothing"
	codeReviewRunNoPostUsage   = "run the panel and print the request that would post the review, without posting it"
	codeReviewRunForceUsage    = "review a head that already carries a review, instead of stopping"
	codeReviewRunFullUsage     = "with --pr, read the whole change even when an earlier review of this pull request reached a verdict"
	codeReviewRunJSONUsage     = "emit the review as JSON"
	codeReviewRunPRUsage       = "review this open pull request and post the result to it"
	codeReviewRunOriginUsage   = "ref each finding's origin is judged against, an ancestor of the base (default: the base)"
)

func newCodeReviewRunSpec() *spec.Command {
	targets := newTargetSpecFlags(codeReviewRunPRUsage)
	timeout := spec.DurationFlag("timeout", codeReviewRunTimeoutUsage, spec.Default(reviewrun.DefaultTimeout))
	parallel := spec.IntFlag("max-parallel", codeReviewRunParallelUsage, spec.Default(reviewrun.DefaultParallel))
	dryRun := spec.BoolFlag("dry-run", codeReviewRunDryRunUsage)
	noPost := spec.BoolFlag("no-post", codeReviewRunNoPostUsage)
	force := spec.BoolFlag("force", codeReviewRunForceUsage)
	full := spec.BoolFlag("full", codeReviewRunFullUsage)
	jsonOut := spec.BoolFlag("json", codeReviewRunJSONUsage)
	originBase := spec.StringFlag("origin-base", codeReviewRunOriginUsage)
	return &spec.Command{
		Name:        "run",
		Summary:     codeReviewRunSummary,
		Description: codeReviewRunLong,
		Flags:       append(targets.all(), timeout, parallel, dryRun, noPost, force, full, jsonOut, originBase),
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			return codeReviewRun(ctx, invocationEnv(inv), targets.target(inv), runFlags{
				timeout: timeout.Get(inv), maxParallel: parallel.Get(inv), dryRun: dryRun.Get(inv),
				noPost: noPost.Get(inv), force: force.Get(inv), full: full.Get(inv), json: jsonOut.Get(inv),
				originBase: originBase.Get(inv), originBaseNamed: originBase.IsSet(inv),
			})
		},
	}
}

func codeReviewRun(ctx context.Context, env *Env, target reviewTarget, flags runFlags) error {
	_, err := reviewChange(ctx, env, target, flags, clientSeam{}, reviewrun.Run)
	return err
}

// reviewChange is codeReviewRun with what the run established returned beside
// its error, and with the engine that runs the panel handed in.
func reviewChange(ctx context.Context, env *Env, target reviewTarget, flags runFlags,
	seam clientSeam, engine reviewEngine,
) (reviewRunResult, error) {
	var res reviewRunResult
	if namedPullRequest(target) {
		// A pull request's origin base is its merge base, the base of the
		// whole change whichever range a re-review narrows to, so there is
		// nothing for the flag to choose.
		if flags.originBaseNamed {
			return res, &flagUsageError{msg: "--origin-base names the base of a local change; a --pr review judges origin against the pull request's merge base"}
		}
		if err := refuseRulesBaseWithPR(target); err != nil {
			return res, err
		}
		return reviewPullRequest(ctx, env, target, flags, seam, engine)
	}
	// --no-post withholds the post a --pr review would make. Without --pr
	// there is none, and a flag that is silently ignored reads as a flag that
	// was honoured — which on this one means believing a review was withheld.
	if flags.noPost {
		return res, errors.New("--no-post withholds the review a --pr run would post; without --pr there is nothing to withhold")
	}
	// --force overrides the check that a head already carries a review, and
	// only a pull request carries one. Silently ignoring it would read as a
	// flag that was honoured.
	if flags.force {
		return res, errors.New("--force reviews a pull request head that already carries a review; without --pr there is no posted review to override")
	}
	// --full widens a pull request re-review back to the whole change. A
	// local review always reads the range it was given.
	if flags.full {
		return res, errors.New("--full makes a --pr re-review read the whole change; without --pr the range is the one you name")
	}
	root, base, mergeBase, err := resolveTarget(env, target)
	if err != nil {
		return res, err
	}
	originBase, err := resolveOriginBase(root, flags.originBase, target.head, mergeBase)
	if err != nil {
		return res, err
	}
	rulesBase, err := resolveRulesBase(root, target)
	if err != nil {
		return res, err
	}
	// A working-tree review ends at no commit, so only a named head resolves.
	if target.head != "" {
		if res.HeadSHA, err = commitOf(root, target.head); err != nil {
			return res, err
		}
	}

	notesBase := originBase
	if rulesBase != "" {
		notesBase = rulesBase
	}
	stackNotes, warnings, err := stackNotesAndWarningsAt(root, notesBase, reviewrun.RulesAt(rulesBase))
	if err != nil {
		return res, err
	}
	printStackNoteWarnings(env, warnings)

	opts := reviewrun.Options{
		Dir:         root,
		Base:        mergeBase,
		BaseLabel:   base,
		OriginBase:  originBase,
		RulesBase:   rulesBase,
		Head:        target.head,
		Context:     review.Context(target.context),
		Panel:       target.panel,
		Timeout:     flags.timeout,
		MaxParallel: flags.maxParallel,
		StackNotes:  stackNotes,
		Monitor:     sessionMonitor(ctx, env),
	}
	res.RulesBase = opts.RulesBase

	if flags.dryRun {
		opts.Preview = true
		plan, _, _, reviewRoot, err := reviewrun.Prepare(opts)
		if err != nil {
			return res, err
		}
		defer func() { _ = reviewRoot.Close() }()
		if flags.json {
			return res, writeJSON(env, planRunJSON(plan))
		}
		reviewrun.RenderPlan(env.Stdout, plan)
		return res, nil
	}

	keepTokensForRemotes()
	result, err := engine(ctx, opts)
	if err != nil {
		return res, err
	}
	res.absorb(result)

	if flags.json {
		if err := writeJSON(env, reviewJSON(result)); err != nil {
			return res, err
		}
	} else {
		reviewrun.Render(env.Stdout, result)
	}

	// A review that could not reach a verdict exits non-zero. Findings never
	// do: what a review found is the review's content, and a severity floor
	// that blocks is a property of approval rather than of running a panel.
	if !result.Available {
		return res, fmt.Errorf("the review could not reach a verdict: %s", result.Reason)
	}
	return res, nil
}

// resolveOriginBase turns --origin-base into the commit a finding's origin is
// judged against: the base when the flag names nothing, and otherwise the
// merge base of the named ref and the head, the same anchoring --base gets.
//
// It has to be an ancestor of the base. An origin base past the base would
// call code the diff shows pre-existing, which is what lets a defect the change
// made be deferred as one it only sits beside.
func resolveOriginBase(root, ref, head, mergeBase string) (string, error) {
	if ref == "" {
		return mergeBase, nil
	}
	origin, err := review.MergeBase(root, ref, head)
	if err != nil {
		return "", &flagUsageError{msg: fmt.Sprintf("--origin-base %s: anchor it to the head: %v", ref, err)} // [lydite:exclude_from_mutation][callers read the origin base only when err is nil]
	}
	if !review.IsAncestor(root, origin, mergeBase) {
		return "", &flagUsageError{msg: fmt.Sprintf( // [lydite:exclude_from_mutation][callers read the origin base only when err is nil]
			"--origin-base %s resolves to %s, which is not an ancestor of the base %s; the origin base is the base of the whole change, never newer than the range under review",
			ref, origin, mergeBase)}
	}
	return origin, nil
}
