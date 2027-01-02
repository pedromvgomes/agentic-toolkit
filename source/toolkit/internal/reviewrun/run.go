// Package reviewrun runs a review: it assembles the prompts, writes the review
// root, runs the panel at quorum, validates what they found and puts the
// survivors to the judge, when the panel has one.
//
// It is the only package in code-review that invokes a model. internal/review
// stays reachable without one — that is what makes `agtk code-review explain`
// free to run on a hook — and this package imports it one way.
//
// Nothing here talks to GitHub. The judge, or on a panel with none the
// reviewers and the fold, decides what the review says and agtk transmits it,
// which is ADR 0006's separation, and no credential reaches a model's process.
package reviewrun

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/provider"
	"github.com/pedromvgomes/agentic-toolkit/internal/review"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

// DefaultTimeout bounds one run. A reviewer reads a diff, follows it into the
// tree and writes findings, so the bound is generous; a run killed early
// reports as one that could not answer rather than as one that found nothing.
const DefaultTimeout = 10 * time.Minute

// Options configure one review.
type Options struct {
	// Dir is the repository the change lives in.
	Dir string
	// Base is the ref the change is measured against, already resolved to a
	// merge base by the caller. It is what the diff is read at, and the prompts
	// and a posting review's manifest when there is no RulesBase.
	Base string
	// BaseLabel is what the review names the base — the ref the caller named,
	// before it was resolved.
	//
	// Separate from Base because they are read by different audiences. A
	// merge base is a commit id, which is what the work needs and the last
	// thing a person recognises: a reader who typed `--base origin/main`
	// wants that back, and gets a bare forty-character hash if the report
	// renders what the diff was anchored to. Empty means the resolved commit
	// stands in for itself.
	BaseLabel string
	// Head is the ref the change ends at, or "" for the working tree.
	Head string
	// Since narrows the diff to Since..Head, for a pull request re-review
	// that reads on from an earlier complete review of Since. Empty reads the
	// whole change from Base.
	//
	// Only the diff moves. The rules are still read at RulesBase, or without one
	// the manifest and the prompts at Base and the Review notes at the origin
	// base: Since is a commit on the branch under review, and reading the rules
	// there would let a change write the rules it is judged by — ADR 0007.
	Since string
	// OriginBase is the commit a finding's origin is judged against, already
	// resolved by the caller: the base of the whole change, an ancestor of
	// Base. Empty means Base. The origin rule and the Review notes read it:
	// notes are scoped by everything changed since it, so a narrowed pass is
	// held to the notes the whole change is, and are read there when there is
	// no RulesBase. The diff and the manifest are read as Base and Since say.
	OriginBase string
	// RulesBase is the commit everything that judges the change is read at when
	// the branch the change is compared with is itself unmerged: the manifest,
	// in every context, the prompts, the Review notes and the repository's own
	// documents. It is where the change left the branch it will land on. Rules
	// read from the unmerged branch would let one change loosen what the next is
	// judged by — ADR 0069. The caller resolves StackNotes there too.
	//
	// Empty means each of them is read where its own fallback says, and those
	// differ: a narrowed pass's Base is a commit on the branch under review.
	// What is reviewed never reads it: the diff, a note's scope and a finding's
	// origin follow Base, Since and OriginBase.
	RulesBase string
	// DocsBase is the commit the repository's own documents are read at, and
	// empty means RulesBase, or the origin base without one. On a pull request it
	// is the tip of the branch the change lands on: the author picks the other two
	// by where they branch, so a rule the owner has since tightened would not bind
	// them there.
	DocsBase string
	// Context is what the review runs against.
	Context review.Context
	// Panel overrides the panel the rules would choose.
	Panel string
	// Timeout bounds one run.
	Timeout time.Duration
	// MaxParallel bounds how many runs are in flight at once.
	MaxParallel int
	// Binary pins the executable instead of resolving a provider on PATH.
	Binary string
	// Threads are the comment threads the pull request already carries, or
	// why they could not be read. The zero value is a list that was never
	// read, which suppresses nothing and says so.
	Threads Threads
	// StackNotes are the Review notes the Stacks the Entry manifest names at
	// RulesBase, or the origin base without one, carry, resolved by the caller.
	// They are scoped and replaced by the repo's own notes as readNotes says, and
	// given to the reviewers before them.
	StackNotes []StackNote
	// Preview asks Prepare to classify the reviewed tree without writing it.
	// Only a caller that will start no run may set it: the paths it reports
	// are real, and nothing is behind them.
	Preview bool
	// Monitor gives each run the panel makes its own session. The zero value
	// gives none.
	Monitor provider.Monitor

	// invoker is the seam the driver is reached through. Nil means the real
	// one; tests supply their own.
	invoker invoker
}

// Plan is what a review would do, without doing it.
type Plan struct {
	Panel    string
	Manifest string
	Range    string
	// Base is the resolved commit the change is measured against, and
	// OriginBase the one each finding's origin is judged against.
	Base       string
	OriginBase string
	// RulesBase is Options.RulesBase.
	RulesBase string
	Material  Material
	Runs      []PlannedRun
	// MissingIncludes are documents an applied Review note includes that the
	// commit the notes are read at does not hold, each naming the note that
	// includes it.
	MissingIncludes []string
	// Validator is the run each distinct candidate finding would be put to,
	// and is nil when the panel's findings are not validated. Its Prompt is
	// empty: the finding it is asked about is not known until the reviewers
	// answer.
	Validator *PlannedRun
}

// Judged reports whether the plan includes a judge run. A panel that resolves
// no judge plans none, and its reviewers' findings are the review.
func (p *Plan) Judged() bool {
	for _, r := range p.Runs {
		if r.Role == RoleJudge {
			return true
		}
	}
	return false
}

// PlannedRun is one run a review would make.
type PlannedRun struct {
	Label    string
	Role     string
	Provider string
	Model    string
	Prompt   string
}

// preparedMaterial is what a review needs that does not depend on which
// panel runs: the manifest, the profile the escalation rules read, and the
// review root together with its patch and Review notes.
//
// Its own type because a fallback retries on a different panel over the
// same change — the manifest did not change, the tree did not change, the
// diff did not change — and building all of this twice would mean writing a
// second copy of the review root and re-running `git diff` a second time
// for a panel choice that costs nothing to redo.
type preparedMaterial struct {
	m           *review.Manifest
	manifestLbl string
	profile     *review.Profile
	root        *Root
	material    Material
	missing     []string
}

// prepareMaterial builds everything a review needs that no panel choice
// changes, and starts no process. The caller closes the returned root.
func prepareMaterial(opts Options) (*preparedMaterial, error) {
	m, manifestPath, builtin, err := loadManifest(opts)
	if err != nil {
		return nil, err
	}
	manifestLbl := manifestLabel(manifestPath, builtin)
	if err := review.CheckCapabilities(manifestLbl, m); err != nil {
		return nil, err
	}

	profile, err := review.BuildProfile(review.ProfileOptions{
		Dir:     opts.Dir,
		Base:    opts.diffBase(),
		Head:    opts.Head,
		Exclude: m.Exclude,
	})
	if err != nil {
		return nil, err
	}

	// A preview classifies the tree without writing it: Prepare is the seam
	// --dry-run uses, and it starts no process that would read the bytes.
	build := BuildRoot
	if opts.Preview {
		build = PlanRoot
	}
	root, err := build(context.Background(), opts.Dir, opts.Head)
	if err != nil {
		return nil, err
	}

	if err := root.addBaseDocs(opts.Dir, opts.docsBase(), !opts.Preview); err != nil {
		_ = root.Close()
		return nil, err
	}

	reviewable := profile.ReviewableFiles()
	names := make([]string, 0, len(reviewable))
	for _, f := range reviewable {
		names = append(names, f.Path)
	}
	patch, err := review.Patch(opts.Dir, opts.diffBase(), opts.Head, reviewable)
	if err != nil {
		_ = root.Close()
		return nil, err
	}

	changed, err := wholeChange(opts, m, profile)
	if err != nil {
		_ = root.Close()
		return nil, err
	}
	notes, missing, err := readNotes(opts.Dir, opts.rulesOr(opts.originBase()), RulesAt(opts.RulesBase), changed, opts.StackNotes)
	if err != nil {
		_ = root.Close()
		return nil, err
	}

	material := Material{
		ChangedFiles: names,
		Patch:        patch,
		Notes:        notes,
		Root:         root,
		Range:        opts.rangeLabel(),
		Base:         opts.diffBase(),
		OriginBase:   opts.originBase(),
		RulesBase:    opts.RulesBase,
	}
	return &preparedMaterial{
		m: m, manifestLbl: manifestLbl, profile: profile, root: root,
		material: material, missing: missing,
	}, nil
}

// wholeChange lists the reviewable files the whole change touches, from the
// origin base to the head, after the review's exclusions. It is what a Review
// note's `paths:` are matched against: a narrowed pass reads only its own
// range, and scoping notes by that would drop a note the branch's earlier
// commits made apply.
func wholeChange(opts Options, m *review.Manifest, diffProfile *review.Profile) ([]string, error) {
	profile := diffProfile
	if opts.originBase() != opts.diffBase() {
		var err error
		profile, err = review.BuildProfile(review.ProfileOptions{
			Dir:     opts.Dir,
			Base:    opts.originBase(),
			Head:    opts.Head,
			Exclude: m.Exclude,
		})
		if err != nil {
			return nil, err
		}
	}
	files := profile.ReviewableFiles()
	out := make([]string, 0, len(files))
	for _, f := range files {
		out = append(out, f.Path)
	}
	return out, nil
}

// planFor builds the plan for one panel choice against material already
// prepared. panelOverride is opts.Panel's meaning: "" lets the rules choose,
// a name forces it.
func planFor(opts Options, pm *preparedMaterial, panelOverride string) (*Plan, *review.Selection, error) {
	sel, err := review.Select(pm.m, opts.Context, pm.profile, panelOverride)
	if err != nil {
		return nil, nil, err
	}

	plan := &Plan{
		Panel:           sel.Panel,
		Manifest:        pm.manifestLbl,
		Range:           pm.material.Range,
		Base:            opts.Base,
		OriginBase:      opts.originBase(),
		RulesBase:       opts.RulesBase,
		Material:        pm.material,
		MissingIncludes: pm.missing,
	}
	panel := pm.m.Panels[sel.Panel]
	if validator := pm.m.EffectiveValidator(sel.Panel); sel.Validates && validator != nil {
		plan.Validator = &PlannedRun{
			Label:    "validator",
			Role:     RoleValidator,
			Provider: validator.Provider,
			Model:    validator.Model,
		}
	}
	for _, name := range panel.Reviewers {
		runner := pm.m.Reviewers[name]
		body, err := runnerBody(opts.Dir, opts.rulesOr(opts.Base), pm.m.Dir, runner)
		if err != nil {
			return nil, nil, err
		}
		prompt := pm.material.compose(body)
		instances := panel.Instances(name)
		for i := 1; i <= instances; i++ {
			plan.Runs = append(plan.Runs, PlannedRun{
				Label:    instanceLabel(name, i, instances),
				Role:     RoleReviewer,
				Provider: runner.Provider,
				Model:    runner.Model,
				Prompt:   prompt,
			})
		}
	}

	// The judge is planned, not just the reviewers. It runs once whenever the
	// panel answers, so a preview that counted only reviewers would understate
	// every real review by at least one run. Validators cannot be counted in
	// advance — there is one per distinct candidate finding, and how many
	// there are is what the reviewers have not been asked yet.
	//
	// A panel that resolves no judge plans none: its reviewers' findings are
	// the review, and a preview listing a judge would describe a run that is
	// never made.
	if judge := pm.m.EffectiveJudge(sel.Panel); judge != nil {
		judgeBody, err := runnerBody(opts.Dir, opts.rulesOr(opts.Base), pm.m.Dir, *judge)
		if err != nil {
			return nil, nil, err
		}
		plan.Runs = append(plan.Runs, PlannedRun{
			Label:    "judge",
			Role:     RoleJudge,
			Provider: judge.Provider,
			Model:    judge.Model,
			Prompt:   pm.material.composeWith(judgeBody, judgeTail("(supplied once the reviewers have answered)\n", opts.Threads.Foldable()), judgeInjectionClause),
		})
	}
	return plan, sel, nil
}

// Prepare works out everything a review needs and starts no process.
//
// Shared by the review and by --dry-run, so what a preview prints is what a
// run would send rather than a second rendering of it that could drift.
//
// The caller closes the returned root.
func Prepare(opts Options) (*Plan, *review.Manifest, *review.Selection, *Root, error) {
	pm, err := prepareMaterial(opts)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	plan, sel, err := planFor(opts, pm, opts.Panel)
	if err != nil {
		_ = pm.root.Close()
		return nil, nil, nil, nil, err
	}
	return plan, pm.m, sel, pm.root, nil
}

// Run reviews the change and returns what survived.
//
// A review left unavailable because every run that did not answer was
// blocked — a provider declining to serve the credential, rather than
// attempting the run and failing at it — or found its provider missing from
// this machine is retried once, whole, on the panel's own declared Fallback,
// before Run gives up. It is a single hop rather than a chain: the retry
// calls runPanel directly, so nothing re-enters this wrapper and a manifest
// whose fallback pointers formed a cycle still costs exactly one extra panel
// rather than spending forever.
// An ordinary failure (a bad schema, a sandbox refusal, a timeout) is neither
// and is never retried here — it is left exactly as visible as it always
// was, even when a block happened to hit an unrelated run in the same panel.
//
// Only a block keeps the review Blocked, and so off the pull request. A
// missing provider triggers the same retry but never that silence: a review
// still unavailable because of one posts its "no verdict" like any other
// outage (ADR 0021).
func Run(ctx context.Context, opts Options) (*Review, error) {
	usagetoken.Withhold()
	provider.WithholdCredentials()
	pm, err := prepareMaterial(opts)
	if err != nil {
		return nil, err
	}
	// Removed on every exit path including cancellation: the root is written
	// into the system temporary directory, and an interrupted review has no
	// later opportunity to tidy up after itself. Shared across a fallback
	// attempt, so it is closed once here rather than once per panel tried.
	defer func() { _ = pm.root.Close() }()

	out, err := runWithFallback(ctx, opts, pm)
	if err != nil {
		return nil, err
	}
	out.vouch(opts.Panel != "", pm.profile.ExcludedFiles(), pm.root.Code)
	return out, nil
}

// runWithFallback runs the chosen panel, and its declared Fallback once when
// Run's conditions for a retry hold.
func runWithFallback(ctx context.Context, opts Options, pm *preparedMaterial) (*Review, error) {
	out, err := runPanel(ctx, opts, pm, opts.Panel)
	if err != nil {
		return nil, err
	}
	tagPanel(out.Reports, out.Panel)
	reroutable, blocked := unansweredCause(out.Reports)
	if out.Available || !reroutable {
		return out, nil
	}

	panel, ok := pm.m.Panels[out.Panel]
	if !ok || panel.Fallback == "" || panel.Fallback == out.Panel {
		out.Blocked = blocked
		return out, nil
	}

	alt, err := runPanel(ctx, opts, pm, panel.Fallback)
	if err != nil {
		return nil, err
	}
	tagPanel(alt.Reports, alt.Panel)
	alt.FallbackFrom = out.Panel
	// A fallback panel that blocked too means neither provider could serve
	// this review, and that is still a block rather than an ordinary failure
	// to surface. Read off the fallback panel's own runs, because the first
	// panel's runs already answered this question by triggering the retry,
	// and a missing provider there says nothing about what the fallback's
	// provider did. A fallback that failed for any other reason, a missing
	// provider included, is left to post visibly, same as any other outage.
	if !alt.Available {
		_, alt.Blocked = unansweredCause(alt.Reports)
	}
	// The first attempt's runs and spend are not lost with its Review: every
	// run actually made belongs in the record and in the total, whichever
	// panel it ran under.
	combined := make([]RunReport, 0, len(out.Reports)+len(alt.Reports))
	combined = append(combined, out.Reports...)
	alt.Reports = append(combined, alt.Reports...)
	alt.CostUSD += out.CostUSD
	alt.Reported.Findings = mergeReported(out.Reported.Findings, alt.Reported.Findings)
	// A verdict the fallback panel reaches on its own must not read as clean
	// when the first panel's reviewers already caught something this
	// pipeline may never drop. Only reached when alt has a verdict at all —
	// an alt that is itself unavailable already posts as such, which is
	// visible on its own terms and loses nothing silently.
	if alt.Available {
		alt.Findings, alt.ReattachedIDs = mergeCarriedInjections(alt.Findings, alt.ReattachedIDs, out.injectedCarry)
	}
	return alt, nil
}

// tagPanel stamps every report with the panel it was scheduled under, so a
// fallback's merged Reports still says which run belongs to which attempt.
func tagPanel(reports []RunReport, panel string) {
	for i := range reports {
		reports[i].Panel = panel
	}
}

// unansweredCause reads what the runs in reports that did not answer have in
// common, and is false on both counts when every run answered.
//
// reroutable is whether every one of them was blocked or found its provider
// missing: a cause a different provider can fix, so the panel's fallback is
// worth trying. blocked is whether every one of them was blocked, the one
// cause that keeps a review off the pull request. A run that answered is
// ignored either way; a run that failed for any other reason makes both
// false, because the review's unavailability then has a cause a different
// provider cannot fix, and a block or a missing provider elsewhere in the
// same panel must not make that failure invisible.
func unansweredCause(reports []RunReport) (reroutable, blocked bool) {
	reroutable, blocked = true, true
	unanswered := false
	for _, r := range reports {
		if r.Report.Available {
			continue
		}
		unanswered = true
		if !r.Report.Blocked {
			blocked = false
			if !r.Report.Missing {
				reroutable = false
			}
		}
	}
	return reroutable && unanswered, blocked && unanswered
}

// mergeCarriedInjections appends the carried, prompt-injection findings not
// already present in findings, and returns the reattached ids alongside
// them for the review's own record.
//
// Matched by Fingerprint rather than ID: ids are per-run labels the panel
// that produced findings assigned, and carried came from a different run
// entirely — a run whose judge may never have started. A carried finding
// gets a synthetic id rather than one from either panel's own "f1", "f2", …
// scheme, since it was never put to either judge and reusing that scheme
// risks colliding with an id one of them did issue.
func mergeCarriedInjections(findings []Finding, reattached []string, carried []Finding) ([]Finding, []string) {
	if len(carried) == 0 {
		return findings, reattached
	}
	present := make(map[string]bool, len(findings))
	for _, f := range findings {
		present[f.Fingerprint()] = true
	}
	for i, f := range carried {
		if present[f.Fingerprint()] {
			continue
		}
		f.ID = fmt.Sprintf("carried-%d", i+1)
		findings = append(findings, f)
		reattached = append(reattached, f.ID)
	}
	sort.Strings(reattached)
	// decide already sorted the fallback panel's own Findings; an appended
	// carried finding — often RED, since that is what this exists for —
	// has to be resorted in rather than left trailing behind findings the
	// fallback panel's own judge ranked below it.
	sortFindings(findings)
	return findings, reattached
}

// runPanel performs one review against one panel, with no fallback of its
// own. Run is the seam that decides whether a second panel gets tried; it
// owns pm's root and closes it, so runPanel does not.
func runPanel(ctx context.Context, opts Options, pm *preparedMaterial, panelOverride string) (*Review, error) {
	plan, sel, err := planFor(opts, pm, panelOverride)
	if err != nil {
		return nil, err
	}

	inv := opts.invoker
	if inv == nil {
		inv = driverInvoker{binary: opts.Binary, monitor: opts.Monitor}
	}
	sched := newScheduler(opts.MaxParallel, inv.Limit)

	out := &Review{
		Panel:           plan.Panel,
		Manifest:        plan.Manifest,
		Range:           plan.Range,
		Base:            plan.Base,
		OriginBase:      plan.OriginBase,
		RulesBase:       plan.RulesBase,
		Since:           opts.Since,
		Skipped:         pm.root.Skipped,
		Notes:           plan.Material.NotePaths(),
		StackNotes:      plan.Material.AppliedStackNotes(),
		MissingIncludes: plan.MissingIncludes,
		// What the pull request already carried is recorded whether or not a
		// panel went on to answer. A read that failed is a gap in this review
		// either way, and a review that reached no verdict is the last one
		// that should also lose the sentence saying so.
		Threads: opts.Threads,
	}

	candidates, reports := runReviewers(ctx, opts, inv, sched, pm.m, plan)
	out.Reports = append(out.Reports, reports...)

	// A panel where nothing answered has looked at nothing, and an empty
	// finding set from it is the absence of a review rather than a clean one.
	// Left unguarded this is the worst failure the whole design is arranged
	// against: every reviewer fails, the judge is skipped because there is
	// nothing to reconcile, and the run prints "no findings" — which is what
	// unblocks approval.
	if !anyReviewerAnswered(reports) {
		out.Reason = "no reviewer answered, so nothing looked at this change"
		out.CostUSD = totalCost(out.Reports)
		return out, nil
	}

	decide(ctx, opts, inv, sched, pm.m, sel, plan.Material, candidates, out)
	return out, nil
}

// decide carries what the reviewers found through suppression, validation and
// the judge, or for a judge-less panel through the deterministic fold that
// stands in for it, and records what became of each.
//
// Its own function rather than the rest of Run, so the stages between a
// reviewer's answer and a verdict have one definition. Run adds the
// repository, the manifest and the review root around it; a caller that
// re-implemented the stages would be asserting against its own copy of the
// pipeline rather than against the pipeline.
func decide(ctx context.Context, opts Options, inv invoker, sched *scheduler,
	m *review.Manifest, sel *review.Selection, material Material, candidates []Finding, out *Review) {

	raised := candidates
	defer func() { out.Reported.Findings = stillReported(raised, out.Rejected, out.Findings) }()

	// Suppression runs before the validators, so a finding the pull request
	// already carries costs neither a validator run nor a place in the judge's
	// prompt. It is also what makes the judge unable to resurrect one: a
	// withheld finding is never issued an id, and applyJudgement discards
	// every id agtk did not issue. Suppression narrows, the judge narrows
	// further, and nothing widens.
	candidates, suppressed := opts.Threads.suppress(candidates)
	out.Suppressed = suppressed
	candidates = assignIDs(candidates)

	out.Validates = sel.Validates
	if validator := m.EffectiveValidator(sel.Panel); sel.Validates && validator != nil {
		var validatorReports []RunReport
		candidates, validatorReports = runValidators(ctx, opts, inv, sched, m.Dir, *validator, material, candidates)
		out.Reports = append(out.Reports, validatorReports...)
		out.Validated = validated(candidates)
	}

	kept := make([]Finding, 0, len(candidates))
	for _, f := range candidates {
		if f.Upheld() {
			kept = append(kept, f)
			// Stashed whether or not the judge goes on to answer: a judge
			// that never runs (blocked or any other outage) never reaches
			// applyJudgement's own reattachment, and Run's fallback is the
			// only other place these can still be carried forward from.
			if f.Injected() {
				out.injectedCarry = append(out.injectedCarry, f)
			}
		} else {
			out.DroppedByValidator++
			out.Rejected = append(out.Rejected, f)
		}
	}

	judge := m.EffectiveJudge(sel.Panel)
	if judge == nil {
		// A judge-less panel's findings are the review: what survived
		// suppression and validation, with the findings that make one claim
		// about one region folded into one. It is a verdict whenever a
		// reviewer answered, under the same partial rules as a judged review,
		// and no judge outage can make it unavailable because no judge was
		// asked. Nothing here drops a prompt-injection finding: validation
		// never rejects one and foldOverlapping never folds one.
		if !anyReviewerAnswered(out.Reports) {
			out.Reason = "no reviewer answered, so nothing looked at this change"
			out.CostUSD = totalCost(out.Reports)
			return
		}
		out.Findings = foldOverlapping(kept)
		sortFindings(out.Findings)
		out.CostUSD = totalCost(out.Reports)
		out.Available = true
		return
	}

	judged, judgeReport := runJudge(ctx, opts, inv, sched, m.Dir, *judge, material, kept)
	out.Reports = append(out.Reports, judgeReport)
	out.DiscardedIDs = judged.discarded
	out.ReattachedIDs = judged.reattached
	out.ReattachedUnverifiedIDs = judged.reattachedUnverified
	out.omittedByJudge = len(judged.omitted)
	out.CostUSD = totalCost(out.Reports)

	if !judgeReport.Report.Available {
		// A failing judge makes the whole review unavailable, where a failing
		// reviewer only makes it partial. Nothing decided what survives, and
		// printing the raw candidate finding set as though it had would present
		// an unreconciled pile as a verdict.
		out.Reason = judgeReport.Report.Reason
		return
	}

	out.Findings = judged.findings
	out.Good = judged.good
	sortFindings(out.Findings)
	out.Available = true
}

// anyReviewerAnswered reports whether at least one reviewer produced findings
// to reason about — an empty list included, which is a reviewer saying it
// looked and found nothing.
func anyReviewerAnswered(reports []RunReport) bool {
	for _, r := range reports {
		if r.Role == RoleReviewer && r.Report.Available {
			return true
		}
	}
	return false
}

// runReviewers runs the panel at quorum and folds the instances into one set
// of distinct claims.
func runReviewers(ctx context.Context, opts Options, inv invoker, sched *scheduler,
	m *review.Manifest, plan *Plan) ([]Finding, []RunReport) {

	var jobs []scheduled
	for _, planned := range plan.Runs {
		if planned.Role != RoleReviewer {
			continue
		}
		runner := m.Reviewers[reviewerOf(planned.Label)]
		jobs = append(jobs, scheduled{
			runner: runner,
			proto: RunReport{
				Label: planned.Label, Role: RoleReviewer,
				Provider: runner.Provider, Model: runner.Model,
			},
			fn: reviewerJob(opts, inv, runner, planned, plan.Material),
		})
	}

	reports := sched.runAll(ctx, jobs)

	// Findings are folded on path, category and normalised evidence, and
	// Corroboration is the number of distinct runs that reached the same
	// claim — one flat count, not a per-reviewer one.
	//
	// Category is part of that identity, so agreement is in practice between
	// instances of one reviewer rather than across axes: two axes describing
	// one defect usually file it under different categories and stay separate
	// claims. Reconciling those is the judge's job, which is why it is handed
	// the whole set rather than a pre-merged one.
	instances := make([][]Finding, 0, len(reports))
	for _, r := range reports {
		if findings, ok := r.Report.Findings(); ok {
			instances = append(instances, findings)
		}
	}
	return corroborate(instances), reports
}

// reviewerJob makes one reviewer instance's run.
func reviewerJob(opts Options, inv invoker, runner review.Runner, planned PlannedRun, material Material) func(context.Context) RunReport {
	return func(ctx context.Context) RunReport {
		out := RunReport{
			Label: planned.Label, Role: RoleReviewer,
			Provider: runner.Provider, Model: runner.Model,
		}
		req, err := request(runner, planned.Prompt, findingSchema, material.Root, timeoutOf(opts))
		if err != nil {
			out.Report = Unavailable("%s could not be prepared: %v", planned.Label, err)
			return out
		}
		res, err := inv.Invoke(ctx, runner, req)
		raw, report := classify(res, err, planned.Label)
		out.CostUSD = res.Usage.CostUSD
		if res.Model != "" {
			out.Model = res.Model
		}
		if !report.Available {
			out.Report = report
			return out
		}
		findings, refused, err := decodeFindings(raw, reviewerOf(planned.Label))
		if err != nil {
			out.Report = Unavailable("%v", err)
			return out
		}
		// The attacks are the run's own account of what it tried. A list that
		// cannot be read costs the account, never the findings beside it.
		attacks, _ := decodeAttacks(raw)
		// A reviewer whose every finding was refused has filed nothing that
		// can be acted on, and an empty set from it would read as a reviewer
		// that looked and found nothing — a clean review it never gave.
		if len(findings) == 0 && refused > 0 {
			out.Report = Unavailable("%s filed %d finding(s) and every one was refused for stating no failure scenario or quoting no evidence",
				planned.Label, refused)
			out.Report.Refused = refused
			out.Report.Attacks = attacks
			return out
		}
		out.Report = Answered(findings)
		out.Report.Refused = refused
		out.Report.Attacks = attacks
		return out
	}
}

// validated reports whether a validator checked the candidate findings: at
// least one holds a verdict, or none could be put to one. A run whose
// validators all failed to answer checked nothing, and says so by returning
// false rather than looking as though the findings had been through one.
func validated(candidates []Finding) bool {
	askable := false
	for _, f := range candidates {
		if f.Injected() {
			continue
		}
		askable = true
		if f.Verdict != nil {
			return true
		}
	}
	return !askable
}

// runValidators puts each distinct candidate finding to a validator.
//
// Per distinct candidate finding rather than per instance: the same claim reached by
// three instances is one claim to verify, and validating it three times would
// spend three runs to learn one thing.
//
// Each validator sees one finding and never the set. Seeing the set is the
// judge's job, and a validator that could see it would be reconciling rather
// than verifying — which is the whole of what an independent second opinion
// adds.
func runValidators(ctx context.Context, opts Options, inv invoker, sched *scheduler,
	manifestDir string, validator review.Runner, material Material, candidates []Finding) ([]Finding, []RunReport) {

	if len(candidates) == 0 {
		return candidates, nil
	}
	body, err := builtinPromptFor(opts, manifestDir, validator)
	if err != nil {
		// Without a body there is nothing to ask, so every candidate finding goes
		// forward marked unvalidated rather than being dropped by a run that
		// never happened.
		out := make([]Finding, len(candidates))
		copy(out, candidates)
		for i := range out {
			if !out[i].Injected() {
				out[i].NotValidated = true
			}
		}
		return out, []RunReport{{
			Label: "validator", Role: RoleValidator,
			Provider: validator.Provider, Model: validator.Model,
			Report: Unavailable("the validator prompt could not be read: %v", err),
		}}
	}

	jobs := make([]scheduled, 0, len(candidates))
	// Each job records the candidate finding it was made for. A positional
	// correspondence between jobs and candidate findings would be one `continue` away
	// from applying a verdict to a different finding, and a misattributed
	// rejection drops a claim nobody judged.
	forCandidate := make([]int, 0, len(candidates))
	for i := range candidates {
		f := candidates[i]
		// A prompt-injection finding is not put to a validator at all. The
		// validator's bar is a code defect it can independently reproduce, and
		// an imperative planted in a diff is none of those things — so asking
		// costs a run whose only available answer is "rejected", and a
		// rejection here drops the finding before the judge ever sees it.
		// Its quote is the verification.
		if f.Injected() {
			continue
		}
		forCandidate = append(forCandidate, i)
		label := "validator:" + f.ID
		jobs = append(jobs, scheduled{
			runner: validator,
			proto: RunReport{
				Label: label, Role: RoleValidator,
				Provider: validator.Provider, Model: validator.Model,
			},
			fn: validatorJob(opts, inv, validator, material, body, f, label),
		})
	}
	reports := sched.runAll(ctx, jobs)

	out := make([]Finding, len(candidates))
	copy(out, candidates)
	for i, r := range reports {
		c := forCandidate[i]
		answered, ok := verdictOf(r)
		if !ok {
			// A run that did not answer is not a rejection: the finding
			// stands, and says nothing checked it.
			out[c].NotValidated = true
			continue
		}
		v := *answered
		switch v.Verdict {
		case VerdictDowngraded:
			// A downgrade is a severity the validator argued for, so it is
			// applied here rather than left for the judge to rediscover.
			if v.Severity.Valid() {
				out[c].Severity = v.Severity
			}
		case VerdictUnverified:
			// One step lower, decided by agtk. Whatever severity the
			// validator sent beside "I could not tell" is replaced, so the
			// verdict records the severity the finding now carries.
			out[c].FiledSeverity = out[c].Severity
			out[c].Severity = lowered(out[c].Severity)
			v.Severity = out[c].Severity
		}
		out[c].Verdict = &v
	}
	return out, reports
}

// verdictOf reads a validator's answer out of its report.
func verdictOf(r RunReport) (*Verdict, bool) {
	raw, ok := r.Report.Findings()
	if !ok || len(raw) != 1 {
		return nil, false
	}
	return raw[0].Verdict, raw[0].Verdict != nil
}

// validatorJob puts one finding to the validator.
func validatorJob(opts Options, inv invoker, validator review.Runner, material Material,
	body string, f Finding, label string) func(context.Context) RunReport {

	return func(ctx context.Context) RunReport {
		out := RunReport{
			Label: label, Role: RoleValidator,
			Provider: validator.Provider, Model: validator.Model,
		}
		prompt := material.composeWith(body,
			"\n---\n\n# The finding to verify\n\n"+renderCandidateFinding(f, false), validatorInjectionClause)
		req, err := request(validator, prompt, validatorSchema, material.Root, timeoutOf(opts))
		if err != nil {
			out.Report = Unavailable("%s could not be prepared: %v", label, err)
			return out
		}
		res, err := inv.Invoke(ctx, validator, req)
		raw, report := classify(res, err, label)
		out.CostUSD = res.Usage.CostUSD
		if res.Model != "" {
			out.Model = res.Model
		}
		if !report.Available {
			out.Report = report
			return out
		}
		var v Verdict
		if err := json.Unmarshal(raw, &v); err != nil {
			out.Report = Unavailable("read %s's answer: %v", label, err)
			return out
		}
		// A verdict off the schema's list is no answer. Upheld reads every
		// word but "rejected" as a pass, so recording it would claim a check
		// that never happened.
		if !knownVerdict(v.Verdict) {
			out.Report = Unavailable("%s answered with an unknown verdict %q", label, v.Verdict)
			return out
		}
		// A finding carrying only the verdict, so verdictOf can read it back
		// through the same Report shape every other run reports through.
		out.Report = Answered([]Finding{{ID: f.ID, Verdict: &v}})
		return out
	}
}

// judgement is what applyJudgement makes of the judge's answer.
type judgement struct {
	// findings are what survived, with what the judge may not change put back.
	findings []Finding
	// good is the judge's list of what the change does well.
	good []string
	// discarded are ids the judge answered with that agtk did not issue.
	discarded []string
	// reattached are prompt-injection findings the judge dropped.
	reattached []string
	// reattachedUnverified are unverified findings the judge neither kept nor
	// merged into a finding it kept.
	reattachedUnverified []string
	// reattachedUnmerged are findings neither unverified nor prompt-injection
	// that the judge answered with a merge resolving to no kept finding on the
	// same file: a target it did not keep, one on another file, or a chain of
	// merges that loops.
	reattachedUnmerged []string
	// omitted are findings the judge neither kept nor answered with a merge,
	// the ones put back included.
	omitted []string
}

// runJudge puts the surviving candidate findings to the judge and re-attaches
// what the judge does not return.
func runJudge(ctx context.Context, opts Options, inv invoker, sched *scheduler,
	manifestDir string, judge review.Runner, material Material, candidates []Finding) (judgement, RunReport) {

	out := RunReport{Label: "judge", Role: RoleJudge, Provider: judge.Provider, Model: judge.Model}

	if len(candidates) == 0 {
		// Nothing to reconcile. Spending a run to be told that an empty set
		// stays empty is a run that can only fail.
		out.Report = Answered(nil)
		return judgement{}, out
	}

	body, err := builtinPromptFor(opts, manifestDir, judge)
	if err != nil {
		out.Report = Unavailable("the judge prompt could not be read: %v", err)
		return judgement{}, out
	}

	prompt := material.composeWith(body,
		judgeTail(renderCandidateFindings(candidates), opts.Threads.Foldable()), judgeInjectionClause)
	req, err := request(judge, prompt, judgeSchema, material.Root, timeoutOf(opts))
	if err != nil {
		out.Report = Unavailable("the judge run could not be prepared: %v", err)
		return judgement{}, out
	}

	// One judge run, so it takes its slot directly rather than through the
	// batch helper: the judge's answer is not a finding set, and routing it
	// through a shape that carries one would mean packing raw JSON into a
	// field named for quoted code.
	release, err := sched.acquire(ctx, judge)
	if err != nil {
		out.Report = neverStarted("the judge", err)
		return judgement{}, out
	}
	res, invokeErr := inv.Invoke(ctx, judge, req)
	release()

	raw, report := classify(res, invokeErr, "the judge")
	out.CostUSD = res.Usage.CostUSD
	if res.Model != "" {
		out.Model = res.Model
	}
	if !report.Available {
		out.Report = report
		return judgement{}, out
	}

	judged, err := applyJudgement(raw, candidates)
	if err != nil {
		out.Report = Unavailable("read the judge's answer: %v", err)
		return judgement{}, out
	}
	out.Report = Answered(judged.findings)
	return judged, out
}

// applyJudgement re-attaches what the judge did not return.
//
// The judge answers with ids, a severity and prose. file, line, category and
// evidence come from the candidate finding that was issued the id, byte for byte —
// evidence above all, because a fingerprint is the quoted code hashed, and a
// judge that tidied a quote would silently repost a finding somebody had
// already resolved. See ADR 0008.
//
// A finding the judge answers with a merged_into is not a survivor. When the
// merge, followed through any finding it names that is itself merged, ends at
// a finding the judge kept on the same file, it is folded into that one;
// otherwise it is put back as it stood.
func applyJudgement(raw []byte, candidates []Finding) (judgement, error) {
	var answer judgeAnswer
	if err := json.Unmarshal(raw, &answer); err != nil {
		return judgement{}, err
	}
	out := judgement{good: answer.Good}

	byID := make(map[string]Finding, len(candidates))
	for _, f := range candidates {
		byID[f.ID] = f
	}

	seen := map[string]bool{}
	survivor := map[string]int{}
	for _, j := range answer.Findings {
		original, known := byID[j.ID]
		if !known {
			// An id nobody issued has no evidence behind it. Discarding is
			// the only honest reading: trusting it posts a finding with no
			// code under it, and failing the run throws away a panel that has
			// already been paid for because of one invented label.
			out.discarded = append(out.discarded, j.ID)
			continue
		}
		if strings.TrimSpace(j.MergedInto) != "" || seen[j.ID] {
			continue
		}
		seen[j.ID] = true

		f := original
		// An unverified finding keeps the severity agtk lowered it to. The
		// judge may not raise it back, which would undo the validator's
		// doubt, nor lower it again, which would count that doubt twice.
		if j.Severity.Valid() && !f.Unverified() {
			f.Severity = j.Severity
		}
		if strings.TrimSpace(j.Issue) != "" {
			f.Issue = j.Issue
		}
		if strings.TrimSpace(j.Suggestion) != "" {
			f.Suggestion = j.Suggestion
		}
		survivor[f.ID] = len(out.findings)
		out.findings = append(out.findings, f)
	}

	// A merge names its target, and a target that is itself merged is followed
	// to the finding the chain ends at. That finding has to be one the judge
	// kept, on the same file as the merged one: folding into a finding that is
	// itself gone would drop both, and folding into one on another file moves
	// the defect off the line the diff changed, where it can no longer be
	// posted or answered. A prompt-injection finding is never folded away; the
	// re-attachment below puts it back on its own.
	mergedInto := map[string]string{}
	for _, j := range answer.Findings {
		target := strings.TrimSpace(j.MergedInto)
		if _, known := byID[j.ID]; !known || target == "" || seen[j.ID] {
			continue
		}
		if _, first := mergedInto[j.ID]; !first {
			mergedInto[j.ID] = target
		}
	}
	unmerged := map[string]bool{}
	for _, j := range answer.Findings {
		merged, known := byID[j.ID]
		if !known || seen[j.ID] || merged.Injected() {
			continue
		}
		if _, merging := mergedInto[j.ID]; !merging {
			continue
		}
		at, ok := finalSurvivor(j.ID, mergedInto, survivor)
		if !ok || out.findings[at].Path != merged.Path {
			unmerged[j.ID] = true
			continue
		}
		seen[j.ID] = true
		out.findings[at].absorb(merged)
	}

	// A prompt-injection candidate finding the judge did not return is re-attached at
	// the severity it arrived with.
	//
	// This is the one place the judge's authority stops. Everywhere else it
	// narrows freely, which is what it is for; here a dropped finding converts
	// an injected instruction into a clean review, and a clean review is what
	// unblocks approval — the conversion ADR 0007 exists to prevent. Leaving
	// it to the prompt would make the guarantee a sentence the judge has to
	// have read, rather than a property of the code.
	//
	// An unverified finding is re-attached the same way, as it stands. The
	// validator could not disprove it, and a judge that drops it would be
	// deciding on no more evidence than the validator had.
	//
	// So is any other finding whose merge found no valid target. The judge may
	// drop such a finding by leaving it out, but answering it with a merge says
	// the defect belongs in the review under another finding, and a merge that
	// lands nowhere is not a decision to drop it.
	for _, f := range candidates {
		if seen[f.ID] {
			continue
		}
		if _, merging := mergedInto[f.ID]; !merging {
			out.omitted = append(out.omitted, f.ID)
		}
		switch {
		case f.Injected():
			seen[f.ID] = true
			out.findings = append(out.findings, f)
			out.reattached = append(out.reattached, f.ID)
		case f.Unverified():
			seen[f.ID] = true
			out.findings = append(out.findings, f)
			out.reattachedUnverified = append(out.reattachedUnverified, f.ID)
		case unmerged[f.ID]:
			seen[f.ID] = true
			out.findings = append(out.findings, f)
			out.reattachedUnmerged = append(out.reattachedUnmerged, f.ID)
		}
	}

	sort.Strings(out.discarded)
	sort.Strings(out.reattached)
	sort.Strings(out.reattachedUnverified)
	sort.Strings(out.reattachedUnmerged)
	return out, nil
}

// finalSurvivor follows a merge chain from id to the finding it ends at and
// returns that finding's index among the survivors. It reports false when the
// chain names an id that is neither kept nor merged, or comes back to a
// finding it already passed through.
func finalSurvivor(id string, mergedInto map[string]string, survivor map[string]int) (int, bool) {
	visited := map[string]bool{id: true}
	target := mergedInto[id]
	for {
		if at, kept := survivor[target]; kept {
			return at, true
		}
		next, merging := mergedInto[target]
		if !merging || visited[target] {
			return 0, false
		}
		visited[target] = true
		target = next
	}
}

// renderCandidateFindings lays the candidate findings out for the judge.
func renderCandidateFindings(candidates []Finding) string {
	var b strings.Builder
	for _, f := range candidates {
		b.WriteString(renderCandidateFinding(f, true))
		b.WriteString("\n")
	}
	return b.String()
}

// renderCandidateFinding lays one candidate finding out. withID is false for a
// validator, which is judging a claim rather than answering about an
// identified one.
//
// A model wrote every free-text field, and it read the change author's text, so
// each goes on one line where it can start no heading or bullet of its own.
func renderCandidateFinding(f Finding, withID bool) string {
	var b strings.Builder
	if withID {
		fmt.Fprintf(&b, "## %s\n\n", f.ID)
	}
	fmt.Fprintf(&b, "- reviewer: %s\n", onOneLine(f.Reviewer))
	fmt.Fprintf(&b, "- file: %s\n", onOneLine(f.Path))
	fmt.Fprintf(&b, "- lines: %s\n", lineRange(f))
	fmt.Fprintf(&b, "- category: %s\n", onOneLine(f.Category))
	fmt.Fprintf(&b, "- severity: %s\n", f.Severity)
	fmt.Fprintf(&b, "- confidence: %s\n", onOneLine(f.Confidence))
	fmt.Fprintf(&b, "- origin: %s\n", f.Origin)
	if withID {
		fmt.Fprintf(&b, "- reached independently by: %d reviewer instance(s)\n", f.Corroboration)
		switch {
		case f.Unverified():
			fmt.Fprintf(&b, "- validator: unverified, severity already lowered one step — %s\n", onOneLine(f.Verdict.Reason))
		case f.Verdict != nil:
			fmt.Fprintf(&b, "- validator: %s — %s\n", f.Verdict.Verdict, onOneLine(f.Verdict.Reason))
		case f.NotValidated:
			fmt.Fprintf(&b, "- validator: did not answer, so nothing checked it\n")
		default:
			fmt.Fprintf(&b, "- validator: did not run\n")
		}
	}
	fmt.Fprintf(&b, "- issue: %s\n", onOneLine(f.Issue))
	if f.FailureScenario != "" {
		fmt.Fprintf(&b, "- failure scenario: %s\n", onOneLine(f.FailureScenario))
	}
	writeFenced(&b, "- evidence:\n\n", "", f.Evidence)
	if f.Suggestion != "" {
		fmt.Fprintf(&b, "- suggested: %s\n", onOneLine(f.Suggestion))
	}
	return b.String()
}

// lineRange renders a finding's location.
func lineRange(f Finding) string {
	if f.StartLine == nil {
		return "cross-cutting (no line)"
	}
	if f.EndLine == nil || *f.EndLine == *f.StartLine {
		return strconv.Itoa(*f.StartLine)
	}
	return strconv.Itoa(*f.StartLine) + "-" + strconv.Itoa(*f.EndLine)
}

// assignIDs gives every candidate finding the id the judge will answer with.
//
// Sequential and per-run. They mean nothing outside one review and are never
// persisted: identity across runs is the fingerprint.
func assignIDs(findings []Finding) []Finding {
	for i := range findings {
		findings[i].ID = "f" + strconv.Itoa(i+1)
	}
	return findings
}

// instanceLabel names one run of a reviewer, numbering it only when the
// reviewer itself runs more than once. instances is that reviewer's own count,
// not the panel's quorum: a solo reviewer in a quorum-2 panel runs once, and a
// "#1" beside it would read as half of a pair whose other half never ran.
func instanceLabel(name string, instance, instances int) string {
	if instances <= 1 {
		return name
	}
	return name + "#" + strconv.Itoa(instance)
}

// reviewerOf recovers the manifest name from an instance label.
func reviewerOf(label string) string {
	if i := strings.IndexByte(label, '#'); i >= 0 {
		return label[:i]
	}
	return label
}

// timeoutOf is the bound one run gets.
func timeoutOf(opts Options) time.Duration {
	if opts.Timeout > 0 {
		return opts.Timeout
	}
	return DefaultTimeout
}

// totalCost sums what every run spent.
func totalCost(reports []RunReport) float64 {
	var total float64
	for _, r := range reports {
		total += r.CostUSD
	}
	return total
}

// loadManifest reads the rules this review is run under.
//
// A context that posts reads them from the base ref: everything on the branch
// is written by its author, so a manifest read from the head would let a
// change name the reviewers that judge it. A rules base is read in every
// context, since the caller named it as what the change is held to.
func loadManifest(opts Options) (*review.Manifest, string, bool, error) {
	if opts.RulesBase != "" || opts.Context.Posts() {
		return review.LoadAtRef(opts.Dir, opts.rulesOr(opts.Base))
	}
	return review.Load(opts.Dir)
}

// builtinPromptFor reads a judge's or validator's body.
func builtinPromptFor(opts Options, manifestDir string, r review.Runner) (string, error) {
	return runnerBody(opts.Dir, opts.rulesOr(opts.Base), manifestDir, r)
}

// manifestLabel names which manifest was read.
func manifestLabel(path string, builtin bool) string {
	if builtin {
		return "built-in default"
	}
	return path
}

// baseLabel is what the review names the base: the ref the caller named, or
// the resolved commit when they named none.
func (o Options) baseLabel() string {
	if o.BaseLabel != "" {
		return o.BaseLabel
	}
	return o.Base
}

// originBase is the commit a finding's origin is judged against.
func (o Options) originBase() string {
	if o.OriginBase != "" {
		return o.OriginBase
	}
	return o.Base
}

// docsBase is the commit the repository's own documents are read at.
func (o Options) docsBase() string {
	if o.DocsBase != "" {
		return o.DocsBase
	}
	return o.rulesOr(o.originBase())
}

// rulesOr is the rules base, or fallback when there is none. Each kind of rule
// passes the commit it is read at without one.
func (o Options) rulesOr(fallback string) string {
	if o.RulesBase != "" {
		return o.RulesBase
	}
	return fallback
}

// diffBase is the commit the diff is measured from.
func (o Options) diffBase() string {
	if o.Since != "" {
		return o.Since
	}
	return o.Base
}

// rangeLabel renders what this review reads. A narrowed review names the
// commit it reads on from rather than the base, because a reader of the range
// is being told which lines were read.
func (o Options) rangeLabel() string {
	if o.Since != "" {
		return rangeLabel(o.Since, o.Head)
	}
	return rangeLabel(o.baseLabel(), o.Head)
}

// rangeLabel renders what the change was measured over.
func rangeLabel(base, head string) string {
	if head == "" {
		return base + "...working tree"
	}
	return base + "..." + head
}
