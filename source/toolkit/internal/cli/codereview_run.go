package cli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/spf13/cobra"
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
}

const (
	codeReviewRunSummary = "Run the panel over a change and report what survives"
	codeReviewRunLong    = "Assembles the diff, the repo's convention documents and a detached copy of\n" +
		"the code, runs the panel's reviewers in parallel, puts what they find to a\n" +
		"validator and then to the judge, and prints what survives.\n" +
		"\n" +
		"Without --pr nothing is posted at all. The judge decides what the review\n" +
		"says and agtk transmits it, which is why no model in the run holds a GitHub\n" +
		"credential.\n" +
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
		"After a push, a --pr review reads only what changed since the last head a\n" +
		"review by this installation reached a verdict on, when that head is still an\n" +
		"ancestor and the base has not been merged in since. The panel is sized from\n" +
		"that narrower diff. --full reads the whole change regardless."

	codeReviewRunTimeoutUsage  = "how long one run may take"
	codeReviewRunParallelUsage = "how many runs may be in flight at once; a provider that reports its own limit is held to the lower of the two"
	codeReviewRunDryRunUsage   = "print the assembled prompts and the runs that would be made, and spend nothing"
	codeReviewRunNoPostUsage   = "run the panel and print the request that would post the review, without posting it"
	codeReviewRunForceUsage    = "review a head that already carries a review, instead of stopping"
	codeReviewRunFullUsage     = "with --pr, read the whole change even when an earlier review of this pull request reached a verdict"
	codeReviewRunJSONUsage     = "emit the review as JSON"
	codeReviewRunPRUsage       = "review this open pull request and post the result to it"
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
	return &spec.Command{
		Name:        "run",
		Summary:     codeReviewRunSummary,
		Description: codeReviewRunLong,
		Flags:       append(targets.all(), timeout, parallel, dryRun, noPost, force, full, jsonOut),
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			return codeReviewRun(ctx, invocationEnv(inv), targets.target(inv), runFlags{
				timeout: timeout.Get(inv), maxParallel: parallel.Get(inv), dryRun: dryRun.Get(inv),
				noPost: noPost.Get(inv), force: force.Get(inv), full: full.Get(inv), json: jsonOut.Get(inv),
			})
		},
	}
}

func newCodeReviewRunCmd(env *Env) *cobra.Command {
	var (
		target reviewTarget
		flags  runFlags
	)

	cmd := &cobra.Command{
		Use:   "run",
		Short: codeReviewRunSummary,
		Long:  codeReviewRunLong,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCodeReviewRun(cmd, env, target, flags)
		},
	}
	targetFlags(cmd, &target)
	cmd.Flags().DurationVar(&flags.timeout, "timeout", reviewrun.DefaultTimeout, codeReviewRunTimeoutUsage)
	cmd.Flags().IntVar(&flags.maxParallel, "max-parallel", reviewrun.DefaultParallel, codeReviewRunParallelUsage)
	cmd.Flags().BoolVar(&flags.dryRun, "dry-run", false, codeReviewRunDryRunUsage)
	cmd.Flags().BoolVar(&flags.noPost, "no-post", false, codeReviewRunNoPostUsage)
	cmd.Flags().BoolVar(&flags.force, "force", false, codeReviewRunForceUsage)
	cmd.Flags().BoolVar(&flags.full, "full", false, codeReviewRunFullUsage)
	cmd.Flags().BoolVar(&flags.json, "json", false, codeReviewRunJSONUsage)
	cmd.Flags().IntVar(&target.pr, "pr", 0, codeReviewRunPRUsage)
	return cmd
}

// runCodeReviewRun runs codeReviewRun under a cobra command, which knows which
// flags the command line named.
func runCodeReviewRun(cmd *cobra.Command, env *Env, target reviewTarget, flags runFlags) error {
	target.prNamed = cmd.Flags().Changed("pr")
	target.contextNamed = cmd.Flags().Changed("context")
	return codeReviewRun(cmd.Context(), env, target, flags)
}

func codeReviewRun(ctx context.Context, env *Env, target reviewTarget, flags runFlags) error {
	if namedPullRequest(target) {
		return codeReviewPR(ctx, env, target, flags, clientSeam{})
	}
	// --no-post withholds the post a --pr review would make. Without --pr
	// there is none, and a flag that is silently ignored reads as a flag that
	// was honoured — which on this one means believing a review was withheld.
	if flags.noPost {
		return errors.New("--no-post withholds the review a --pr run would post; without --pr there is nothing to withhold")
	}
	// --force overrides the check that a head already carries a review, and
	// only a pull request carries one. Silently ignoring it would read as a
	// flag that was honoured.
	if flags.force {
		return errors.New("--force reviews a pull request head that already carries a review; without --pr there is no posted review to override")
	}
	// --full widens a pull request re-review back to the whole change. A
	// local review always reads the range it was given.
	if flags.full {
		return errors.New("--full makes a --pr re-review read the whole change; without --pr the range is the one you name")
	}
	root, base, mergeBase, err := resolveTarget(env, target)
	if err != nil {
		return err
	}

	opts := reviewrun.Options{
		Dir:         root,
		Base:        mergeBase,
		BaseLabel:   base,
		Head:        target.head,
		Context:     review.Context(target.context),
		Panel:       target.panel,
		Timeout:     flags.timeout,
		MaxParallel: flags.maxParallel,
	}

	if flags.dryRun {
		opts.Preview = true
		plan, _, _, reviewRoot, err := reviewrun.Prepare(opts)
		if err != nil {
			return err
		}
		defer func() { _ = reviewRoot.Close() }()
		if flags.json {
			return writeJSON(env, planRunJSON(plan))
		}
		reviewrun.RenderPlan(env.Stdout, plan)
		return nil
	}

	scrubDispatchSecrets()
	result, err := reviewrun.Run(ctx, opts)
	if err != nil {
		return err
	}

	if flags.json {
		if err := writeJSON(env, reviewJSON(result)); err != nil {
			return err
		}
	} else {
		reviewrun.Render(env.Stdout, result)
	}

	// A review that could not reach a verdict exits non-zero. Findings never
	// do: what a review found is the review's content, and a severity floor
	// that blocks is a property of approval rather than of running a panel.
	if !result.Available {
		return fmt.Errorf("the review could not reach a verdict: %s", result.Reason)
	}
	return nil
}
