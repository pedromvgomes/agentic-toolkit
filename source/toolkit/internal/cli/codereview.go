package cli

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/review"
)

// `explain`, `panels` and `signals` are deliberately model-free: they read a
// manifest, profile a change and decide which panel would run, and none of
// them starts a model. It is checkable — internal/review names the driver in
// one file, which asserts capabilities and constructs nothing.
//
// Model-free is not the same as offline. `explain --pr` reads the pull request
// and fetches its head, because base, head and context are what naming a pull
// request decides, and none of the three is knowable without asking GitHub. So
// bare `explain` is safe on the path of a hook and `explain --pr` is not: it
// needs the App registration or, on a machine holding none, a token in
// GH_TOKEN or GITHUB_TOKEN or gh's login, and it fails without one before a
// panel has run rather than after. Posting and approving take the
// registration, or, on a machine holding none, a relay named by
// AGTK_CODE_REVIEW_RELAY.
//
// `run` is the one subcommand that invokes a model, and it reaches one through
// internal/reviewrun rather than by constructing a driver here.
const (
	codeReviewSummary = "Review a change with a panel of reviewers"
	codeReviewLong    = "Reads " + review.ManifestDir + "/" + review.ManifestFile + ", profiles the change, and\n" +
		"decides which panel would run against it.\n" +
		"\n" +
		"A repo with no manifest is reviewed by the one built into agtk. A repo with\n" +
		"one is using it whole: prompt bodies stay shareable through `builtin:`\n" +
		"references rather than through a merge."
)

// newCodeReviewSpec is the code-review group. It runs nothing itself: bare
// `agtk code-review` prints its help, and a word naming no subcommand is a
// usage error.
func newCodeReviewSpec() *spec.Command {
	seam := clientSeam{}
	return &spec.Command{
		Name:        "code-review",
		Summary:     codeReviewSummary,
		Description: codeReviewLong,
		Commands: []*spec.Command{
			newCodeReviewRunSpec(), newCodeReviewApproveSpec(seam), newCodeReviewPostSpec(seam),
			newCodeReviewInitializeSpec(), newCodeReviewInitSpec(), newCodeReviewExplainSpec(seam),
			newCodeReviewPanelsSpec(), newCodeReviewSignalsSpec(),
		},
	}
}

func newCodeReviewCmd(env *Env) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "code-review",
		Short: codeReviewSummary,
		Long:  codeReviewLong,
		// Cobra rejects an unknown subcommand only at the root: a non-root
		// parent takes it as an argument, prints help and exits 0. An agent
		// told to run a subcommand this binary does not have would read that
		// help as the command's output and report success. NoArgs alone does
		// not close it, because a command with no Run is not Runnable and
		// cobra returns ErrHelp before validating args.
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error { return cmd.Help() },
	}
	cmd.AddCommand(
		newCodeReviewRunCmd(env),
		newCodeReviewApproveCmd(env),
		newCodeReviewPostCmd(env),
		newCodeReviewInitializeCmd(env),
		newCodeReviewInitCmd(env),
		newCodeReviewExplainCmd(env),
		newCodeReviewPanelsCmd(env),
		newCodeReviewSignalsCmd(env),
	)
	return cmd
}

// reviewTarget is what a code-review subcommand was pointed at.
type reviewTarget struct {
	base    string
	head    string
	context string
	panel   string
	// pr names an open pull request, and is zero when the target is local.
	//
	// It stands apart from base, head and context rather than beside them:
	// naming a pull request decides all three, because the change is the one
	// GitHub is holding and the context is the one that posts.
	pr int
	// prNamed is set when the command line named --pr, whatever its value, so
	// `--pr 0` is told apart from no --pr.
	prNamed bool
	// contextNamed is set when the command line named --context, so only an
	// explicit contradiction of a pull request's context is refused.
	contextNamed bool
}

const (
	reviewBaseUsage  = "ref the change is measured against (default: the remote's default branch)"
	reviewHeadUsage  = "ref the change ends at (default: the working tree, uncommitted changes included)"
	reviewPanelUsage = "run this panel instead of the one the rules choose"
	reviewJSONUsage  = "emit the decision as JSON"
	reviewPRUsage    = "explain the review this open pull request would get"
)

func reviewContextUsage() string { return "what the review runs against: " + contextNames() }

// changeFlags registers the flags that name a change and the context it is
// reviewed in, so every subcommand takes the same words for the same things.
func changeFlags(cmd *cobra.Command, target *reviewTarget) {
	cmd.Flags().StringVar(&target.base, "base", "", reviewBaseUsage)
	cmd.Flags().StringVar(&target.head, "head", "", reviewHeadUsage)
	cmd.Flags().StringVar(&target.context, "context", string(review.ContextWorktree), reviewContextUsage())
}

// targetFlags registers the change flags and the panel override, for the
// subcommands that decide which panel runs. `panels` lists them all and takes
// no override.
func targetFlags(cmd *cobra.Command, target *reviewTarget) {
	changeFlags(cmd, target)
	cmd.Flags().StringVar(&target.panel, "panel", "", reviewPanelUsage)
}

// targetSpecFlags are the spec handles of the flags changeFlags and
// targetFlags register. panel and pr are nil on a command that takes neither.
type targetSpecFlags struct {
	base, head, context, panel *spec.FlagOf[string]
	pr                         *spec.FlagOf[int]
}

// newChangeSpecFlags returns the handles of the flags that name a change and
// the context it is reviewed in.
func newChangeSpecFlags() targetSpecFlags {
	return targetSpecFlags{
		base:    spec.StringFlag("base", reviewBaseUsage),
		head:    spec.StringFlag("head", reviewHeadUsage),
		context: spec.StringFlag("context", reviewContextUsage(), spec.Default(string(review.ContextWorktree))),
	}
}

// newTargetSpecFlags returns the handles of the change flags and the panel
// override, plus --pr with the usage of the command that takes it.
func newTargetSpecFlags(prUsage string) targetSpecFlags {
	f := newChangeSpecFlags()
	f.panel = spec.StringFlag("panel", reviewPanelUsage)
	f.pr = spec.IntFlag("pr", prUsage)
	return f
}

func (f targetSpecFlags) all() []spec.Flag {
	flags := []spec.Flag{f.base, f.head, f.context}
	if f.panel != nil {
		flags = append(flags, f.panel)
	}
	if f.pr != nil {
		flags = append(flags, f.pr)
	}
	return flags
}

// target reads what the command line pointed the command at.
func (f targetSpecFlags) target(inv *spec.Invocation) reviewTarget {
	t := reviewTarget{
		base: f.base.Get(inv), head: f.head.Get(inv),
		context: f.context.Get(inv), contextNamed: f.context.IsSet(inv),
	}
	if f.panel != nil {
		t.panel = f.panel.Get(inv)
	}
	if f.pr != nil {
		t.pr, t.prNamed = f.pr.Get(inv), f.pr.IsSet(inv)
	}
	return t
}

// resolveTarget turns a target into the repository root and the merge base the
// change is anchored to.
// base is the ref the caller named or the one detected; mergeBase is where it
// and the head diverged, which is what the change is actually measured from.
// Both are returned because the report names the first and the work uses the
// second.
func resolveTarget(env *Env, target reviewTarget) (root, base, mergeBase string, err error) {
	if !knownContext(review.Context(target.context)) {
		return "", "", "", fmt.Errorf("%q is not a context; use one of %s", target.context, contextNames())
	}
	root, err = review.RepoRoot(env.WorkDir)
	if err != nil {
		return "", "", "", fmt.Errorf("locate the repository: %w", err)
	}
	base = target.base
	if base == "" {
		if base, err = review.DetectBase(root); err != nil {
			return "", "", "", err
		}
	}
	mergeBase, err = review.MergeBase(root, base, target.head)
	if err != nil {
		return "", "", "", fmt.Errorf("anchor the change to %s: %w", base, err)
	}
	return root, base, mergeBase, nil
}

// governingManifest reads the manifest a review in ctx is judged by, and
// returns it with the label that says which one was read.
//
// A context that posts reads its rules from the base ref. Everything on the
// branch under review is written by its author, so a manifest read from the
// working tree would let a change name the reviewers that judge it — the
// closure ADR 0007 makes structural rather than instructed. A local review of
// the working tree is the author reviewing their own change, so it reads what
// they have written.
//
// The label is returned alongside because a repo that believes it wrote a
// manifest and is being reviewed by the built-in one needs to be told: the two
// produce entirely different panels, and nothing else in any output would say
// which was read.
func governingManifest(root, mergeBase string, ctx review.Context) (*review.Manifest, string, error) {
	var (
		m       *review.Manifest
		path    string
		builtin bool
		err     error
	)
	if ctx.Posts() {
		m, path, builtin, err = review.LoadAtRef(root, mergeBase)
	} else {
		m, path, builtin, err = review.Load(root)
	}
	if err != nil {
		return nil, "", err
	}
	label := manifestLabel(path, builtin)
	if err := review.CheckCapabilities(label, m); err != nil {
		return nil, "", err
	}
	return m, label, nil
}

const (
	codeReviewExplainSummary = "Report which panel a review would run, and why"
	codeReviewExplainLong    = "Prints the change's profile, the panel the context defaults to, every\n" +
		"escalation rule that fired, and the panel that resulted.\n" +
		"\n" +
		"Nothing is spent: no model runs and nothing is posted. It is the answer to\n" +
		"\"why is this review deeper than I expected\", available before paying for\n" +
		"the review that would tell you.\n" +
		"\n" +
		"--pr answers it for an open pull request, under the rules its base ref\n" +
		"declares. That reads the pull request and fetches its head, so it needs the\n" +
		"App registration `code-review register` writes or, on a machine holding\n" +
		"none, a token that can read the repository, from GH_TOKEN, then\n" +
		"GITHUB_TOKEN, then gh's login for github.com (`gh auth token`);\n" +
		"without --pr nothing is read but this repository."
)

func newCodeReviewExplainSpec(seam clientSeam) *spec.Command {
	flags := newTargetSpecFlags(reviewPRUsage)
	asJSON := spec.BoolFlag("json", reviewJSONUsage)
	return &spec.Command{
		Name:        "explain",
		Summary:     codeReviewExplainSummary,
		Description: codeReviewExplainLong,
		Flags:       append(flags.all(), asJSON),
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			return codeReviewExplain(ctx, invocationEnv(inv), flags.target(inv), asJSON.Get(inv), seam)
		},
	}
}

func newCodeReviewExplainCmd(env *Env) *cobra.Command {
	var (
		target reviewTarget
		asJSON bool
		seam   clientSeam
	)

	cmd := &cobra.Command{
		Use:   "explain",
		Short: codeReviewExplainSummary,
		Long:  codeReviewExplainLong,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCodeReviewExplain(cmd, env, target, asJSON, seam)
		},
	}
	targetFlags(cmd, &target)
	cmd.Flags().BoolVar(&asJSON, "json", false, reviewJSONUsage)
	cmd.Flags().IntVar(&target.pr, "pr", 0, reviewPRUsage)
	return cmd
}

// runCodeReviewExplain runs codeReviewExplain under a cobra command, which
// knows which flags the command line named.
func runCodeReviewExplain(cmd *cobra.Command, env *Env, target reviewTarget, asJSON bool, seam clientSeam) error {
	target.prNamed = cmd.Flags().Changed("pr")
	target.contextNamed = cmd.Flags().Changed("context")
	return codeReviewExplain(cmd.Context(), env, target, asJSON, seam)
}

func codeReviewExplain(ctx context.Context, env *Env, target reviewTarget, asJSON bool, seam clientSeam) error {
	// Named rather than non-zero: `--pr 0` is a pull request nobody has, and
	// routing it here by its value would explain the working tree instead —
	// silently, and accepting the --base and --head that the pull-request path
	// refuses.
	if namedPullRequest(target) {
		return explainPullRequest(ctx, env, target, asJSON, seam)
	}
	reviewCtx := review.Context(target.context)
	root, base, mergeBase, err := resolveTarget(env, target)
	if err != nil {
		return err
	}

	m, label, err := governingManifest(root, mergeBase, reviewCtx)
	if err != nil {
		return err
	}

	profile, err := review.BuildProfile(review.ProfileOptions{
		Dir:     root,
		Base:    mergeBase,
		Head:    target.head,
		Exclude: m.Exclude,
	})
	if err != nil {
		return err
	}

	sel, err := review.Select(m, reviewCtx, profile, target.panel)
	if err != nil {
		return err
	}

	return writeExplain(env, asJSON, label, rangeLabel(base, target.head), m, profile, sel)
}

// explainPullRequest reports the panel an open pull request would get.
//
// It resolves the pull request exactly as `run --pr` does rather than deriving
// the range from flags, because the point of the subcommand is to answer for
// the review that would actually happen. A base and head worked out any other
// way would explain a different change, and would do it convincingly.
func explainPullRequest(ctx context.Context, env *Env, target reviewTarget, asJSON bool, seam clientSeam) error {
	if err := checkPullRequestFlags(target, target.contextNamed); err != nil {
		return err
	}
	root, err := review.RepoRoot(env.WorkDir)
	if err != nil {
		return fmt.Errorf("locate the repository: %w", err)
	}
	t, err := readPullRequest(ctx, root, target.pr, seam)
	if err != nil {
		return err
	}

	m, label, err := governingManifest(root, t.mergeBase, review.ContextPR)
	if err != nil {
		return err
	}

	// The scope a plain run would choose, so the panel explained is the one
	// that run would get: a re-review is sized from the narrower diff.
	reviews, reviewsErr := t.reader.ReadSubmittedReviews(ctx, t.pr.Number)
	t.scope = chooseScope(root, t, reviews, reviewsErr, false)

	profile, err := review.BuildProfile(review.ProfileOptions{
		Dir:     root,
		Base:    t.diffBase(),
		Head:    t.pr.HeadSHA,
		Exclude: m.Exclude,
	})
	if err != nil {
		return err
	}

	sel, err := review.Select(m, review.ContextPR, profile, target.panel)
	if err != nil {
		return err
	}

	rng := rangeLabel(t.pr.BaseRef, t.pr.HeadSHA)
	if t.scope.since != "" {
		rng = rangeLabel(t.scope.since, t.pr.HeadSHA)
	}
	if asJSON {
		out := explainJSON(label, rng, m, profile, sel)
		out.Scope = scopeRow(t.scope)
		return writeJSON(env, out)
	}
	fmt.Fprintf(env.Stdout, "scope:    %s\n", t.scope.describe())
	return writeExplain(env, false, label, rng, m, profile, sel)
}

// writeExplain reports a selection in whichever form the caller asked for, so
// the two targets answer in one shape.
func writeExplain(env *Env, asJSON bool, label, rng string, m *review.Manifest, profile *review.Profile, sel *review.Selection) error {
	if asJSON {
		return writeJSON(env, explainJSON(label, rng, m, profile, sel))
	}
	fmt.Fprintf(env.Stdout, "manifest: %s\n", label)
	fmt.Fprintf(env.Stdout, "range:    %s\n", rng)
	fmt.Fprint(env.Stdout, sel.Explain(m, profile))
	return nil
}

const (
	codeReviewPanelsSummary = "List the panels the governing manifest declares"
	codeReviewPanelsLong    = "Prints every panel the manifest declares, with what each is for and what it\n" +
		"costs. The names are the ones --panel accepts.\n" +
		"\n" +
		"Panel names belong to the manifest: the built-in default declares quick,\n" +
		"standard and deep, and a repo that wrote its own may call them anything. A\n" +
		"caller offering a choice of depth reads the names here rather than knowing\n" +
		"them.\n" +
		"\n" +
		"The manifest listed is the one a review in --context would be judged by, so\n" +
		"a PR context lists the panels declared at the base ref."
	codeReviewPanelsJSONUsage = "emit the list as JSON"
)

func newCodeReviewPanelsSpec() *spec.Command {
	flags := newChangeSpecFlags()
	asJSON := spec.BoolFlag("json", codeReviewPanelsJSONUsage)
	return &spec.Command{
		Name:        "panels",
		Summary:     codeReviewPanelsSummary,
		Description: codeReviewPanelsLong,
		Flags:       append(flags.all(), asJSON),
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			return runCodeReviewPanels(invocationEnv(inv), flags.target(inv), asJSON.Get(inv))
		},
	}
}

func newCodeReviewPanelsCmd(env *Env) *cobra.Command {
	var (
		target reviewTarget
		asJSON bool
	)

	cmd := &cobra.Command{
		Use:   "panels",
		Short: codeReviewPanelsSummary,
		Long:  codeReviewPanelsLong,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCodeReviewPanels(env, target, asJSON)
		},
	}
	changeFlags(cmd, &target)
	cmd.Flags().BoolVar(&asJSON, "json", false, codeReviewPanelsJSONUsage)
	return cmd
}

func runCodeReviewPanels(env *Env, target reviewTarget, asJSON bool) error {
	ctx := review.Context(target.context)
	root, _, mergeBase, err := resolveTarget(env, target)
	if err != nil {
		return err
	}

	m, label, err := governingManifest(root, mergeBase, ctx)
	if err != nil {
		return err
	}

	if asJSON {
		return writeJSON(env, panelsJSON(label, ctx, m))
	}
	fmt.Fprintf(env.Stdout, "manifest: %s\n", label)
	for _, name := range panelsByDepth(m) {
		fmt.Fprintf(env.Stdout, "\n%s%s", name, review.PanelShape(m, name))
		if contexts := defaultFor(m, name); len(contexts) > 0 {
			fmt.Fprintf(env.Stdout, " — default for %s", strings.Join(contexts, ", "))
		}
		fmt.Fprintln(env.Stdout)
		if desc := m.Panels[name].Description; desc != "" {
			fmt.Fprintf(env.Stdout, "    %s\n", desc)
		}
	}
	return nil
}

// panelsByDepth lists a manifest's panels shallowest first, by name among
// equals. Cost is the order escalations already use, so a listing in that
// order reads as the ladder a rule climbs; declaration order in a YAML map
// carries no meaning.
func panelsByDepth(m *review.Manifest) []string {
	names := make([]string, 0, len(m.Panels))
	for name := range m.Panels {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		ci, cj := m.Panels[names[i]].Cost(), m.Panels[names[j]].Cost()
		if ci != cj {
			return ci < cj
		}
		return names[i] < names[j]
	})
	return names
}

// defaultFor names the contexts that start from this panel, in the order help
// lists them.
func defaultFor(m *review.Manifest, name string) []string {
	out := []string{}
	for _, ctx := range review.Contexts {
		if m.Defaults.Default(ctx) == name {
			out = append(out, string(ctx))
		}
	}
	return out
}

const (
	codeReviewSignalsSummary = "List the signals a change can carry"
	codeReviewSignalsLong    = "The vocabulary is closed and ships with the binary. Detecting a signal is\n" +
		"language knowledge, and language knowledge has to be tested somewhere other\n" +
		"than a consumer's YAML — a repo that wrote its own patterns gets nothing the\n" +
		"day it adds a second language. A repo's own escape hatch is `touches`, which\n" +
		"is honest about being path-only."
)

func newCodeReviewSignalsSpec() *spec.Command {
	return &spec.Command{
		Name:        "signals",
		Summary:     codeReviewSignalsSummary,
		Description: codeReviewSignalsLong,
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			return runCodeReviewSignals(invocationEnv(inv))
		},
	}
}

func newCodeReviewSignalsCmd(env *Env) *cobra.Command {
	return &cobra.Command{
		Use:   "signals",
		Short: codeReviewSignalsSummary,
		Long:  codeReviewSignalsLong,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCodeReviewSignals(env)
		},
	}
}

func runCodeReviewSignals(env *Env) error {
	w := tabwriter.NewWriter(env.Stdout, 0, 0, 2, ' ', 0)
	for _, sig := range review.Signals {
		fmt.Fprintf(w, "%s\t%s\n", sig, sig.Description())
	}
	return w.Flush()
}

// manifestLabel names which manifest was read.
func manifestLabel(path string, builtin bool) string {
	if builtin {
		return "built-in default (this repo declares no " + review.ManifestDir + "/" + review.ManifestFile + ")"
	}
	return path
}

// rangeLabel renders what the change was measured over.
func rangeLabel(base, head string) string {
	if head == "" {
		return base + "...working tree"
	}
	return base + "..." + head
}

func contextNames() string {
	names := make([]string, 0, len(review.Contexts))
	for _, c := range review.Contexts {
		names = append(names, string(c))
	}
	return strings.Join(names, ", ")
}

func knownContext(c review.Context) bool {
	for _, known := range review.Contexts {
		if known == c {
			return true
		}
	}
	return false
}

// namedPullRequest reports whether the caller pointed this command at a pull
// request, by flag or by a target built in code.
func namedPullRequest(target reviewTarget) bool {
	return target.pr != 0 || target.prNamed
}
