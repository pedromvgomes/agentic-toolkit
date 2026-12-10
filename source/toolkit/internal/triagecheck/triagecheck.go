// Package triagecheck is the triage contract's checker behind
// `agtk code-review triage record`: it checks a triage step against git before
// it is recorded in the review loop's ledger, which reviewloop keeps.
//
// The triager's report is prose from a model, so nothing in it is taken on its
// word: every fix must be a commit in the step's range, every commit in that
// range must be a reported fix, every dismissal must cite lines that exist at
// HEAD, and a prompt-injection finding is never dismissed: it is left for a
// person. Record is the only writer of a recorded step, so the ledger never
// holds a step that failed those checks. A fix whose commit touches neither the
// finding's file nor a file the entry's fix_files names is recorded with a
// warning, because a finding can be closed by a change elsewhere.
//
// A finding that is not fixed here may be deferred when an open issue records
// it, named with its repository (owner/repo#N or its URL, never a bare #N),
// with the issue confirmed through gh to be open and to carry agtk:deferred and
// the label of the finding's severity: an AMBER or GREEN finding whatever its
// origin, a RED one only when its origin is preexisting. A finding with no
// origin is introduced, so an introduced RED is never deferred. The Dismissal
// check judges a deferral as it judges a dismissal.
//
// The first pass's review document names the origin base every finding's
// origin was judged against (origin_base). The ledger keeps it, and status
// prints it, so a later pass that reviews only fix commits judges origin
// against the same base.
//
// A dismissal a later fix of its fingerprint replaced is marked superseded
// when the step that records the fix is recorded, so the ledger as stored says
// which dismissals stand and nothing that only reads it has to work that out.
//
// A report whose fields do not agree with each other (a decision the outcome
// cannot follow, a missing decision) is refused and nothing is recorded: the
// step stays open and the report is corrected and recorded again. A step that
// contradicts git or the contract marks the ledger unreliable.
//
// Git and GitHub are read through the git and gh executables on PATH, run in
// the repository the ledger belongs to.
//
// Path, Begin, Status and Raise, and the options and constants they take, are
// reviewloop's, named here for the triage command group.
//
// Contract: pr-review-resolver's references/triage.md. Exit status: 0 the step
// holds (or the command succeeded), 1 the step is unreliable or the command
// refused.
package triagecheck

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewgit"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
)

// Cap is reviewloop.Cap.
const Cap = reviewloop.Cap

// Phases is reviewloop.Phases.
var Phases = reviewloop.Phases

// Steps is reviewloop.Steps.
var Steps = reviewloop.Steps

// Options is where a command runs and writes.
type Options = reviewloop.Options

// BeginOptions are what begin opens.
type BeginOptions = reviewloop.BeginOptions

// RaiseOptions are the phase whose cap is raised and the cap it is raised to.
type RaiseOptions = reviewloop.RaiseOptions

// Path prints the phase's ledger path.
func Path(o Options, phase string) (int, error) { return reviewloop.Path(o, phase) }

// Begin snapshots HEAD and opens a step, or resumes the one that is open.
func Begin(o Options, b BeginOptions) (int, error) { return reviewloop.Begin(o, b) }

// Status prints the ledger and what the phase does next.
func Status(o Options, phase string) (int, error) { return reviewloop.Status(o, phase) }

// Raise lifts the cap of the phase's ledger to r.Max and records the raise in
// it.
func Raise(o Options, r RaiseOptions) (int, error) { return reviewloop.Raise(o, r) }

type obj = ledgerdoc.Obj

var (
	decisions   = []string{"fix", "dismiss", "escalate", "defer"}
	escalations = []string{"local-fix", "reproduced", "no-repro", "person"}
	outcomes    = []string{"fixed", "dismissed", "unfixed", "left", "deferred"}
	// A deferred finding is real and is not fixed in this change: an open
	// issue records it. A finding of these severities is deferred only when its
	// origin is preexisting: a RED the change introduced is always fixed in it.
	deferrableOnlyIfPreexisting = []string{"RED"}
	// Whether a finding's defect was already reachable at the change's base. A
	// finding that carries no origin is introduced: uncertainty never lets a
	// regression the change made be deferred.
	origins = []string{"introduced", "preexisting"}
	// Every issue a finding is deferred to carries deferredLabel and the label
	// of the finding's severity, so the open deferrals of a repository and how
	// much each matters are read off its labels.
	severities = []string{"RED", "AMBER", "GREEN"}
	// What a failure scenario damages if it happens. An improbable dismissal
	// is judged by this, never by the finding's category: only harm none may
	// be dismissed as improbable, whatever the finding is filed under.
	harms = []string{"none", "security", "data", "silent"}
)

const (
	deferredLabel = "agtk:deferred"
	// A finding filed under this category, or under a sub-category of it such
	// as security:prompt-injection:suppression, says the change carries text
	// written to steer a reviewer. Only a person decides what to do about it:
	// the Fixer that dismisses or fixes one has acted on the very text the
	// finding is about.
	promptInjection = "security:prompt-injection"
)

func severityLabel(severity string) string { return "agtk:severity-" + strings.ToLower(severity) }

// checker is one run of record.
type checker struct {
	Options
	git reviewgit.Repo
	// formErrors are the errors that are a mistake in how a report was
	// written, not a contradiction of git or of the contract. A step whose
	// errors are all of this kind is refused and nothing is recorded, so the
	// report can be corrected and recorded again.
	formErrors map[string]bool
	// warnings are what a recorded step noticed without refusing it.
	warnings []string
	// repo and repoErr are the one lookup of the checkout's own repository a
	// run makes.
	repo, repoErr string
	repoRead      bool
}

func newChecker(o Options) *checker {
	if o.Stdout == nil {
		o.Stdout = io.Discard
	}
	if o.Stderr == nil {
		o.Stderr = io.Discard
	}
	return &checker{Options: o, git: reviewgit.Repo{Dir: o.Dir}, formErrors: map[string]bool{}}
}

// form records message as an error in how the report was written.
func (c *checker) form(errs *[]string, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	*errs = append(*errs, msg)
	c.formErrors[msg] = true
}

// allForm reports whether errs holds errors and every one is a form error.
func (c *checker) allForm(errs []string) bool {
	if len(errs) == 0 {
		return false
	}
	for _, e := range errs {
		if !c.formErrors[e] {
			return false
		}
	}
	return true
}

// errReported is a step that was refused or marked unreliable and has
// already written its own account to stderr.
var errReported = errors.New("the step was refused or is unreliable")

// finish turns a command's outcome into its exit status. A refusal prints
// `refused:` and its reason and exits 1, as does a step that reported its own
// failure; any other error is returned for the caller to report.
func (c *checker) finish(err error) (int, error) {
	if errors.Is(err, errReported) {
		return 1, nil
	}
	return ledgerdoc.Finish(c.Stderr, err)
}

// readDoc returns what path holds. A file that cannot be read or parsed is
// refused.
func (c *checker) readDoc(path string) (any, error) {
	full := path
	if !filepath.IsAbs(full) && c.Dir != "" {
		full = filepath.Join(c.Dir, full)
	}
	data, err := os.ReadFile(full) // #nosec G304 -- a review, report or verdicts document the invoker named on the command line
	if err == nil {
		var doc any
		if doc, err = ledgerdoc.ParseJSON(data); err == nil {
			return doc, nil
		}
	}
	return nil, ledgerdoc.Refuse("%s: %v", path, err)
}

// readJSON returns what path holds under key, of whatever type. A file that
// cannot be read or parsed is refused; what it holds is judged by shaped.
func (c *checker) readJSON(path, key string) (any, error) {
	doc, err := c.readDoc(path)
	if err != nil {
		return nil, err
	}
	if m, ok := doc.(obj); ok {
		return m[key], nil
	}
	return nil, nil
}

// supersede marks superseded every dismissal awaiting the check whose
// fingerprint has a later entry that ends fixed. The fix replaced it, so it no
// longer stands: a check of it would judge a decision nothing acts on, and an
// overturn would ask for a fix that has already landed. Every step that
// records runs it, so the stored ledger holds the marking.
func supersede(ledger *reviewloop.Ledger) {
	entries := ledger.Entries()
	updates := map[int]obj{}
	for _, n := range ledger.AwaitingCheck() {
		if fixedLater(entries[n+1:], entries[n]["fingerprint"]) {
			updates[n] = obj{"dismissal_check": "superseded"}
		}
	}
	ledger.ApplyVerdicts(updates)
}

// fixedLater reports whether an entry of later ends fixed under fingerprint.
func fixedLater(later []obj, fingerprint any) bool {
	for _, l := range later {
		if l["fingerprint"] == fingerprint && l["outcome"] == "fixed" {
			return true
		}
	}
	return false
}

// RecordOptions name a step's documents. A pass is recorded from Findings, the
// Dismissal check from Verdicts; exactly one is given.
type RecordOptions struct {
	Phase    string
	Findings string
	Verdicts string
	Report   string
}

// Record checks the open step's report against git and records it in the
// ledger. A report that does not hold together is refused with nothing
// recorded (exit 1, `refused:`); a step that contradicts git or the contract
// marks the ledger unreliable (exit 1, `triage unreliable:`).
func Record(o Options, r RecordOptions) (int, error) {
	c := newChecker(o)
	return c.finish(c.record(r))
}

func (c *checker) record(r RecordOptions) error {
	ledger, lost, err := reviewloop.Load(c.Dir, r.Phase)
	if err != nil {
		return err
	}
	if ledger == nil {
		if lost == "" {
			lost = "absent"
		}
		return ledgerdoc.Refuse("no ledger to record into (%s)", lost)
	}
	open, ok := ledger.Open()
	if !ok {
		return ledgerdoc.Refuse("no step is open: run begin first")
	}
	if (r.Findings != "") == (r.Verdicts != "") {
		return ledgerdoc.Refuse("give exactly one of --findings (a pass) or --verdicts (the check)")
	}
	want := "check"
	if r.Findings != "" {
		want = "pass"
	}
	if open.Step != want {
		return ledgerdoc.Refuse("the open step is a %s, not a %s", open.Step, want)
	}
	var errs []string
	if want == "pass" {
		errs, err = c.recordPass(ledger, open, r)
	} else {
		errs, err = c.recordCheck(ledger, open, r)
	}
	if err != nil {
		return err
	}
	if c.allForm(errs) {
		fmt.Fprintln(c.Stderr, "refused: the report does not hold together; nothing was recorded and the step is still open.")
		fmt.Fprintln(c.Stderr, "Correct the report and run record again:")
		for _, e := range errs {
			fmt.Fprintln(c.Stderr, "  - "+e)
		}
		return errReported
	}
	if len(errs) > 0 {
		ledger.MarkUnreliable(fmt.Sprintf("%s %d: %s", want, open.Pass, strings.Join(errs, "; ")))
		if err := ledger.Save(); err != nil {
			return err
		}
		fmt.Fprintln(c.Stderr, "triage unreliable:")
		for _, e := range errs {
			fmt.Fprintln(c.Stderr, "  - "+e)
		}
		return errReported
	}
	ledger.ClearOpen()
	if err := ledger.Save(); err != nil {
		return err
	}
	for _, w := range c.warnings {
		fmt.Fprintln(c.Stderr, "warning: "+w)
	}
	var extra obj
	if len(c.warnings) > 0 {
		extra = obj{"warnings": ledgerdoc.StrsToAny(c.warnings)}
	}
	out, err := ledger.Summary(extra)
	if err != nil {
		return err
	}
	return ledgerdoc.Print(c.Stdout, out)
}
