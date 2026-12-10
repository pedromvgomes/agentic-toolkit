// Package reviewloop keeps the review loop's ledger: one per branch and
// phase, under the git common directory, and decides from it what the phase
// does next. It opens a step (Begin), reports the phase (Status, Path) and
// lifts its cap (Raise); the triage checker records each step into it through
// Ledger's methods, which change nothing else.
//
// `loop run` reviews through OpenReview and RecordReview: the first opens the
// pass a review runs in, or continues the open pass that holds no review yet;
// the second records, in that pass, the head the review read, whether it
// reached a verdict and what it cost. A review that reaches no verdict is never
// recorded, so its pass stays open and a rerun continues it: passes are
// counted from recorded steps, so the rerun spends nothing of the cap. The
// engine that runs the review is the caller's; this package never reaches it.
//
// A phase's cap is set when its ledger is created and spent one pass at a
// time. Raise lifts the cap of an existing ledger, never above RaiseCeiling,
// and the ledger keeps every raise (raised: from, to, at), so a phase that ran
// past its first cap says who allowed it and when.
//
// A ledger that cannot be read, has the wrong shape, or whose last recorded
// head left the branch's history is lost: status says why, and begin sets it
// aside and starts again. Commands that only read the ledger never write it.
//
// Exit status: 0 the command succeeded, 1 it refused.
package reviewloop

import (
	"fmt"
	"io"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewgit"
)

const (
	// Version is the ledger format the loop reads and writes.
	Version = 1
	// Cap is the most passes a phase may take, and the default of --max.
	Cap = 5
	// RaiseCeiling is the most passes a raise may allow a phase.
	RaiseCeiling = 50
)

// Phases are the review phases a ledger is kept for: before the pull request
// and after it.
var Phases = []string{"local", "pr"}

// Steps are the steps a phase opens: a pass, or the Dismissal check.
var Steps = []string{"pass", "check"}

// checked are the outcomes the Dismissal check judges: a deferral is a
// decision that a finding is not fixed here, and is as open to being wrong as
// a dismissal.
var checked = []string{"dismissed", "deferred"}

type obj = ledgerdoc.Obj

// Options is where a command runs and writes.
type Options struct {
	// Dir is the repository whose ledger the command keeps; git runs there.
	Dir    string
	Stdout io.Writer
	Stderr io.Writer
}

// loop is one run of a command.
type loop struct {
	Options
	git reviewgit.Repo
}

func newLoop(o Options) *loop {
	if o.Stdout == nil {
		o.Stdout = io.Discard
	}
	if o.Stderr == nil {
		o.Stderr = io.Discard
	}
	return &loop{Options: o, git: reviewgit.Repo{Dir: o.Dir}}
}

func (lp *loop) finish(err error) (int, error) { return ledgerdoc.Finish(lp.Stderr, err) }

func now() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05Z")
}

// Path prints the phase's ledger path.
func Path(o Options, phase string) (int, error) {
	lp := newLoop(o)
	return lp.finish(func() error {
		path, _, err := ledgerPath(lp.git, phase)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(lp.Stdout, path)
		return err
	}())
}

// BeginOptions are what begin opens.
type BeginOptions struct {
	Phase string
	// Step is pass or check.
	Step string
	// Max is the most passes the phase may take; it is read only when the
	// ledger is created.
	Max int
	// Resume keeps an open step HEAD has moved past.
	Resume bool
}

// Begin snapshots HEAD and opens a step, or resumes the one that is open.
func Begin(o Options, b BeginOptions) (int, error) {
	lp := newLoop(o)
	return lp.finish(lp.begin(b))
}

func (lp *loop) begin(b BeginOptions) error {
	ledger, extra, err := lp.beginLedger(b)
	if err != nil {
		return err
	}
	changed, untracked, err := lp.git.Worktree()
	if err != nil {
		return err
	}
	if len(changed) > 0 {
		return ledgerdoc.Refuse("tracked files are modified: commit before a step begins, so every change in it is a commit")
	}
	current, err := ledger.state()
	if err != nil {
		return err
	}
	if current["next"] == "open" {
		return lp.resumeStep(b, ledger, extra)
	}
	if err := canOpen(b, current); err != nil {
		return err
	}
	number := passes(ledger.doc)
	if b.Step == "pass" {
		number++
	}
	head, err := lp.git.Head()
	if err != nil {
		return err
	}
	ledger.openStep(b.Step, number, head, untracked, current["base"])
	if err := ledger.Save(); err != nil {
		return err
	}
	extra["pass_number"] = number
	extra["step_state"] = "opened"
	extra["review_base"] = current["base"]
	extra["reopened"] = ledgerdoc.Truthy(current["reopened"])
	return lp.printSummary(ledger, extra)
}

// beginLedger is the phase's ledger and the ledger_state begin reports. A
// lost ledger is set aside, and a missing one is created with b.Max as its
// cap.
func (lp *loop) beginLedger(b BeginOptions) (*Ledger, obj, error) {
	path, branch, err := ledgerPath(lp.git, b.Phase)
	if err != nil {
		return nil, nil, err
	}
	doc, lost, err := load(lp.git, path)
	if err != nil {
		return nil, nil, err
	}
	var extra obj
	switch {
	case lost != "":
		if err := setAside(path); err != nil {
			return nil, nil, err
		}
		extra = obj{"ledger_state": "lost", "lost_reason": lost}
	case doc == nil:
		extra = obj{"ledger_state": "created"}
	default:
		extra = obj{"ledger_state": "resumed"}
	}
	if doc == nil {
		if b.Max < 1 || b.Max > Cap {
			return nil, nil, ledgerdoc.Refuse("--max must be between 1 and %d", Cap) // [lydite:exclude_from_mutation][callers read the ledger only when err is nil]
		}
		doc = obj{"version": Version, "phase": b.Phase, "branch": branch, "max": b.Max,
			"created": now(), "unreliable": nil, "open": nil, "steps": []any{}, "entries": []any{}}
	}
	return &Ledger{path: path, git: lp.git, doc: doc}, extra, nil
}

// resumeStep resumes the open step when b begins that step and HEAD is where
// it began, or has moved on from there and b resumes it.
func (lp *loop) resumeStep(b BeginOptions, ledger *Ledger, extra obj) error {
	opened := ledger.doc["open"].(obj)
	step := ledgerdoc.AsString(opened["step"])
	start := ledgerdoc.AsString(opened["head"])
	if step != b.Step {
		return ledgerdoc.Refuse("a %s step is open and recorded nothing; begin that step, not a %s", step, b.Step)
	}
	head, err := lp.git.Head()
	if err != nil {
		return err
	}
	if start != head {
		if !b.Resume {
			return ledgerdoc.Refuse("a %s step is open and HEAD has moved since it began at %s: "+
				"begin --step %s --resume to keep its start, so the commits made since "+
				"are accounted for when it is recorded", step, ledgerdoc.Prefix(start, 12), step)
		}
		if !lp.git.IsAncestor(start, head) {
			return ledgerdoc.Refuse("the open %s step began at %s, which is not in this branch's history; "+
				"the commits it made cannot be accounted for", step, ledgerdoc.Prefix(start, 12))
		}
	}
	// Resuming keeps the step's start and the untracked files that existed
	// then, so whatever the step produced since is still checked at record.
	opened["resumed"] = now()
	if err := ledger.Save(); err != nil {
		return err
	}
	extra["pass_number"] = opened["pass"]
	extra["step_state"] = "resumed"
	extra["review_base"] = opened["review_base"]
	return lp.printSummary(ledger, extra)
}

// canOpen refuses a step the phase's state does not open: a resume with no
// step open, a pass unless the phase is review, and the check unless it is
// check.
func canOpen(b BeginOptions, current obj) error {
	if b.Resume {
		return ledgerdoc.Refuse("no step is open to resume; the phase is %s", ledgerdoc.Str(current["next"]))
	}
	if b.Step == "pass" && current["next"] != "review" {
		return ledgerdoc.Refuse("the phase is %s; a pass begins only when it is review", ledgerdoc.Str(current["next"]))
	}
	if b.Step == "check" && current["next"] != "check" {
		return ledgerdoc.Refuse("the phase is %s; the check begins only when it is check", ledgerdoc.Str(current["next"]))
	}
	return nil
}

func (lp *loop) printSummary(ledger *Ledger, extra obj) error {
	out, err := ledger.Summary(extra)
	if err != nil {
		return err
	}
	return ledgerdoc.Print(lp.Stdout, out)
}

// Status prints the ledger and what the phase does next.
func Status(o Options, phase string) (int, error) {
	lp := newLoop(o)
	return lp.finish(func() error {
		path, _, err := ledgerPath(lp.git, phase)
		if err != nil {
			return err
		}
		doc, lost, err := load(lp.git, path)
		if err != nil {
			return err
		}
		if doc == nil {
			state, reason := "absent", any(nil)
			if lost != "" {
				state, reason = "lost", lost
			}
			return ledgerdoc.Print(lp.Stdout, obj{"ledger": path, "ledger_state": state, "lost_reason": reason,
				"next": "review", "base": nil, "passes": 0})
		}
		ledger := &Ledger{path: path, git: lp.git, doc: doc}
		out, err := ledger.Summary(nil)
		if err != nil {
			return err
		}
		out["entries"] = doc["entries"]
		return ledgerdoc.Print(lp.Stdout, out)
	}())
}

// RaiseOptions are the phase whose cap is raised and the cap it is raised to.
type RaiseOptions struct {
	Phase string
	// Max is the phase's new cap: above its current one, and at most
	// RaiseCeiling.
	Max int
}

// Raise lifts the cap of the phase's ledger to r.Max and records the raise in
// it. A phase with no ledger, or a lost one, has no cap to raise. The ledger is
// an unauthenticated file: the terminal guard on `loop raise` deters an agent's
// ordinary use of it and stops nothing that edits the file directly, which the
// shape check can only bound.
func Raise(o Options, r RaiseOptions) (int, error) {
	lp := newLoop(o)
	return lp.finish(lp.raise(r))
}

func (lp *loop) raise(r RaiseOptions) error {
	if r.Max > RaiseCeiling {
		return ledgerdoc.Refuse("--max must be at most %d", RaiseCeiling)
	}
	ledger, lost, err := Load(lp.Dir, r.Phase)
	if err != nil {
		return err
	}
	if ledger == nil {
		if lost == "" {
			lost = "absent"
		}
		return ledgerdoc.Refuse("no ledger whose cap to raise (%s): begin creates one", lost)
	}
	from := ledgerdoc.AsInt(ledger.doc["max"])
	if int64(r.Max) <= from {
		return ledgerdoc.Refuse("--max must be above the current cap of %d", from)
	}
	ledger.doc["max"] = r.Max
	ledger.doc["raised"] = append(ledgerdoc.AsList(ledger.doc["raised"]), obj{"from": from, "to": r.Max, "at": now()})
	if err := ledger.Save(); err != nil {
		return err
	}
	return lp.printSummary(ledger, obj{"raised_from": from})
}
