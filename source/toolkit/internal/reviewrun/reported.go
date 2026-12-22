package reviewrun

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/pedromvgomes/agentic-toolkit/internal/review"
)

// Reported is every finding a review still reports, and whether the review
// vouches that the list is whole.
//
// A later review reads a finding's absence from the list as evidence that it
// was fixed, so the list holds what a reviewer raised and no validator
// disproved, whatever kept it out of Review.Findings: an existing thread, a
// merge, or the judge. The zero value vouches for nothing.
type Reported struct {
	// Findings holds each fingerprint once.
	Findings []ReportedFinding
	// Vouched reports whether the list is whole, so that an absence from it
	// means something.
	Vouched bool
	// Reason says why it is not, and is empty when it is.
	Reason string
}

// ReportedFinding is one finding a review still reports.
type ReportedFinding struct {
	Fingerprint string
	// Severity is the final one of a finding that survived, and the
	// reviewers' own of any other.
	Severity Severity
}

// stillReported lists what one panel still reports: the candidate findings
// raised before anything was withheld, less the ones a validator rejected.
func stillReported(raised, rejected, survivors []Finding) []ReportedFinding {
	disproved := map[string]bool{}
	for _, f := range rejected {
		disproved[f.Fingerprint()] = true
	}
	final := map[string]Severity{}
	for _, f := range survivors {
		final[f.Fingerprint()] = f.Severity
	}
	var out []ReportedFinding
	for _, f := range raised {
		fp := f.Fingerprint()
		if disproved[fp] {
			continue
		}
		severity, survived := final[fp]
		if !survived {
			severity = f.Severity
		}
		out = append(out, ReportedFinding{Fingerprint: fp, Severity: severity})
	}
	return out
}

// mergeReported joins what two panels report, keeping the highest severity of
// a fingerprint both do.
func mergeReported(first, second []ReportedFinding) []ReportedFinding {
	var out []ReportedFinding
	at := map[string]int{}
	for _, set := range [][]ReportedFinding{first, second} {
		for _, f := range set {
			i, seen := at[f.Fingerprint]
			if !seen {
				at[f.Fingerprint] = len(out)
				out = append(out, f)
			} else if f.Severity.Rank() < out[i].Severity.Rank() {
				out[i].Severity = f.Severity
			}
		}
	}
	return out
}

// vouch settles whether the review vouches for what it reports. excluded are
// the changed files no reviewer was given, and code is the reviewed copy.
func (r *Review) vouch(namedPanel bool, excluded []review.ChangedFile, code string) {
	r.Reported.Reason = r.unvouched(namedPanel, excluded, code)
	r.Reported.Vouched = r.Reported.Reason == ""
}

// unvouched says what may be missing from the reported findings, and is empty
// when nothing is.
func (r *Review) unvouched(namedPanel bool, excluded []review.ChangedFile, code string) string {
	switch {
	case !r.Available:
		return "the review reached no verdict"
	case r.Partial():
		return "the review is partial: a run could not answer"
	case r.Since != "":
		return "the review read only what changed since " + r.Since + ", so a finding in code outside that is missing from the list"
	case r.Refused() > 0:
		return fmt.Sprintf("%d finding(s) were refused for stating no failure scenario or quoting no evidence", r.Refused())
	case namedPanel:
		return "the caller named the panel, which may lack the reviewer that found a defect"
	case r.Threads.Reason != "":
		return "the existing threads could not be read, so a file carrying one may have been hidden from the reviewers"
	case r.omittedByJudge > 0 && len(r.Threads.Foldable()) > 0:
		return fmt.Sprintf("the judge was shown open threads and left out %d finding(s), each of which may restate one of them", r.omittedByJudge)
	}
	if path := r.hiddenThreadedFile(excluded, code); path != "" {
		return path + " carries a comment thread and was not shown to the reviewers"
	}
	return ""
}

// hiddenThreadedFile names a file that carries a comment thread and that no
// reviewer saw, or is empty when there is none.
//
// Every thread counts, not only the App's: a relayed run cannot tell whose a
// thread is. An excluded file found neither in the reviewed copy nor among
// what the copy skipped is one the change deletes, and hides nothing.
func (r *Review) hiddenThreadedFile(excluded []review.ChangedFile, code string) string {
	threads, _ := r.Threads.All()
	threaded := map[string]bool{}
	for _, t := range threads {
		threaded[t.Path] = true
	}
	for _, s := range r.Skipped {
		if threaded[s.Path] {
			return s.Path
		}
	}
	for _, f := range excluded {
		// A thread opened before a rename can still hang off the old name.
		if !threaded[f.Path] && (!f.Renamed() || !threaded[f.OldPath]) {
			continue
		}
		if _, err := os.Lstat(filepath.Join(code, filepath.FromSlash(f.Path))); err == nil {
			return f.Path
		}
	}
	return ""
}
