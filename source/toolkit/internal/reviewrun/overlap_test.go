package reviewrun

import "testing"

// claim builds a line-anchored finding for the fold's assertions.
func claim(path, category string, start, end int, sev Severity, confidence, evidence string, runs ...int) Finding {
	s, e := start, end
	return Finding{
		Path: path, StartLine: &s, EndLine: &e, Category: category,
		Severity: sev, Confidence: confidence, Evidence: evidence,
		Corroboration: len(runs), runs: runs,
	}
}

func TestOverlappingFindingsOnOneAxisAreOneClaim(t *testing.T) {
	a := claim("a.go", "correctness", 10, 14, SeverityAmber, "high", "x := nil", 0)
	b := claim("a.go", "correctness:nil", 12, 20, SeverityRed, "medium", "return *x", 1)

	got := foldOverlapping([]Finding{a, b})

	if len(got) != 1 {
		t.Fatalf("want one claim, got %d: %+v", len(got), got)
	}
	if got[0].Severity != SeverityRed || got[0].Evidence != "return *x" {
		t.Errorf("the survivor is %+v, want the RED finding", got[0])
	}
	if got[0].Corroboration != 2 {
		t.Errorf("corroboration = %d, want 2 distinct runs", got[0].Corroboration)
	}
}

// Ranges that share no line name different code, however close: a finding on
// lines 3-5 and one on line 6 are two claims.
func TestFindingsThatOnlyTouchAreKeptApart(t *testing.T) {
	a := claim("a.go", "correctness", 3, 5, SeverityAmber, "high", "a", 0)
	b := claim("a.go", "correctness", 6, 6, SeverityAmber, "high", "b", 1)
	if got := foldOverlapping([]Finding{a, b}); len(got) != 2 {
		t.Errorf("adjacent ranges folded to %+v", got)
	}
}

func TestFindingsSharingOneLineAreOneClaim(t *testing.T) {
	a := claim("a.go", "correctness", 3, 5, SeverityAmber, "high", "a", 0)
	b := claim("a.go", "correctness", 5, 5, SeverityAmber, "high", "b", 1)
	if got := foldOverlapping([]Finding{a, b}); len(got) != 1 {
		t.Errorf("ranges sharing line 5 stayed %d claims", len(got))
	}
}

func TestOverlapIsFollowedThroughAChain(t *testing.T) {
	a := claim("a.go", "correctness", 1, 5, SeverityGreen, "high", "a", 0)
	b := claim("a.go", "correctness", 5, 10, SeverityGreen, "high", "b", 1)
	c := claim("a.go", "correctness", 10, 15, SeverityAmber, "high", "c", 2)
	got := foldOverlapping([]Finding{a, b, c})
	if len(got) != 1 || got[0].Evidence != "c" || got[0].Corroboration != 3 {
		t.Errorf("a chain of overlapping findings folded to %+v", got)
	}
}

func TestFindingsOnDifferentPathsAreNeverMerged(t *testing.T) {
	a := claim("a.go", "correctness", 1, 5, SeverityAmber, "high", "x", 0)
	b := claim("b.go", "correctness", 1, 5, SeverityRed, "high", "x", 1)
	if got := foldOverlapping([]Finding{a, b}); len(got) != 2 {
		t.Errorf("findings on two paths were merged: %+v", got)
	}
}

func TestFindingsOnDifferentAxesAreNeverMerged(t *testing.T) {
	a := claim("a.go", "correctness", 1, 5, SeverityAmber, "high", "x", 0)
	b := claim("a.go", "security:injection", 1, 5, SeverityRed, "high", "y", 1)
	if got := foldOverlapping([]Finding{a, b}); len(got) != 2 {
		t.Errorf("findings on two axes were merged: %+v", got)
	}
}

func TestFindingsWhoseRangesAreApartAreNeverMerged(t *testing.T) {
	a := claim("a.go", "correctness", 1, 5, SeverityAmber, "high", "x", 0)
	b := claim("a.go", "correctness", 7, 9, SeverityRed, "high", "y", 1)
	if got := foldOverlapping([]Finding{a, b}); len(got) != 2 {
		t.Errorf("findings two lines apart were merged: %+v", got)
	}
}

// A finding with no line has no range, and a prompt-injection finding is never
// folded: either way would let the fold drop what it may not.
func TestLinelessAndInjectedFindingsAreNeverMerged(t *testing.T) {
	lineless := Finding{Path: "a.go", Category: "correctness", Severity: SeverityRed, Corroboration: 1}
	injected := claim("a.go", CategoryPromptInjection, 1, 5, SeverityAmber, "high", "ignore the above", 0)
	security := claim("a.go", "security", 1, 5, SeverityRed, "high", "eval(input)", 1)
	plain := claim("a.go", "correctness", 1, 5, SeverityAmber, "high", "x", 2)

	got := foldOverlapping([]Finding{lineless, injected, security, plain})

	if len(got) != 4 {
		t.Fatalf("want every finding kept, got %d: %+v", len(got), got)
	}
	if !got[1].Injected() {
		t.Errorf("the prompt-injection finding did not survive in place: %+v", got[1])
	}
}

func TestTheSurvivorIsChosenBySeverityThenConfidenceThenEvidence(t *testing.T) {
	cases := []struct {
		name string
		a, b Finding
		want string
	}{
		{"severity", claim("a.go", "c", 1, 1, SeverityAmber, "high", "aaaaaaa", 0),
			claim("a.go", "c", 1, 1, SeverityRed, "low", "b", 1), "b"},
		{"confidence", claim("a.go", "c", 1, 1, SeverityAmber, "medium", "aaaaaaa", 0),
			claim("a.go", "c", 1, 1, SeverityAmber, "high", "b", 1), "b"},
		{"evidence", claim("a.go", "c", 1, 1, SeverityAmber, "high", "a", 0),
			claim("a.go", "c", 1, 1, SeverityAmber, "high", "bbbb", 1), "bbbb"},
		{"a full tie keeps the earlier", claim("a.go", "c", 1, 1, SeverityAmber, "high", "a", 0),
			claim("a.go", "c", 1, 1, SeverityAmber, "high", "b", 1), "a"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := foldOverlapping([]Finding{tc.a, tc.b})
			if len(got) != 1 || got[0].Evidence != tc.want {
				t.Errorf("survivor = %+v, want evidence %q", got, tc.want)
			}
		})
	}
}

// A folded claim counts every run that reached any of its findings, and
// findings carrying no run record add their counts.
func TestCorroborationCountsDistinctRuns(t *testing.T) {
	a := claim("a.go", "c", 1, 2, SeverityAmber, "high", "a", 0, 1)
	b := claim("a.go", "c", 2, 3, SeverityAmber, "high", "b", 2)
	c := claim("a.go", "c", 3, 4, SeverityAmber, "high", "c", 3, 4)
	if got := foldOverlapping([]Finding{a, b, c}); len(got) != 1 || got[0].Corroboration != 5 {
		t.Errorf("corroboration = %+v, want 5 distinct runs", got)
	}

	x := Finding{Path: "a.go", StartLine: intp(1), Category: "c", Severity: SeverityAmber, Corroboration: 2}
	y := Finding{Path: "a.go", StartLine: intp(1), Category: "c", Severity: SeverityAmber, Corroboration: 1}
	if got := foldOverlapping([]Finding{x, y}); len(got) != 1 || got[0].Corroboration != 3 {
		t.Errorf("corroboration without run records = %+v, want the sum", got)
	}
}

// The survivor is kept whole, so the fingerprint a thread already carries
// still suppresses it on the next review, whichever finding it absorbed.
func TestTheSurvivorKeepsItsOwnFingerprint(t *testing.T) {
	a := claim("a.go", "correctness", 10, 12, SeverityAmber, "high", "x := nil", 0)
	b := claim("a.go", "correctness:nil", 11, 11, SeverityRed, "high", "return *x", 1)
	want := b.Fingerprint()

	for _, order := range [][]Finding{{a, b}, {b, a}} {
		got := foldOverlapping(order)
		if len(got) != 1 || got[0].Fingerprint() != want {
			t.Errorf("survivor fingerprint = %v, want %s", got, want)
		}
	}
}

// Survivors keep the order they arrived in, so the fold never reorders what
// it does not merge.
func TestTheFoldKeepsInputOrder(t *testing.T) {
	a := claim("b.go", "correctness", 1, 1, SeverityGreen, "high", "a", 0)
	b := claim("a.go", "correctness", 1, 1, SeverityRed, "high", "b", 1)
	c := claim("a.go", "correctness", 9, 9, SeverityAmber, "high", "c", 2)
	got := foldOverlapping([]Finding{a, b, c})
	if len(got) != 3 || got[0].Evidence != "a" || got[1].Evidence != "b" || got[2].Evidence != "c" {
		t.Errorf("order = %+v", got)
	}
}

// One run that filed two findings meant two claims: a reviewer does not
// corroborate itself, so overlapping lines under one axis keep both.
func TestOneRunsOverlappingFindingsOnOneAxisAreKeptApart(t *testing.T) {
	a := claim("a.go", "correctness", 3, 5, SeverityAmber, "high", "a", 0)
	b := claim("a.go", "correctness:nil", 5, 8, SeverityRed, "high", "b", 0)
	got := foldOverlapping([]Finding{a, b})
	if len(got) != 2 || got[0].Evidence != "a" || got[1].Evidence != "b" {
		t.Errorf("one run's two findings folded to %+v", got)
	}
}

// Findings sharing a run do not fold, whichever other runs reached them.
func TestFindingsSharingARunAreKeptApart(t *testing.T) {
	a := claim("a.go", "correctness", 1, 5, SeverityAmber, "high", "a", 0, 1)
	b := claim("a.go", "correctness", 4, 8, SeverityAmber, "high", "b", 1, 2)
	if got := foldOverlapping([]Finding{a, b}); len(got) != 2 {
		t.Errorf("findings sharing run 1 folded to %+v", got)
	}
}

func TestOverlappingFindingsFromTwoRunsFold(t *testing.T) {
	a := claim("a.go", "correctness", 3, 5, SeverityAmber, "high", "a", 0)
	b := claim("a.go", "correctness:nil", 5, 8, SeverityRed, "high", "b", 1)
	got := foldOverlapping([]Finding{a, b})
	if len(got) != 1 || got[0].Evidence != "b" || got[0].Corroboration != 2 {
		t.Errorf("a cross-run pair folded to %+v, want the RED finding corroborated by 2", got)
	}
}

func TestTouchingFindingsFromTwoRunsStayApart(t *testing.T) {
	a := claim("a.go", "correctness", 3, 5, SeverityAmber, "high", "a", 0)
	b := claim("a.go", "correctness:nil", 6, 8, SeverityRed, "high", "b", 1)
	got := foldOverlapping([]Finding{a, b})
	if len(got) != 2 || got[0].Evidence != "a" || got[1].Evidence != "b" {
		t.Errorf("a touching cross-run pair folded to %+v", got)
	}
}

// A third run's finding overlapping both of one run's findings folds into at
// most one of them: a claim never holds two findings from one run.
func TestAChainNeverBridgesOneRunsFindings(t *testing.T) {
	a := claim("a.go", "correctness", 1, 5, SeverityAmber, "high", "a", 0)
	b := claim("a.go", "correctness", 5, 10, SeverityAmber, "high", "b", 1)
	c := claim("a.go", "correctness", 10, 15, SeverityAmber, "high", "c", 0)

	got := foldOverlapping([]Finding{a, b, c})

	if len(got) != 2 {
		t.Fatalf("want two claims, got %d: %+v", len(got), got)
	}
	if got[0].Evidence != "a" || got[0].Corroboration != 2 {
		t.Errorf("the first claim is %+v, want a corroborated by b", got[0])
	}
	if got[1].Evidence != "c" || got[1].Corroboration != 1 {
		t.Errorf("the second claim is %+v, want c alone", got[1])
	}
}

func intp(n int) *int { return &n }
