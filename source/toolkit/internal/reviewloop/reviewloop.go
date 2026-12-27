// Package reviewloop keeps the review loop's ledger: one per branch and
// phase, the local phase's under the git common directory and the pr phase's in
// the state every clone of the repository reads (loopstate). It decides from the
// ledger what the phase does next. It opens a step (Begin), reports the phase
// (Status, Path) and lifts its cap (Raise); the triage checker records each step
// into it through Ledger's methods, which change nothing else.
//
// `loop run` reviews through OpenReview and RecordReview: the first opens the
// pass a review runs in, or continues the open pass that holds no review yet;
// the second records, in that pass, the head the review read, whether it
// reached a verdict and what it cost. A review that reaches no verdict is never
// recorded, so its pass stays open and a rerun continues it: passes are
// counted from recorded steps, so the rerun spends nothing of the cap. The
// engine that runs the review is the caller's; this package never reaches it.
//
// A phase's cap is set when its ledger is created, DefaultMax unless begin is
// given another up to Cap, and spent one pass at a time. A ledger keeps its
// cap: begin refuses a --max above it. Raise lifts the cap of an existing
// ledger, never above RaiseCeiling, and the ledger keeps every raise (raised:
// from, to, at), so a phase that ran past its first cap says who allowed it
// and when.
//
// The ledger is rewritten whole, so a write landing between another writer's read
// and save would be lost. Every command that writes the local ledger holds its
// lock, <phase>.json.lock beside it, from the read to its last save, and takes it
// once; Load hands the lock to its caller with the Ledger. A save of the pr ledger
// replaces only what its command read, and is refused when another machine wrote
// meanwhile. State that cannot be read stops the command and is never an absent
// ledger.
//
// Begin and OpenReview, and the triage checker's record, take a step of the pr
// phase only while HEAD is the branch's head on GitHub, so the ledger names no
// commit another clone cannot fetch. A recorded commit that is not in the history
// then only means the branch was rewritten.
//
// A report the triage checker rejects leaves its step open: the step keeps the
// violations, the HEAD each was found at and what the report validly judged
// (its locks), and the next report is held to those locks. The phase is
// rejected, and takes no step, once MaxViolations reports were rejected,
// commits one of them covered have left the branch's history, or the open step
// began at a commit that has and `loop run` cannot restart it. A ledger whose
// step is marked unreliable, which nothing writes, reads as that step open
// again with nothing locked.
//
// A ledger that cannot be read or has the wrong shape is lost, and so is one the
// branch's history moved out from under (rewritten), unless its owner stopped
// it: status says why, and begin starts again. The local ledger is set aside in a file beside it; the state branch's
// history keeps the pr one. Commands that only read the ledger never write it.
//
// Exit status: 0 the command succeeded, 1 it refused.
package reviewloop

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewgit"
)

const (
	// Version is the ledger format the loop reads and writes.
	Version = 1
	// Cap is the most passes begin may give a phase: the ceiling of --max.
	Cap = 10
	// DefaultMax is the cap a phase is created with when --max is not given.
	DefaultMax = 5
	// RaiseCeiling is the most passes a raise may allow a phase. It is Cap: a
	// raise lets a phase run past the cap it was created with, never past the
	// most passes any phase takes, so a phase begun at the ceiling has no raise
	// left to it.
	RaiseCeiling = Cap
)

// Phases are the review phases a ledger is kept for: before the pull request
// and after it.
var Phases = []string{"local", "pr"}

// Steps are the steps a phase opens: a pass, or the Dismissal check.
var Steps = []string{"pass", "check"}

// checked are the outcomes the Dismissal check judges: a deferral is a
// decision that a finding is not fixed here, and is as open to being wrong as
// a dismissal. An accepted finding is not judged, and neither is a deferral the
// owner chose (awaits): the owner's decision to live with a finding is not a
// claim about the code.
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

// Path prints the path of the phase's ledger in this repository and creates the
// directory of that path, where the working files of the phase's steps go, so one
// saved there by a shell redirect has somewhere to go before any step has begun.
// The ledger itself is not created. The pr phase's is kept in the shared state and
// never there, and its working files are this machine's own.
func Path(o Options, phase string) (int, error) {
	lp := newLoop(o)
	return lp.finish(func() error {
		path, err := ledgerPath(lp.git, phase)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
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
	// Max is the most passes the phase may take. A ledger begin creates
	// takes it as its cap.
	Max int
	// MaxGiven says Max was given explicitly. Only then does a resumed
	// ledger read Max, refusing one above its stored cap: Raise raises a
	// stored cap.
	MaxGiven bool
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
	defer ledger.Release()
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
	if current["next"] == "rejected" {
		return refuseRejected(current)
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

// beginLedger returns the phase's ledger, held, and the ledger_state begin
// reports; the caller releases it. It refuses, having written nothing, unless HEAD
// is the commit the phase stands at. A missing ledger is created with b.Max as its
// cap, and one no step was begun in (unbegun) takes b.Max as if created. A lost one is set aside and
// replaced by a ledger capped at DefaultMax, or at a lower b.Max the caller
// gave: its stored cap cannot be read, so a person raises the new one with
// Raise, and a b.Max above DefaultMax is reported as max_clamped_from rather
// than refused, so recovering a lost ledger takes one begin. A resumed ledger
// keeps its stored cap: a b.Max given above it is refused, and one equal to or
// below it changes nothing.
func (lp *loop) beginLedger(b BeginOptions) (*Ledger, obj, error) {
	h, branch, err := homeHere(lp.git, b.Phase)
	if err != nil {
		return nil, nil, err
	}
	if err := h.current(); err != nil {
		return nil, nil, err
	}
	if err := h.lock(); err != nil {
		return nil, nil, err
	}
	ledger, extra, err := readForBegin(lp.git, b, h, branch)
	if err != nil {
		h.release()
		return nil, nil, err
	}
	return ledger, extra, nil
}

// readForBegin is beginLedger's work once the ledger is held.
func readForBegin(git reviewgit.Repo, b BeginOptions, h home, branch string) (*Ledger, obj, error) {
	stored, lost, err := readStored(git, h)
	if err != nil {
		return nil, nil, err
	}
	// The cap is checked before a lost ledger is set aside: a refused begin
	// moves nothing, so its retry still reports the ledger lost.
	begun := stored != nil && lost == "" && !unbegun(stored)
	if (!begun || b.MaxGiven) && (b.Max < 1 || b.Max > Cap) {
		return nil, nil, ledgerdoc.Refuse("--max must be between 1 and %d", Cap) // [lydite:exclude_from_mutation][callers read the ledger only when err is nil]
	}
	if begun {
		if err := keepsStoredCap(b, stored); err != nil {
			return nil, nil, err
		}
		return &Ledger{home: h, git: git, doc: stored}, obj{"ledger_state": "resumed"}, nil
	}
	max, extra := b.Max, obj{"ledger_state": "created"}
	if lost != "" {
		if err := h.setAside(); err != nil {
			return nil, nil, err
		}
		extra = obj{"ledger_state": "lost", "lost_reason": lost}
		max = DefaultMax
		if b.MaxGiven {
			max = min(b.Max, DefaultMax)
		}
		if b.MaxGiven && b.Max > DefaultMax {
			extra["max_clamped_from"] = b.Max
		}
	}
	doc := obj{"version": Version, "phase": b.Phase, "branch": branch, "max": max,
		"created": now(), "unreliable": nil, "open": nil, "steps": []any{}, "entries": []any{}}
	// What the local phase left open is of the change, not of the passes, and its
	// threads are still on the pull request.
	if carried := stored["carried_in"]; carried != nil {
		doc["carried_in"] = carried
	}
	// The threads of what a lost ledger asked are on the pull request too, and no
	// answer on one decides anything here.
	if asked := questionsOf(stored); len(asked) > 0 {
		for i := range asked {
			asked[i].Closed = true
		}
		doc["questions"] = questionDocs(asked)
	}
	return &Ledger{home: h, git: git, doc: doc}, extra, nil
}

// unbegun reports whether ledger is as CarryIn created it: no step of the phase was
// begun and its owner raised no cap, so its cap is still begin's to set.
func unbegun(ledger obj) bool {
	return ledger["carried_in"] != nil && ledger["open"] == nil && len(ledgerdoc.AsList(ledger["steps"])) == 0 && ledger["raised"] == nil
}

// keepsStoredCap refuses a --max given above ledger's stored cap. begin runs
// unprompted, and raising a cap is a person's decision, so the refusal names
// no command that raises it. The refusal holds only against begin on a
// readable ledger: a session that deletes or rewrites the ledger file, or
// switches branch name, begins a phase with any cap up to Cap. A ledger lost
// to a history rewrite is replaced at DefaultMax.
func keepsStoredCap(b BeginOptions, ledger obj) error {
	if stored := ledgerdoc.AsInt(ledger["max"]); b.MaxGiven && int64(b.Max) > stored {
		return ledgerdoc.Refuse("the phase's cap is %d; raising it is the owner's decision", stored)
	}
	return nil
}

// resumeStep resumes the open step when b begins that step and HEAD is where
// it began, or has moved on from there and b resumes it. The caller holds the
// ledger's lock.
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
		// state rejects every other step whose start is gone.
		if !lp.git.IsAncestor(start, head) {
			return ledgerdoc.Refuse("a %s step is open, and the commit it %s: `agtk code-review loop run` restarts it at HEAD",
				step, beganOutside(start))
		}
		if !b.Resume {
			return ledgerdoc.Refuse("a %s step is open and HEAD has moved since it began at %s: "+
				"begin --step %s --resume to keep its start, so the commits made since "+
				"are accounted for when it is recorded", step, ledgerdoc.Prefix(start, 12), step)
		}
	}
	// Resuming keeps the step's start and the untracked files that existed
	// then, so whatever the step produced since is still checked at record.
	// The pass is then owned by begin and triage, so `loop run` must not move
	// its start: the mark would let it restart the pass past commits that fix
	// a review it never read.
	delete(opened, openedByKey)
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
// check. A check the phase answers before it ends stalled or capped opens like
// any other: then is what the phase answers once it is recorded.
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
		h, _, err := homeHere(lp.git, phase)
		if err != nil {
			return err
		}
		ledger, lost, err := load(lp.git, h)
		if err != nil {
			return err
		}
		if ledger == nil {
			state, reason := "absent", any(nil)
			if lost != "" {
				state, reason = "lost", lost
			}
			return ledgerdoc.Print(lp.Stdout, obj{"ledger": h.String(), "ledger_state": state, "lost_reason": reason,
				"next": "review", "base": nil, "passes": 0})
		}
		out, err := ledger.Summary(nil)
		if err != nil {
			return err
		}
		out["entries"] = ledger.doc["entries"]
		if accepted := ledger.acceptedFindings(); len(accepted) > 0 {
			out["accepted_findings"] = accepted
		}
		if carried := ledger.doc["carried_in"]; carried != nil {
			out["carried_in"] = carried
		}
		if unbegun(ledger.doc) {
			out["ledger_state"] = "unbegun"
		}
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
// it. A phase with no ledger, or a lost one, has no cap to raise. The pr phase's is
// raised from any clone with the branch checked out, whatever commit it is at. The
// ledger is unauthenticated: the terminal guard on `loop raise` deters an agent's ordinary use of it
// and stops nothing that edits it directly, which the shape check can
// only bound.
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
	defer ledger.Release()
	from := ledgerdoc.AsInt(ledger.doc["max"])
	if int64(r.Max) <= from {
		return ledgerdoc.Refuse("--max must be above the current cap of %d", from)
	}
	ledger.doc["max"] = r.Max
	ledger.doc["raised"] = append(ledgerdoc.AsList(ledger.doc["raised"]), obj{"from": from, "to": r.Max, "at": now()})
	// The summary reads git, so it is built before the save: a git failure
	// refuses the raise before anything is written.
	out, err := ledger.Summary(obj{"raised_from": from})
	if err != nil {
		return err
	}
	if err := ledger.Save(); err != nil {
		return err
	}
	return ledgerdoc.Print(lp.Stdout, out)
}
