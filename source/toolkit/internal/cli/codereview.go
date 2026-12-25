package cli

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"text/tabwriter"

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
			newCodeReviewPanelsSpec(), newCodeReviewSignalsSpec(), newCodeReviewNotesSpec(), newCodeReviewLoopSpec(),
			newCodeReviewTriageSpec(), newCodeReviewAcceptSpec(), newCodeReviewAskSpec(seam), newCodeReviewAnswersSpec(seam),
		},
	}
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
	// rulesBase is the ref --rules-base named, and rulesBaseNamed says whether
	// the command line named it at all, so an empty value is refused rather
	// than read as the rules of the checkout.
	rulesBase      string
	rulesBaseNamed bool
	// prNamed is set when the command line named --pr, whatever its value, so
	// `--pr 0` is told apart from no --pr.
	prNamed bool
	// contextNamed is set when the command line named --context, so only an
	// explicit contradiction of a pull request's context is refused.
	contextNamed bool
	// prHead and prBranch, when set, are the head commit and head branch the
	// pull request must still be at when the review resolves it. A review that
	// finds it elsewhere is refused before a panel runs or anything is posted,
	// so a push landing after a caller checked the pull request cannot spend a
	// panel on, and post a review of, a commit the caller never meant to review.
	// Empty, the review takes whatever head it resolves.
	prHead, prBranch string
}

const (
	reviewBaseUsage  = "ref the change is measured against (default: the remote's default branch)"
	reviewHeadUsage  = "ref the change ends at (default: the working tree, uncommitted changes included)"
	reviewPanelUsage = "run this panel instead of the one the rules choose"
	reviewJSONUsage  = "emit the decision as JSON"
	reviewPRUsage    = "explain the review this open pull request would get"
	reviewRulesUsage = "for a stacked branch: the ref it lands on, to read the rules where the head left it instead"
)

func reviewContextUsage() string { return "what the review runs against: " + contextNames() }

// targetSpecFlags are the spec handles of the flags changeFlags and
// targetFlags register. panel and pr are nil on a command that takes neither.
type targetSpecFlags struct {
	base, head, context, rulesBase, panel *spec.FlagOf[string]
	pr                                    *spec.FlagOf[int]
}

// newChangeSpecFlags returns the handles of the flags that name a change and
// the context it is reviewed in.
func newChangeSpecFlags() targetSpecFlags {
	return targetSpecFlags{
		base:    spec.StringFlag("base", reviewBaseUsage),
		head:    spec.StringFlag("head", reviewHeadUsage),
		context: spec.StringFlag("context", reviewContextUsage(), spec.Default(string(review.ContextWorktree))),

		rulesBase: spec.StringFlag("rules-base", reviewRulesUsage),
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
	flags := []spec.Flag{f.base, f.head, f.context, f.rulesBase}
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
		rulesBase: f.rulesBase.Get(inv), rulesBaseNamed: f.rulesBase.IsSet(inv),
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

// resolveRulesBase turns --rules-base into the commit the rules are read at,
// the merge base of the named ref and the head, and is empty when the flag was
// not named. A ref that does not resolve fails: rules taken from anywhere else
// would look like any other review.
func resolveRulesBase(root string, target reviewTarget) (string, error) {
	if !target.rulesBaseNamed {
		return "", nil
	}
	if target.rulesBase == "" {
		return "", &flagUsageError{msg: "--rules-base names no ref"}
	}
	rulesBase, err := review.MergeBase(root, target.rulesBase, target.head)
	if err != nil {
		return "", &flagUsageError{msg: fmt.Sprintf("--rules-base %s: anchor it to the head: %v", target.rulesBase, err)}
	}
	return rulesBase, nil
}

// refuseRulesBaseWithPR refuses --rules-base beside --pr, whose rules base is
// read off the pull request's stack.
func refuseRulesBaseWithPR(target reviewTarget) error {
	if !target.rulesBaseNamed {
		return nil
	}
	return &flagUsageError{msg: "--rules-base names where a local change's rules are read; a --pr review takes them from the pull request"}
}

// localManifest is governingManifest for a local change. A rules base is read
// in every context, never the checkout: the caller named it as what the change
// is held to.
func localManifest(root, mergeBase, rulesBase string, ctx review.Context) (*review.Manifest, string, error) {
	if rulesBase != "" {
		return governingManifest(root, rulesBase, review.ContextPR)
	}
	return governingManifest(root, mergeBase, ctx)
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
		"declares, or for one in a stack, those of the branch the stack lands on.\n" +
		"That reads the pull request and fetches its head, so it needs the\n" +
		"App registration `code-review register` writes or, on a machine holding\n" +
		"none, a token that can read the repository, from GH_TOKEN, then\n" +
		"GITHUB_TOKEN, then gh's login for github.com (`gh auth token`);\n" +
		"without --pr nothing is read but this repository.\n" +
		"\n" +
		"Without --pr the manifest is read from the checkout, or from the base in\n" +
		"a context that posts. --rules-base reads it where the head left the named\n" +
		"ref instead, in every context, for a stacked branch whose base is unmerged.\n" +
		"The change profiled is the same either way. It is refused with --pr."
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

func codeReviewExplain(ctx context.Context, env *Env, target reviewTarget, asJSON bool, seam clientSeam) error {
	// Named rather than non-zero: `--pr 0` is a pull request nobody has, and
	// routing it here by its value would explain the working tree instead —
	// silently, and accepting the --base and --head that the pull-request path
	// refuses.
	if namedPullRequest(target) {
		if err := refuseRulesBaseWithPR(target); err != nil {
			return err
		}
		return explainPullRequest(ctx, env, target, asJSON, seam)
	}
	reviewCtx := review.Context(target.context)
	root, base, mergeBase, err := resolveTarget(env, target)
	if err != nil {
		return err
	}

	rulesBase, err := resolveRulesBase(root, target)
	if err != nil {
		return err
	}
	m, label, err := localManifest(root, mergeBase, rulesBase, reviewCtx)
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

	rng := rangeLabel(base, target.head)
	if asJSON {
		out := explainJSON(label, rng, m, profile, sel)
		out.RulesBase = rulesBase
		return writeJSON(env, out)
	}
	return writeExplain(env, false, label, rng, m, profile, sel)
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

	m, label, err := governingManifest(root, t.rulesRef(), review.ContextPR)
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
		out.RulesBase = t.rulesBase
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
		"Panel names belong to the manifest: the built-in default declares default,\n" +
		"default-codex, secured and secured-codex, and a repo that wrote its own may\n" +
		"call them anything. A caller offering a choice of depth reads the names\n" +
		"here rather than knowing them.\n" +
		"\n" +
		"The manifest listed is the one a review in --context would be judged by, so\n" +
		"a PR context lists the panels declared at the base ref. --rules-base lists\n" +
		"those declared where the head left the named ref, in every context, for a\n" +
		"stacked branch whose base is unmerged."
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

func runCodeReviewPanels(env *Env, target reviewTarget, asJSON bool) error {
	ctx := review.Context(target.context)
	root, _, mergeBase, err := resolveTarget(env, target)
	if err != nil {
		return err
	}

	rulesBase, err := resolveRulesBase(root, target)
	if err != nil {
		return err
	}
	m, label, err := localManifest(root, mergeBase, rulesBase, ctx)
	if err != nil {
		return err
	}

	if asJSON {
		out := panelsJSON(label, ctx, m)
		out.RulesBase = rulesBase
		return writeJSON(env, out)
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
