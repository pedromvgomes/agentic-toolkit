// Package triagecheck is the triage contract's checker behind
// `agtk code-review triage record`: it checks a triage step against git before
// it is recorded in the review loop's ledger, which reviewloop keeps.
//
// The triager's report is prose from a model, so nothing in it is taken on its
// word: every fix must be a commit in the step's range, every commit in that
// range must be a reported fix or be named in the report's other_commits with
// the reason it is there, every dismissal must cite lines that exist at
// HEAD, and a prompt-injection finding is never dismissed: it is left for a
// person. A finding decided worth fixing cites what reaches its scenario
// (reachable_by) and says who loses what (loses); one that is not is dismissed
// with not_worth_fixing and why, whatever its harm. It also lists the unlikely
// conditions its scenario depends on (needs), empty for normal use: with two or
// more of them it is fixed only when its harm is security or data or its owner
// answered about it, and is otherwise dismissed on those conditions. Record is
// the only writer of a recorded step, so the ledger never holds a step that
// failed those checks. A fix whose commit touches neither the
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
// A GREEN remark is not triaged: it takes no decision, is never deferred,
// dismissed or checked, and never keeps the phase running. A pass records each
// remark its review reported, once per fingerprint, as an entry with no
// decision that ends left unless the report says otherwise: fixed, naming a
// commit of the step's range that is held as any fix commit is, or noted. A
// report entry that gives a remark a decision is refused.
//
// A RED or AMBER finding the owner has decided to live with, of either origin,
// is accepted. A GREEN remark is not triaged and a prompt-injection finding is
// only ever left for a person, so neither is accepted. An acceptance is recorded
// in the pass that decides the finding and stands for the rest of the phase: a
// later pass's finding of the same risk, under any fingerprint, is dismissed by
// naming the accepted one in same_as, while the code its evidence cites is
// unchanged since and the finding is no more severe. The owner records the acceptance with `agtk code-review accept`,
// which is not pre-approved and so prompts; a pass's accept decision for a
// fingerprint the ledger holds no such acceptance of is refused, recording
// nothing, and the step can be recorded again once the owner has accepted it.
// The record raises the bar and leaves an audit trail, but it is trust-based:
// anything that can write the ledger file can add one. The entry
// gives the decision (reason), the failure scenario that remains (risk), and
// an open issue of the repository under review that carries the fix, or none
// (tracked). The owner's words it quotes (accepted_by) are the triager's text
// and establish nothing. An accepted finding never stalls the phase, and the
// Dismissal check does not judge it.
//
// A finding that lands on the lines an earlier fix of the phase wrote is that
// fix's: the first is corrected by a plain fix, and the next one in the chain
// is fixed only by a redesign (redesign: true), a fresh run that replaces every
// attempt. When the redesign fails, or a later finding lands on the chain, the
// finding ends carried in the local phase and asked in the pr phase. It stalls
// nothing and stands: only its fix, the owner's acceptance or the owner's answer
// settles it. The next pass carries an answer out: a finding the owner deferred
// is deferred, and one the owner gave a direction for is fixed as directed or
// ends unfixed or asked, whatever chain it is in. A
// finding that is not worth fixing is dismissed whatever it lands on. A finding
// carried to the pull request after a redesign names the chain that was
// redesigned, which the ledger holds (carried_in): the findings of that
// chain get one more redesign there, together, and then end asked.
//
// The first pass's review document names the origin base every finding's
// origin was judged against (origin_base). The ledger keeps it, and status
// prints it, so a later pass that reviews only fix commits judges origin
// against the same base.
//
// A dismissal that a later fix of its fingerprint, or the owner's acceptance of it,
// replaced is marked superseded when that step is recorded, so the ledger as stored says
// which dismissals stand and nothing that only reads it has to work that out.
//
// A report whose fields do not agree with each other (a decision the outcome
// cannot follow, a missing decision) is refused and the step is not recorded:
// it stays open and the report is corrected and recorded again. An accept
// decision the owner never recorded is noted under refused_acceptances as the
// step is refused.
//
// A report that contradicts git or the contract is rejected: the step stays
// open here too, and holds the violation, HEAD and what the report validly
// judged, which is locked. Each finding stays in the step with its severity,
// category and origin, each harm other than none, each list of needs, with a
// harm of none beside two or more, and each Dismissal check verdict stays as
// first given, and a finding that was not dismissed is never dismissed, unless
// its needs refused its fix and are the ground; a report that changes one of these is rejected for it. What a
// report says was done is not locked. The locks keep a rejected step from
// being triaged again for a different answer. After reviewloop.MaxViolations
// rejected reports, or once commits a rejected one covered have left the
// history, the phase is rejected and no report is recorded into the step.
// Form errors lock nothing and are not counted.
//
// Record and Accept write the ledger through reviewloop, holding the local one's
// lock from the read to the last save.
//
// Git and GitHub are read through the git and gh executables on PATH, run in
// the repository the ledger belongs to.
//
// Contract: pr-review-resolver's references/triage.md. Exit status: 0 the step
// holds (or the command succeeded), 1 the step was not recorded or the command
// refused.
package triagecheck

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewgit"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
)

// Options is where a command runs and writes.
type Options = reviewloop.Options

type obj = ledgerdoc.Obj

var (
	decisions   = []string{"fix", "dismiss", "escalate", "defer", "accept"}
	escalations = []string{"local-fix", "reproduced", "no-repro", "person"}
	outcomes    = []string{"fixed", "dismissed", "unfixed", "left", "deferred", "accepted", "carried", "asked"}
	// A deferred finding is real and is not fixed in this change: an open
	// issue records it. A finding of these severities is deferred only when its
	// origin is preexisting: a RED the change introduced is never deferred.
	deferrableOnlyIfPreexisting = []string{"RED"}
	// Whether a finding's defect was already reachable at the change's base. A
	// finding that carries no origin is introduced: uncertainty never lets a
	// regression the change made be deferred.
	origins = []string{"introduced", "preexisting"}
	// Every issue a finding is deferred to carries deferredLabel and the label
	// of the finding's severity, so the open deferrals of a repository and how
	// much each matters are read off its labels.
	severities = []string{"RED", "AMBER", "GREEN"}
	// What a failure scenario damages if it happens, never discounted by who
	// could make it happen. A no-gain dismissal is judged by this, never by the
	// finding's category: only harm none or security may be dismissed as one,
	// whatever the finding is filed under.
	harms = []string{"none", "security", "data", "silent"}
	// A finding whose scenario needs several unlikely conditions at once is
	// fixed only for a graveHarm, and dismissed on them only for a minorHarm.
	graveHarms = []string{"security", "data"}
	minorHarms = []string{"none", "silent"}
)

const (
	// severalNeeds is how many unlikely conditions close a finding whose harm
	// is minor.
	severalNeeds  = 2
	deferredLabel = "agtk:deferred"
	// trackedByNone is what an accepted finding's tracked names when no issue
	// carries its fix.
	trackedByNone = "none"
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
	// errors are all of this kind is refused and not recorded, so the report
	// can be corrected and recorded again.
	formErrors map[string]bool
	// warnings are what a recorded step noticed without refusing it, and strays
	// the one of them its ledger does not hold: the untracked files of this
	// worktree, which no other clone has.
	warnings []string
	strays   []string
	// repo and repoErr are the one lookup of the checkout's own repository a
	// run makes.
	repo, repoErr string
	repoRead      bool
	// issues is each issue a run has read through gh, by lower-cased
	// repository and number.
	issues map[string]issueRead
	// acceptances is the owner's latest acceptance the ledger holds of each
	// fingerprint, read when a pass is recorded.
	acceptances map[string]reviewloop.Acceptance
	// open is the step a pass is recorded into; an acceptance recorded before
	// it started does not hold for it.
	open reviewloop.OpenStep
	// decided is what the pass being recorded decides, by fingerprint.
	decided map[string]obj
	// unrecordedAcceptances is each fingerprint a pass claimed accepted that
	// the ledger holds no owner's acceptance of recorded while the step was
	// open, in the order it was judged.
	unrecordedAcceptances []string
	// answered is the owner's answers the pass being recorded carries out, by
	// fingerprint.
	answered map[string]reviewloop.Answer
	// ledger is the phase's ledger, whose fix chains say what fixes a finding,
	// and handedOn the outcome the phase gives one no further fix is tried on.
	ledger   *reviewloop.Ledger
	handedOn string
	// locks is what the step's documents fix if the report is rejected, and
	// findings the findings a pass was to decide, by fingerprint: a rejected
	// step leaves every one of them undecided.
	locks    reviewloop.Locks
	findings map[string]obj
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

// errReported is a step that was not recorded and has already written its own
// account to stderr.
var errReported = errors.New("the step was not recorded")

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

// readObj returns the object path holds, and nil when it holds anything else.
// A file that cannot be read or parsed is refused; what a key of it holds is
// judged by shaped.
func (c *checker) readObj(path string) (obj, error) {
	doc, err := c.readDoc(path)
	if err != nil {
		return nil, err
	}
	m, _ := doc.(obj)
	return m, nil
}

// supersede marks superseded every dismissal awaiting the check whose
// fingerprint has a later triaged entry that ends fixed or accepted: a remark swept
// under the same fingerprint closes no dismissed finding. Neither leaves the
// dismissal standing: a check of it would judge a decision nothing acts on, and an
// overturn would ask for a fix that has already landed, or for one of code the
// owner decided to leave. Every step that
// records runs it, so the stored ledger holds the marking.
func supersede(ledger *reviewloop.Ledger) {
	entries := ledger.Entries()
	updates := map[int]obj{}
	for _, n := range ledger.AwaitingCheck() {
		if settledLater(entries[n+1:], entries[n]["fingerprint"]) {
			updates[n] = obj{"dismissal_check": "superseded"}
		}
	}
	ledger.ApplyVerdicts(updates)
}

// settledLater reports whether a triaged entry of later ends fixed, or accepted by
// the owner, under fingerprint.
func settledLater(later []obj, fingerprint any) bool {
	for _, l := range later {
		if l["fingerprint"] == fingerprint && (l["outcome"] == "fixed" || l["outcome"] == "accepted") && !reviewloop.Remark(l) {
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
// ledger. A report that does not hold together is refused and the step is not
// recorded (exit 1, `refused:`), and neither is one that contradicts git or the
// contract, which the ledger also counts and locks. Both leave the step open
// for a corrected report. A phase that is rejected, by this report or before
// it, records nothing (exit 1, `triage rejected:`). An acceptance a report
// claims that the owner never recorded is noted under refused_acceptances
// either way. A step of the pr phase is recorded only while HEAD is the branch's
// head on GitHub: a commit another clone cannot fetch would read there as one the
// branch lost. The local ledger's lock is held from the read to the last save.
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
	defer ledger.Release()
	if err := ledger.Current(); err != nil {
		return err
	}
	c.ledger, c.handedOn = ledger, reviewloop.HandedOn(r.Phase)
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
	rejected, err := ledger.Rejected()
	if err != nil {
		return err
	}
	if rejected != nil {
		return c.reportRejected(rejected)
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
	noted, err := c.noteRefusedAcceptances(ledger, open)
	if err != nil {
		return err
	}
	if c.allForm(errs) {
		if noted {
			if err := ledger.Save(); err != nil {
				return err
			}
		}
		return c.reportRefused("the report does not hold together; the step was not recorded and is still open.",
			"Correct the report and run record again:", errs)
	}
	if len(errs) > 0 {
		return c.reject(ledger, errs)
	}
	ledger.ClearOpen()
	if err := ledger.Save(); err != nil {
		return err
	}
	warnings := slices.Concat(c.warnings, c.strays)
	for _, w := range warnings {
		fmt.Fprintln(c.Stderr, "warning: "+w)
	}
	var extra obj
	if len(warnings) > 0 {
		extra = obj{"warnings": ledgerdoc.StrsToAny(warnings)}
	}
	out, err := ledger.Summary(extra)
	if err != nil {
		return err
	}
	return ledgerdoc.Print(c.Stdout, out)
}

// reject records errs in the open step as a rejected report's violations, with
// what the report locks, and says whether the step takes a corrected one.
func (c *checker) reject(ledger *reviewloop.Ledger, errs []string) error {
	head, err := c.git.Head()
	if err != nil {
		return err
	}
	ledger.RejectReport(errs, head, c.locks, c.findings)
	rejected, err := ledger.Rejected()
	if err != nil {
		return err
	}
	if err := ledger.Save(); err != nil {
		return err
	}
	if rejected != nil {
		return c.reportRejected(rejected)
	}
	return c.reportRefused(fmt.Sprintf("the report contradicts git or the contract; the step was not recorded and is still open. "+
		"The phase is rejected at %d such reports.", reviewloop.MaxViolations),
		"Correct what is wrong, keep every other judgement as it was given, and run record again:", errs)
}

// reportRefused writes why a step was not recorded and that it takes another
// report.
func (c *checker) reportRefused(why, retry string, errs []string) error {
	fmt.Fprint(c.Stderr, "refused: "+why)
	if len(c.unrecordedAcceptances) > 0 {
		fmt.Fprint(c.Stderr, " Each acceptance the owner never recorded is noted under refused_acceptances.")
	}
	fmt.Fprintln(c.Stderr)
	fmt.Fprintln(c.Stderr, retry)
	for _, e := range errs {
		fmt.Fprintln(c.Stderr, "  - "+e)
	}
	return errReported
}

// reportRejected writes that the phase is rejected and every violation that
// led there. It asks for the owner and names no command, so the session
// reading it is not handed a way past the rejection.
func (c *checker) reportRejected(r *reviewloop.Rejection) error {
	fmt.Fprintf(c.Stderr, "triage rejected: %s. The owner decides what happens to the step: ask them.\n", r.Reason)
	for _, e := range r.Errors() {
		fmt.Fprintln(c.Stderr, "  - "+e)
	}
	return errReported
}

// noteRefusedAcceptances notes in the ledger, under refused_acceptances, each
// fingerprint the step claimed accepted with no owner's acceptance in the
// ledger, at the current HEAD, and reports whether it noted any. The note
// leaves the open step as it is: the step is still unrecorded.
func (c *checker) noteRefusedAcceptances(ledger *reviewloop.Ledger, open reviewloop.OpenStep) (noted bool, err error) {
	if len(c.unrecordedAcceptances) == 0 {
		return false, nil
	}
	head, err := c.git.Head()
	if err == nil {
		noted = ledger.NoteRefusedAcceptances(c.unrecordedAcceptances, head, open.Pass)
	}
	return noted, err
}
