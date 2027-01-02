package reviewloop

import (
	"slices"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewgit"
)

// openAt is what the local phase leaves open for pull request pr, as
// fingerprint and outcome.
func (r *repo) openAt(pr int) []string {
	r.t.Helper()
	found, lost, err := OpenFindings(r.dir, "feat", r.head(), pr)
	if err != nil || lost != "" {
		r.t.Fatalf("the open findings were not read: %v %q", err, lost)
	}
	var out []string
	for _, f := range found {
		out = append(out, f.Fingerprint+" "+f.Outcome)
	}
	return out
}

func checkedBy(e obj, verdict string) obj {
	e["dismissal_check"] = verdict
	return e
}

// What was settled stays behind: a fix, the owner's acceptance, and a dismissal
// or deferral the check agreed with. A dismissal no check reached settles
// nothing, and neither does one of a finding whose redesign failed.
func TestOnlyWhatTheLocalPhaseLeftUnsettledIsOpen(t *testing.T) {
	r := newRepo(t)
	if got := r.openAt(7); got != nil {
		t.Errorf("a branch with no ledger leaves %v open", got)
	}
	r.mustBegin("pass")
	r.recordStep([]obj{
		finding(1, "accepted", "RED", "accept", "accepted"),
		checkedBy(finding(1, "agreed", "RED", "dismiss", "dismissed"), "agree"),
		checkedBy(finding(1, "deferred", "AMBER", "defer", "deferred"), "agree"),
		finding(1, "carried", "RED", "fix", "carried"),
		finding(1, "carried-then-fixed", "RED", "fix", "carried"),
		finding(1, "unchecked", "RED", "dismiss", "dismissed"),
		finding(1, "unfixed", "RED", "fix", "unfixed"),
	}, nil, nil)
	r.editEntries(finding(2, "carried-then-fixed", "RED", "fix", "fixed"),
		checkedBy(finding(2, "carried", "RED", "dismiss", "dismissed"), "agree"))

	want := []string{"carried carried", "unchecked undecided", "unfixed unfixed"}
	if got := r.openAt(7); !slices.Equal(got, want) {
		t.Errorf("the phase leaves %v open, want %v", got, want)
	}

	r.git("checkout", "--quiet", "-b", "elsewhere")
	r.handOver(7, "carried", "unchecked", "unfixed")
	if got := r.openAt(7); got != nil {
		t.Errorf("findings handed over to the pull request are still open for it: %v", got)
	}
	if got := r.openAt(8); !slices.Equal(got, want) {
		t.Errorf("another pull request of the branch is left %v, want %v", got, want)
	}
}

// An overturned dismissal is left open for what the check said, not for the
// argument the check refused.
func TestAnOverturnedDismissalIsOpenForTheChecksReason(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	e := checkedBy(finding(1, "a", "RED", "dismiss", "unfixed"), "overturn")
	e["reason"], e["check_reason"] = "one risk", "could not tell the two apart"
	r.recordStep([]obj{e}, nil, nil)
	found, _, err := OpenFindings(r.dir, "feat", r.head(), 7)
	if err != nil || len(found) != 1 || found[0].Reason != "could not tell the two apart" {
		t.Errorf("the finding is left open as %+v (%v), want the check's reason", found, err)
	}
}

// A finding is carried with the commit its review read, a rejected pass's included, for
// an acceptance on the pull request to be compared with.
func TestAnOpenFindingNamesTheCommitItsReviewRead(t *testing.T) {
	r := newRepo(t)
	first := r.mustBegin("pass")["began_at"]
	e := finding(1, "a", "RED", "fix", "unfixed")
	e["finding"] = obj{"fingerprint": "a", "path": "a.go"}
	r.recordStep([]obj{e}, nil, nil)
	r.commit("a.go", 1)
	found, _, err := OpenFindings(r.dir, "feat", r.head(), 7)
	if err != nil || len(found) != 1 || found[0].Finding["reviewed_head"] != first {
		t.Errorf("the finding is left open as %+v (%v), want it read at %v", found, err, first)
	}
	l := newLedger(reviewgit.Repo{}, &fileHome{}, obj{"open": obj{"step": "pass", "pass": int64(2), "head": "two"}})
	if got := l.PassHead(2); got != "two" {
		t.Errorf("the open pass read %q, want two", got)
	}
}

func (r *repo) handOver(pr int, fingerprints ...string) {
	r.t.Helper()
	if err := HandOver(r.dir, "feat", r.head(), pr, fingerprints); err != nil {
		r.t.Fatal(err)
	}
}

// A hand-over settles the findings it names and no other, and adds to the ones
// before it. One to another pull request starts anew.
func TestAHandOverCoversOnlyTheFindingsItNames(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.recordStep([]obj{finding(1, "a", "RED", "fix", "unfixed")}, nil, nil)
	want := func(what string, pr int, open ...string) {
		t.Helper()
		if got := r.openAt(pr); !slices.Equal(got, open) {
			t.Errorf("%s, %v is open for pull request %d, want %v", what, got, pr, open)
		}
	}

	r.handOver(7, "a")
	want("with a handed over", 7)
	r.editEntries(finding(2, "b", "RED", "fix", "unfixed"))
	want("with b opened since", 7, "b unfixed")
	r.handOver(7, "b")
	want("with both handed over", 7)
	r.handOver(8, "b")
	want("with b handed to another", 8, "a unfixed")
	want("with b handed to another", 7, "a unfixed", "b unfixed")
}

// editEntries appends entries to the stored ledger.
func (r *repo) editEntries(entries ...obj) {
	r.t.Helper()
	l, lost, err := Load(r.dir, "local")
	if err != nil || l == nil {
		r.t.Fatalf("the ledger did not load: %v %q", err, lost)
	}
	defer l.Release()
	recorded := l.doc["entries"].([]any)
	for _, e := range entries {
		recorded = append(recorded, e)
	}
	l.doc["entries"] = recorded
	if err := l.Save(); err != nil {
		r.t.Fatal(err)
	}
}
