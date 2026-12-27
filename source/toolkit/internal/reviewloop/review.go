package reviewloop

import (
	"slices"

	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
)

// Pass is the pass a review runs in, as `loop run` reads it from the ledger.
type Pass struct {
	// Branch is the branch the ledger is kept for.
	Branch string
	// Number is the pass's number in the phase, and Max the phase's cap.
	Number int64
	Max    int64
	// Head is the commit the pass began at: the end of the range a pass after
	// the first reviews.
	Head string
	// ReviewBase is where the pass's review starts, and is empty on the
	// first pass, which reviews the whole change.
	ReviewBase string
	// OriginBase is the base the first pass judged each finding's origin
	// against, and is empty until a pass has recorded one.
	OriginBase string
	// RulesBase is the commit the phase's rules are read at, and is empty until a
	// pass has recorded one.
	RulesBase string
	// Opened reports that the pass was opened for this review; false means an
	// open pass that holds no review yet was continued.
	Opened bool
}

// Reviewed is what a review that reached a verdict established, as `loop run`
// records it in the open pass.
type Reviewed struct {
	// Head is the commit the review read.
	Head string
	// DocsBase is the commit the review read the repository's own documents at,
	// and is empty on a local review.
	DocsBase string
	// RulesBase is the commit the change's rules are read at when it is stacked
	// on an unmerged branch, and is empty otherwise. A head that already carried
	// a review has one too.
	RulesBase string
	// Available reports that the review's own panel reached a verdict.
	Available bool
	// AlreadyReviewed reports that the head already carried a completed
	// review, so no panel ran and that review's verdict stands.
	AlreadyReviewed bool
	CostUSD         float64
	// Scope is how much of a pull request the review read, and is empty on a
	// local review.
	Scope string
	// Fingerprints is the fingerprints of the findings the review reported
	// that a pass must decide. Nil records none: a review that ran no panel
	// reported no findings of its own, and a pass holding none is judged
	// against whatever findings document it records with.
	Fingerprints []string
	// Findings is where each of those findings is, for the pass to hold which
	// earlier fix it lands on.
	Findings []FindingLines
}

// FindingLines is where a finding is, at the head its review read. Start is
// zero for a finding with no line, and End is zero for one that names only its
// first.
type FindingLines struct {
	Fingerprint, Path string
	Start, End        int64
}

// OpenReview is the pass a review runs in: the open pass when one holds no
// review yet, and otherwise a pass opened exactly as begin --step pass opens
// one, which happens only when the phase is review. A phase with no ledger is
// review, and its ledger is created with the default cap.
//
// The local ledger's lock is held from the read to the save, and released before
// OpenReview returns: the review that follows runs without it.
//
// ready, when it is not nil, runs once the phase is known to take a review and
// before the ledger is written; an error from it refuses the pass with the
// ledger as it was. It is handed the branch the ledger is kept for.
//
// A refusal names what the phase does instead, writes `refused:` and its reason
// to stderr and returns 1; any other error is returned.
func OpenReview(o Options, phase string, ready func(branch string) error) (Pass, int, error) {
	lp := newLoop(o)
	p, err := lp.openReview(phase, ready)
	code, err := lp.finish(err)
	return p, code, err
}

func (lp *loop) openReview(phase string, ready func(branch string) error) (Pass, error) {
	ledger, _, err := lp.beginLedger(BeginOptions{Phase: phase, Step: "pass", Max: DefaultMax})
	if err != nil {
		return Pass{}, err
	}
	defer ledger.Release()
	changed, untracked, err := lp.git.Worktree()
	if err != nil {
		return Pass{}, err
	}
	if len(changed) > 0 {
		return Pass{}, ledgerdoc.Refuse("tracked files are modified: commit before a review runs, so every change in the pass is a commit")
	}
	head, err := lp.git.Head()
	if err != nil {
		return Pass{}, err
	}
	current, err := ledger.state()
	if err != nil {
		return Pass{}, err
	}
	branch := ledgerdoc.AsString(ledger.doc["branch"])
	switch current["next"] {
	case "open":
		open := ledger.doc["open"].(obj)
		moved, err := lp.continuable(phase, open, head)
		if err != nil {
			return Pass{}, err
		}
		if ready != nil {
			if err := ready(branch); err != nil {
				return Pass{}, err
			}
		}
		if moved {
			open["head"] = head
			ledger.holdUntracked(open, untracked)
			if err := ledger.Save(); err != nil {
				return Pass{}, err
			}
		}
		return ledger.openPass(false), nil
	case "review":
		if ready != nil {
			if err := ready(branch); err != nil {
				return Pass{}, err
			}
		}
		ledger.openStep("pass", passes(ledger.doc)+1, head, untracked, current["base"])
		ledger.doc["open"].(obj)[openedByKey] = openedByRun
		if err := ledger.Save(); err != nil {
			return Pass{}, err
		}
		return ledger.openPass(true), nil
	default:
		return Pass{}, refuseReview(phase, ledger.doc, current)
	}
}

// openedByKey marks an open step with the command that opened it. Only a pass
// `loop run` opened carries it, and its value is openedByRun.
const (
	openedByKey = "opened_by"
	openedByRun = "run"
)

// continuable refuses an open step a review cannot run in: the Dismissal
// check, a pass that holds a rejected report, a pass that already holds its
// review, and a pass HEAD has moved past other than by commits on top of where
// it began. The rejected report is named before the review and the commits,
// since correcting it is what the pass waits for whichever of them it holds. It reports moved when the
// pass is to continue at HEAD rather than where it began: a pass `loop run`
// opened that holds no review has no findings for the commits made since to
// fix, so it begins again at HEAD with its number and review base, and its
// review reads those commits. The untracked files it records are those present
// when it restarts, so one added since the pass began is not a stray when the
// pass is recorded; the pr phase records none.
// A pass without the opened_by mark was opened by `begin`, and the skill may
// have reviewed it without `loop run` and committed fixes on top: HEAD past its
// start is refused, since restarting at HEAD would leave those fixes out of the
// range `triage record` reads.
// A pass whose start is not in HEAD's history is refused, since nothing it
// began from survives to review against.
func (lp *loop) continuable(phase string, open obj, head string) (bool, error) {
	step := ledgerdoc.AsString(open["step"])
	if step != "pass" {
		return false, ledgerdoc.Refuse("a %s step is open: record it with `agtk code-review triage record` before a pass reviews", step)
	}
	if open["violations"] != nil || open["locks"] != nil {
		return false, ledgerdoc.Refuse("this pass holds a rejected report; correct it and record it again with `agtk code-review triage record`")
	}
	if open["reviewed"] != nil {
		return false, ledgerdoc.Refuse("this pass already holds its review; triage it and record it with `agtk code-review triage record`")
	}
	start := ledgerdoc.AsString(open["head"])
	if start == head {
		return false, nil
	}
	if open[openedByKey] != openedByRun {
		return false, ledgerdoc.Refuse("the open pass began at %s, was opened by `begin`, and HEAD has moved since: "+
			"its start is kept so the commits since count as its fixes. Continue it with "+
			"`agtk code-review loop begin --phase %s --step pass --resume` and record it with "+
			"`agtk code-review triage record --phase %s`",
			ledgerdoc.Prefix(start, 12), phase, phase)
	}
	if !lp.git.IsAncestor(start, head) {
		return false, ledgerdoc.Refuse("the open pass began at %s and HEAD has moved since: its review would read commits "+
			"the pass then counts as its fixes", ledgerdoc.Prefix(start, 12))
	}
	return true, nil
}

// refuseReview is the refusal of a review in a phase whose next step is not a
// pass, naming that step.
func refuseReview(phase string, ledger obj, current obj) error {
	next := ledgerdoc.Str(current["next"])
	switch next {
	case "capped":
		how := map[string]string{"pr": "answering what the loop asks on the pull request, or "}[phase]
		return ledgerdoc.Refuse("the phase is capped: it has taken all %d of its passes. A person decides whether it "+
			"runs past its cap, by %srunning `agtk code-review loop raise --phase %s --max <n>` in a terminal",
			ledgerdoc.AsInt(ledger["max"]), how, phase)
	case "check":
		if then := ledgerdoc.Str(current["then"]); current["then"] != nil {
			return ledgerdoc.Refuse("the phase is check: a Dismissal check is due, opened with "+
				"`agtk code-review loop begin --phase %s --step check`, and once it is recorded the phase is %s", phase, then)
		}
		return ledgerdoc.Refuse("the phase is check: a Dismissal check is due, opened with "+
			"`agtk code-review loop begin --phase %s --step check`", phase)
	case "clean":
		return ledgerdoc.Refuse("the phase is clean: nothing is left to review")
	case "left":
		return ledgerdoc.Refuse("the phase is left: nothing is left to review but findings left for a person")
	case "carried", "asked":
		return ledgerdoc.Refuse("the phase is %s: nothing is left to review but findings a redesign did not close", next)
	case "stalled":
		return ledgerdoc.Refuse("the phase is stalled: its last step left findings unfixed")
	case "rejected":
		return refuseRejected(current)
	case "stopped":
		return ledgerdoc.Refuse("the phase is stopped: its owner ended the loop")
	}
	return ledgerdoc.Refuse("the phase is %s; a review runs only when it is review", next)
}

// refuseRejected is the refusal of any step in a rejected phase. It asks for
// the owner and names no command, so the session reading it is not handed a
// way past the rejection.
func refuseRejected(current obj) error {
	return ledgerdoc.Refuse("the phase is rejected: %s. The owner decides what happens to the step: ask them",
		ledgerdoc.Str(current["reason"]))
}

// openPass is the open pass as a review reads it.
func (l *Ledger) openPass(opened bool) Pass {
	open := l.doc["open"].(obj)
	return Pass{
		Branch:     ledgerdoc.AsString(l.doc["branch"]),
		Number:     ledgerdoc.AsInt(open["pass"]),
		Max:        ledgerdoc.AsInt(l.doc["max"]),
		Head:       ledgerdoc.AsString(open["head"]),
		ReviewBase: ledgerdoc.AsString(open["review_base"]),
		OriginBase: l.OriginBase(),
		RulesBase:  l.RulesBase(),
		Opened:     opened,
	}
}

// RecordReview records r in p, the pass the review ran in. The ledger is read
// again here rather than kept from OpenReview, so a change written to it while the
// review ran, such as a raise of its cap, is kept: only the review is added.
// HEAD may have moved meanwhile, and what was reviewed is recorded all the same.
// A pass that is no longer open, or already holds a review, is refused and
// nothing is recorded.
func RecordReview(o Options, phase string, p Pass, r Reviewed) (int, error) {
	lp := newLoop(o)
	return lp.finish(lp.recordReview(phase, p, r))
}

func (lp *loop) recordReview(phase string, p Pass, r Reviewed) error {
	ledger, lost, err := Load(lp.Dir, phase)
	if err != nil {
		return err
	}
	if ledger == nil {
		if lost == "" {
			lost = "absent"
		}
		return ledgerdoc.Refuse("no ledger to record the review into (%s); nothing was recorded", lost)
	}
	defer ledger.Release()
	return ledger.setReviewed(p, r)
}

// setReviewed records r in the open pass and saves the ledger, when the open
// step is still p and holds no review.
func (l *Ledger) setReviewed(p Pass, r Reviewed) error {
	open, _ := l.doc["open"].(obj)
	if ledgerdoc.AsString(open["step"]) != "pass" || ledgerdoc.AsInt(open["pass"]) != p.Number ||
		ledgerdoc.AsString(open["head"]) != p.Head {
		return ledgerdoc.Refuse("pass %d is no longer open; nothing was recorded", p.Number)
	}
	if open["reviewed"] != nil {
		return ledgerdoc.Refuse("this pass already holds its review; triage it and record it with `agtk code-review triage record`")
	}
	reviewed := obj{"head": r.Head, "at": now(), "available": r.Available,
		"already_reviewed": r.AlreadyReviewed, "cost_usd": r.CostUSD, "scope": r.Scope}
	if r.DocsBase != "" {
		reviewed["docs_base"] = r.DocsBase
	}
	if r.RulesBase != "" {
		reviewed["rules_base"] = r.RulesBase
	}
	if r.Fingerprints != nil {
		reviewed["fingerprints"] = ledgerdoc.StrsToAny(slices.Sorted(slices.Values(r.Fingerprints)))
	}
	if lands := l.landings(r.Findings, r.Head); len(lands) > 0 {
		reviewed["lands_on"] = lands
	}
	open["reviewed"] = reviewed
	return l.Save()
}
