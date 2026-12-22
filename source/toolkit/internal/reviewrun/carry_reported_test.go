package reviewrun

import (
	"slices"
	"testing"
)

// A later review reads a finding's absence from the reported list as evidence
// that it was fixed, so a carried finding is on the list whether or not the
// panel reported it too, at the more serious severity.
func TestACarriedFindingIsStillReported(t *testing.T) {
	panel := Finding{Path: "a.go", Category: "correctness", Issue: "seen by both", Evidence: "x := 1", Severity: SeverityAmber}
	both, only := panel, Finding{Path: "b.go", Category: "correctness", Issue: "carried only", Evidence: "y := 2", Severity: SeverityAmber}
	both.Severity = SeverityRed
	both.Carried, only.Carried = &Carried{Outcome: "carried"}, &Carried{Outcome: "unfixed"}

	r := &Review{Available: true, Findings: []Finding{panel}}
	r.Reported = Reported{Findings: []ReportedFinding{{Fingerprint: panel.Fingerprint(), Severity: SeverityAmber}}, Vouched: true}
	r.Carry([]Finding{both, only})

	want := []ReportedFinding{{Fingerprint: panel.Fingerprint(), Severity: SeverityRed}, {Fingerprint: only.Fingerprint(), Severity: SeverityAmber}}
	if !slices.Equal(r.Reported.Findings, want) {
		t.Errorf("the review reports %v, want %v", r.Reported.Findings, want)
	}
}
