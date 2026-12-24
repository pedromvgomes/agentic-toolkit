package reviewrun

import (
	"fmt"
	"slices"
	"strings"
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

// A finding both report stays one, wherever the panel listed it, and one only the
// earlier review reported takes its place by severity.
func TestACarriedFindingJoinsThePanelsFindings(t *testing.T) {
	of := func(path string, s Severity, c *Carried) Finding {
		return Finding{Path: path, Category: "correctness", Evidence: "x := 1", Severity: s, Carried: c}
	}
	history := &Carried{Outcome: "carried"}
	r := &Review{Available: true, Findings: []Finding{of("a.go", SeverityAmber, nil), of("b.go", SeverityAmber, nil), of("c.go", SeverityAmber, nil)}}
	r.Carry([]Finding{of("a.go", SeverityGreen, history), of("c.go", SeverityRed, history), of("d.go", SeverityRed, history)})

	var got []string
	for _, f := range r.Findings {
		got = append(got, fmt.Sprintf("%s %s %v", f.Path, f.Severity, f.Carried != nil))
	}
	want := []string{"c.go RED true", "d.go RED true", "a.go AMBER true", "b.go AMBER false"}
	if !slices.Equal(got, want) {
		t.Errorf("the review holds %q, want %q", got, want)
	}
}

// Of the lines that hold the quote, the finding goes to the nearest, and to the
// first of two as near.
func TestAFindingMovesToTheNearestLineThatHoldsItsQuote(t *testing.T) {
	for _, c := range []struct {
		held  []int
		start int
	}{{[]int{4, 7}, 4}, {[]int{3, 7}, 3}, {[]int{1, 7}, 7}, {[]int{5, 6}, 5}, {nil, 5}} {
		lines := slices.Repeat([]string{"other"}, 9)
		for _, n := range c.held {
			lines[n-1] = "x := 1"
		}
		start, end := 5, 6
		got := Finding{Evidence: "x := 1", StartLine: &start, EndLine: &end}.At(strings.Join(lines, "\n"))
		if *got.StartLine != c.start || *got.EndLine != c.start+1 {
			t.Errorf("held on %v, the finding is on %d-%d, want it to start on %d", c.held, *got.StartLine, *got.EndLine, c.start)
		}
	}
}
