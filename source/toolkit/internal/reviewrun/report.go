package reviewrun

import (
	"fmt"
	"strings"
)

// Report is what one run produced, or why it produced nothing.
//
// The findings are unexported and reachable only through Findings, which
// returns availability alongside them. A caller cannot read an empty slice as
// "this run found nothing" without also being handed the answer to "did this
// run answer at all" — which is the same shape review.Count makes for a
// number that is unknown rather than low, and for the same reason: a review
// reporting nothing looks exactly like a clean review, and a clean review is
// what unblocks approval.
type Report struct {
	// Available reports whether the run answered.
	Available bool
	// Reason says why it did not, and is empty when it did.
	Reason string
	// Blocked reports that the run's provider declined to serve the
	// credential rather than attempting and failing — the one outcome a
	// caller may route around by trying a different provider. False for
	// every other reason a run did not answer.
	Blocked bool
	// Missing reports that the run's provider could not be started on this
	// machine at all, so nothing was attempted. A different provider can fix
	// it, as it can a Block, but unlike a Block it never keeps a review off
	// the pull request: a missing binary is a setup problem somebody has to
	// see.
	Missing bool
	// Refused counts the findings the run filed and agtk refused for stating
	// no failure scenario or quoting no evidence. Carried whether or not the run answered: a run
	// whose every finding was refused did not answer, and how many it filed
	// is the account of why.
	Refused int
	// Attacks are the attacks the run says it tried, one line each, and how
	// each ended. Carried beside the findings rather than in place of them: a
	// run that filed nothing is a clean review only through this list, which
	// says what was tried and why it failed.
	Attacks []string

	findings []Finding
}

// Answered builds a Report for a run that produced findings.
func Answered(findings []Finding) Report {
	return Report{Available: true, findings: findings}
}

// Unavailable builds a Report for a run that could not answer.
func Unavailable(format string, args ...interface{}) Report {
	return Report{Reason: fmt.Sprintf(format, args...)}
}

// Blocked builds a Report for a run whose provider declined to serve the
// credential — a quota exhausted or a credential rejected — rather than
// attempting the run and failing at it.
func Blocked(format string, args ...interface{}) Report {
	return Report{Reason: fmt.Sprintf(format, args...), Blocked: true}
}

// Missing builds a Report for a run whose provider could not be started on
// this machine — its binary is not on PATH, or is absent, empty, a directory
// or not executable — so nothing was attempted.
func Missing(format string, args ...interface{}) Report {
	return Report{Reason: fmt.Sprintf(format, args...), Missing: true}
}

// Findings returns what the run reported and whether it reported at all.
//
// The bool is not ignorable at a call site that wants the slice, which is the
// whole point: `len(r.Findings()) == 0` on an outage would read as a clean
// review.
func (r Report) Findings() ([]Finding, bool) {
	if !r.Available {
		return nil, false
	}
	return r.findings, true
}

// Count is how many findings the run reported, and is meaningful only for a
// run that answered.
func (r Report) Count() int {
	if !r.Available {
		return 0
	}
	return len(r.findings)
}

// String renders the report's availability, for a status line.
func (r Report) String() string {
	if r.Available {
		return fmt.Sprintf("%d findings", len(r.findings))
	}
	return "could not answer: " + r.Reason
}

// Review is everything one `agtk code-review run` produced.
type Review struct {
	// Panel is the panel that ran.
	Panel string
	// Manifest names which manifest was read.
	Manifest string
	// Range is what the change was measured over.
	Range string
	// Base is the resolved commit the change is measured against.
	Base string
	// OriginBase is the resolved commit each finding's origin was judged
	// against.
	OriginBase string
	// RulesBase is the resolved commit the rules were read at on a change
	// compared with an unmerged branch, and is empty otherwise.
	RulesBase string
	// Since is the head of the earlier complete review a pull request
	// re-review read on from, and is empty when the review read the whole
	// change. It is what the posted marker records, so approval can walk back
	// to the review that read the rest.
	Since string

	// Findings are what survived the judge, in report order. On a panel with
	// no judge they are what survived suppression and validation, folded by
	// foldOverlapping.
	Findings []Finding
	// Good is what the judge thought was done well, and is empty on a panel
	// with no judge.
	Good []string

	// Reports is every run that was made, keyed by the label it was made
	// under, in the order they were scheduled.
	Reports []RunReport
	// Skipped lists what the review root does not hold.
	Skipped []Skipped
	// Notes names the Review notes that applied, the Stacks' before the
	// repo's own.
	Notes []string
	// StackNotes names each Stack's note among them with the Stack it came
	// from and the commit that Stack is pinned at.
	StackNotes []AppliedStackNote
	// MissingIncludes names documents an applied note includes that the
	// origin base does not hold, each with the note that includes it. A repo
	// that believes it is being held to its own rules and is not needs to be
	// told.
	MissingIncludes []string
	// DiscardedIDs are ids the judge returned that agtk did not issue.
	DiscardedIDs []string
	// ReattachedIDs are prompt-injection findings the judge dropped and agtk
	// put back. The judge narrows freely everywhere else; this is the one
	// category it may not decide, so a run that exercised the carve-out says
	// so rather than presenting the set as the judge's own.
	ReattachedIDs []string
	// ReattachedUnverifiedIDs are unverified findings the judge neither kept
	// nor merged into a finding it kept, which agtk put back as they stood.
	// The judge may merge an unverified finding but never drop it.
	ReattachedUnverifiedIDs []string
	// Validates reports whether the panel asked for its findings to be put to
	// a validator in this review's context. A panel that set `validate:
	// false`, or a local review of a panel that leaves it unset, did not ask,
	// and its unchecked findings are what it asked for rather than a gap.
	Validates bool
	// Validated is true only when a validator ran and answered for the
	// candidate findings, or when there was nothing to put to one. False means
	// the findings below were not checked, whether the panel does not validate
	// or every validator run failed to answer, and a report that presents them
	// has to say so.
	Validated bool
	// DroppedByValidator counts candidate findings a validator rejected.
	DroppedByValidator int
	// Rejected are the candidate findings a validator rejected, each carrying
	// the verdict whose reason is the validator's disproof. Kept rather than
	// only counted, so a reader can check the disproof against the failure
	// scenario it answers.
	Rejected []Finding
	// Threads is what the pull request already carried, or why that could not
	// be read. A local review reads none, and says so the same way.
	Threads Threads
	// Suppressed are the findings an existing thread already carries, which
	// are therefore not posted. Kept rather than counted, because a run that
	// posts nothing has to be able to say what it withheld and why.
	Suppressed []Suppression
	// Reported is every finding this review still reports, the withheld,
	// merged and dropped ones included, and whether the review vouches that
	// the list is whole. A finding an earlier review posted counts as fixed
	// only by its absence from this list, never from Findings.
	Reported Reported
	// CostUSD is what the whole review spent, and is zero when no provider
	// reported a cost.
	CostUSD float64

	// Available reports whether the review reached a verdict at all. No
	// reviewer answering, or a failing judge on a panel that has one, makes it
	// false; a failing reviewer only makes it partial.
	Available bool
	// Reason says why it did not, and is empty when it did.
	Reason string
	// Blocked reports that the review stayed unavailable because every
	// provider it could try declined to serve the credential — the one
	// unavailable reason a caller posts nothing for, rather than surfacing
	// visibly like an ordinary failure.
	Blocked bool
	// FallbackFrom names the panel this review's own Panel was tried in
	// place of, after every run on it that did not answer was blocked or
	// found its provider missing. Empty when no fallback was attempted.
	FallbackFrom string

	// injectedCarry holds this run's own prompt-injection candidates, kept
	// once validation clears them whether or not the judge went on to
	// answer. A fallback that reaches a verdict on a different panel splices
	// these into its own Findings by Fingerprint, so an injection the first,
	// blocked panel's reviewers already caught cannot be silently absent
	// from a review that ends up looking clean — the conversion ADR 0007
	// and ADR 0008 exist to prevent, reopened at the one seam this feature
	// adds between the reviewer that catches an injection and the judge
	// that would otherwise re-attach it.
	injectedCarry []Finding
	// omittedByJudge counts the findings the judge neither kept nor merged.
	omittedByJudge int
}

// RunReport is one Runner's outcome, for the review record.
type RunReport struct {
	// Label names the run: the reviewer's manifest name, plus an instance
	// number when the panel's quorum is above one.
	Label string
	// Role is what the run was: reviewer, validator or judge.
	Role string
	// Provider and Model are what actually ran.
	Provider string
	Model    string
	// Report is what it produced, or why it produced nothing.
	Report Report
	// CostUSD is what the run spent.
	CostUSD float64
	// Panel is the name of the panel this run was scheduled under. A
	// fallback's Reports holds runs from two different panels — the one it
	// replaced and its own — and Superseded needs to tell which is which:
	// a block on the panel that got replaced is the reason the fallback ran,
	// but a block on the fallback panel's own attempt is a gap in it, however
	// the two got merged into one slice.
	Panel string
}

// Roles a run is made in.
const (
	RoleReviewer  = "reviewer"
	RoleValidator = "validator"
	RoleJudge     = "judge"
)

// Partial reports whether a real gap remains: some run neither answered nor
// was covered by a successful fallback. A review that reached a verdict on
// three reviewers out of four is still a verdict, and the person reading it
// has to be told which quarter is missing — but a fallback a manifest
// declared is the operator saying the substitute is acceptable, so the panel
// that actually answered is what completeness is measured against, not the
// one it replaced. Defined in terms of Superseded rather than alongside it,
// so there is exactly one place that decides what counts as a gap: this is
// what reviewMarker's Complete and the JSON `partial` field both read.
func (r *Review) Partial() bool {
	_, missing := r.Superseded()
	return len(missing) > 0
}

// Unanswered lists the runs that could not answer.
func (r *Review) Unanswered() []RunReport {
	var out []RunReport
	for _, run := range r.Reports {
		if !run.Report.Available {
			out = append(out, run)
		}
	}
	return out
}

// Superseded lists the blocked or missing-provider runs a fallback already
// answered for, and missing lists whatever is unanswered beyond that.
//
// The blocks and missing providers that triggered FallbackFrom were, by
// construction, every unanswered run on the panel it replaced (Run's
// unansweredCause check) — so once the fallback panel itself has a verdict,
// those runs are not a gap in this review, they are the reason it ran on a
// different panel. Presenting them with the same "this review is partial"
// alarm as a run that is still actually missing would say the retry did not
// work when it did; a reader that saw that once is a reader who no longer
// trusts the review ran at all. A run left
// unanswered for an ordinary reason, or on the fallback panel's own attempt,
// is still a real gap and keeps the full treatment.
func (r *Review) Superseded() (superseded, missing []RunReport) {
	for _, run := range r.Unanswered() {
		if r.Available && r.FallbackFrom != "" && run.Panel == r.FallbackFrom &&
			(run.Report.Blocked || run.Report.Missing) {
			superseded = append(superseded, run)
			continue
		}
		missing = append(missing, run)
	}
	return superseded, missing
}

// FallbackCause names why FallbackFrom's panel was replaced: "blocked",
// "missing", or "blocked and missing" when its unanswered runs held both. It
// is empty when no fallback was attempted.
//
// It reads Reports itself rather than going through Superseded, which lists
// nothing when the fallback panel did not answer either — the cause is still
// true, and still worth naming, on a review that stayed unavailable.
func (r *Review) FallbackCause() string {
	if r.FallbackFrom == "" {
		return ""
	}
	var blocked, missing bool
	for _, run := range r.Unanswered() {
		if run.Panel != r.FallbackFrom {
			continue
		}
		blocked = blocked || run.Report.Blocked
		missing = missing || run.Report.Missing
	}
	switch {
	case blocked && missing:
		return "blocked and missing"
	case missing:
		return "missing"
	default:
		return "blocked"
	}
}

// Silent lists the reviewers that answered and had no opinion.
//
// They get their own line in the report rather than being absent from it: a
// reviewer that ran and found nothing and a reviewer that never ran are the
// same shape in a table that only lists findings, and they mean opposite
// things.
func (r *Review) Silent() []RunReport {
	var out []RunReport
	for _, run := range r.Reports {
		if run.Role == RoleReviewer && run.Report.Available && run.Report.Count() == 0 {
			out = append(out, run)
		}
	}
	return out
}

// Counts returns how many surviving findings carry each severity.
func (r *Review) Counts() map[Severity]int {
	counts := map[Severity]int{}
	for _, f := range r.Findings {
		counts[f.Severity]++
	}
	return counts
}

// Refused is how many findings the reviewers filed and agtk refused for
// stating no failure scenario or quoting no evidence, across every run.
func (r *Review) Refused() int {
	n := 0
	for _, run := range r.Reports {
		n += run.Report.Refused
	}
	return n
}

// runsMade is how many runs the review made.
func (r *Review) runsMade() int { return len(r.Reports) }

// Record renders the review record: what ran, what did not answer, and what it
// cost.
func (r *Review) Record() string {
	var b strings.Builder
	fmt.Fprintf(&b, "panel %s, %d runs", r.Panel, r.runsMade())
	superseded, missing := r.Superseded()
	if n := len(missing); n > 0 {
		fmt.Fprintf(&b, ", %d could not answer", n)
	}
	var blocked, absent int
	for _, run := range superseded {
		if run.Report.Missing {
			absent++
		} else {
			blocked++
		}
	}
	if blocked > 0 {
		fmt.Fprintf(&b, ", %d blocked and answered by the fallback", blocked)
	}
	if absent > 0 {
		fmt.Fprintf(&b, ", %d with a missing provider and answered by the fallback", absent)
	}
	if n := r.Refused(); n > 0 {
		fmt.Fprintf(&b, ", %d refused for stating no failure scenario or quoting no evidence", n)
	}
	if r.DroppedByValidator > 0 {
		fmt.Fprintf(&b, ", %d dropped by a validator", r.DroppedByValidator)
	}
	if n := len(r.Suppressed); n > 0 {
		fmt.Fprintf(&b, ", %d already on the pull request", n)
	}
	if n := len(r.Notes); n > 0 {
		fmt.Fprintf(&b, ", %d review notes applied", n)
	}
	if r.CostUSD > 0 {
		fmt.Fprintf(&b, ", $%.4f", r.CostUSD)
	}
	return b.String()
}
