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

func TestOverlappingFindingsUnderOneCategoryAreOneClaim(t *testing.T) {
	a := claim("a.go", "correctness:nil", 10, 14, SeverityAmber, "high", "x := nil", 0)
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

// Two qualifiers of one axis name two defects: an authorisation hole and an
// SQL injection on the same lines are both posted, never one in place of the
// other.
func TestFindingsUnderDifferentCategoriesOfOneAxisAreNeverMerged(t *testing.T) {
	a := claim("a.go", "security:authz", 3, 8, SeverityRed, "high", "if user != nil", 0)
	b := claim("a.go", "security:sql-injection", 5, 9, SeverityRed, "high", "db.Query(q + id)", 1)
	got := foldOverlapping([]Finding{a, b})
	if len(got) != 2 || got[0].Evidence != "if user != nil" || got[1].Evidence != "db.Query(q + id)" {
		t.Errorf("two security defects on overlapping lines folded to %+v", got)
	}
}

// A category is a model's text, so its case and surrounding whitespace carry
// no meaning: two runs that file one defect as Security:AuthZ and
// security:authz make one claim.
func TestCategoriesMatchWhateverTheirCaseAndSpacing(t *testing.T) {
	for _, other := range []string{"Security:AuthZ", " security:authz ", "SECURITY:AUTHZ"} {
		a := claim("a.go", "security:authz", 3, 8, SeverityAmber, "high", "a", 0)
		b := claim("a.go", other, 5, 9, SeverityRed, "high", "b", 1)
		got := foldOverlapping([]Finding{a, b})
		if len(got) != 1 || got[0].Evidence != "b" || got[0].Corroboration != 2 {
			t.Errorf("security:authz and %q stayed apart: %+v", other, got)
		}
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
		{"low ranks below medium", claim("a.go", "c", 1, 1, SeverityAmber, "low", "aaaaaaa", 0),
			claim("a.go", "c", 1, 1, SeverityAmber, "medium", "b", 1), "b"},
		{"medium ranks above low whichever is filed first", claim("a.go", "c", 1, 1, SeverityAmber, "medium", "a", 0),
			claim("a.go", "c", 1, 1, SeverityAmber, "low", "bbbb", 1), "a"},
		{"a confidence off the schema ranks below low", claim("a.go", "c", 1, 1, SeverityAmber, "certain", "aaaaaaa", 0),
			claim("a.go", "c", 1, 1, SeverityAmber, "low", "b", 1), "b"},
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
	a := claim("a.go", "correctness:nil", 10, 12, SeverityAmber, "high", "x := nil", 0)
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
// corroborate itself, so overlapping lines under one category keep both.
func TestOneRunsOverlappingFindingsUnderOneCategoryAreKeptApart(t *testing.T) {
	a := claim("a.go", "correctness:nil", 3, 5, SeverityAmber, "high", "a", 0)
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
	a := claim("a.go", "correctness:nil", 3, 5, SeverityAmber, "high", "a", 0)
	b := claim("a.go", "correctness:nil", 5, 8, SeverityRed, "high", "b", 1)
	got := foldOverlapping([]Finding{a, b})
	if len(got) != 1 || got[0].Evidence != "b" || got[0].Corroboration != 2 {
		t.Errorf("a cross-run pair folded to %+v, want the RED finding corroborated by 2", got)
	}
}

func TestTouchingFindingsFromTwoRunsStayApart(t *testing.T) {
	a := claim("a.go", "correctness:nil", 3, 5, SeverityAmber, "high", "a", 0)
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

// The fold decides claims by lines, paths, categories and runs, never by the order the
// findings arrive in or how many there are. Each case gives its findings in an
// order other than their line order wherever that order could change the
// answer, and lists the survivors in input order with the runs each counts.
func TestTheFoldDecidesClaimsByLinesAndRunsAtEveryBoundary(t *testing.T) {
	type survivor struct {
		evidence      string
		corroboration int
	}
	noEnd := func(path string, start int, evidence string, run int) Finding {
		s := start
		return Finding{Path: path, StartLine: &s, Category: "correctness", Severity: SeverityAmber,
			Confidence: "high", Evidence: evidence, Corroboration: 1, runs: []int{run}}
	}
	amber := func(start, end int, evidence string, runs ...int) Finding {
		return claim("a.go", "correctness", start, end, SeverityAmber, "high", evidence, runs...)
	}
	cases := []struct {
		name     string
		findings []Finding
		want     []survivor
	}{
		{"no findings", nil, nil},
		{"a single finding", []Finding{amber(3, 5, "a", 0)}, []survivor{{"a", 1}}},

		{"one shared line, the later range first",
			[]Finding{amber(5, 8, "b", 1), amber(3, 5, "a", 0)}, []survivor{{"b", 2}}},
		{"ending the line before the other starts, the later range first",
			[]Finding{amber(6, 8, "b", 1), amber(3, 5, "a", 0)}, []survivor{{"b", 1}, {"a", 1}}},
		{"ending the line before the other starts, a third later range first",
			[]Finding{amber(20, 20, "c", 2), amber(6, 8, "b", 1), amber(3, 5, "a", 0)},
			[]survivor{{"c", 1}, {"b", 1}, {"a", 1}}},
		{"equal starts", []Finding{amber(4, 4, "a", 0), amber(4, 9, "b", 1)}, []survivor{{"a", 2}}},
		{"equal starts and ends", []Finding{amber(4, 9, "a", 0), amber(4, 9, "b", 1)}, []survivor{{"a", 2}}},

		{"an end before the start covers the start line",
			[]Finding{amber(5, 3, "a", 0), amber(5, 5, "b", 1)}, []survivor{{"a", 2}}},
		{"an end before the start covers no line before the start",
			[]Finding{amber(5, 3, "a", 0), amber(4, 4, "b", 1)}, []survivor{{"a", 1}, {"b", 1}}},
		{"no end line covers the start line",
			[]Finding{noEnd("a.go", 5, "a", 0), amber(5, 5, "b", 1)}, []survivor{{"a", 2}}},
		{"no end line covers no line after the start",
			[]Finding{noEnd("a.go", 5, "a", 0), amber(6, 6, "b", 1)}, []survivor{{"a", 1}, {"b", 1}}},

		{"one run on one shared line",
			[]Finding{amber(3, 5, "a", 0), amber(5, 5, "b", 0)}, []survivor{{"a", 1}, {"b", 1}}},
		{"two runs on one shared line",
			[]Finding{amber(3, 5, "a", 0), amber(5, 5, "b", 1)}, []survivor{{"a", 2}}},

		{"a chain given last link first",
			[]Finding{amber(10, 15, "c", 2), amber(5, 10, "b", 1), amber(1, 5, "a", 0)},
			[]survivor{{"c", 3}}},
		{"a chain stops by line order where a run would come in twice",
			[]Finding{amber(10, 15, "c", 0), amber(5, 10, "b", 1), amber(1, 5, "a", 0)},
			[]survivor{{"c", 1}, {"b", 2}}},

		{"a full tie keeps the earlier input over the earlier line",
			[]Finding{amber(5, 5, "b", 1), amber(3, 5, "a", 0)}, []survivor{{"b", 2}}},
		{"a full tie across three keeps the earliest input",
			[]Finding{amber(5, 9, "c", 2), amber(1, 5, "a", 0), amber(5, 5, "b", 1)}, []survivor{{"c", 3}}},
		{"the most severe survives wherever it sits",
			[]Finding{amber(5, 9, "c", 2),
				claim("a.go", "correctness", 1, 5, SeverityRed, "high", "a", 0),
				amber(5, 5, "b", 1)},
			[]survivor{{"a", 3}}},

		{"one axis's two categories on shared lines stay two claims",
			[]Finding{
				claim("a.go", "security:sql-injection", 5, 9, SeverityRed, "high", "sql", 1),
				claim("a.go", "security:authz", 3, 5, SeverityRed, "high", "authz", 0),
			},
			[]survivor{{"sql", 1}, {"authz", 1}}},
		{"one category in two spellings on shared lines is one claim",
			[]Finding{
				claim("a.go", " Security:AuthZ", 5, 9, SeverityAmber, "high", "b", 1),
				claim("a.go", "security:authz", 3, 5, SeverityRed, "high", "a", 0),
			},
			[]survivor{{"a", 2}}},

		{"claims on several paths and categories, given in reverse",
			[]Finding{
				claim("z.go", "security", 2, 2, SeverityAmber, "high", "z2", 1),
				claim("z.go", "security", 1, 2, SeverityAmber, "high", "z1", 0),
				claim("a.go", "security", 1, 1, SeverityAmber, "high", "as", 0),
				claim("a.go", "correctness", 7, 7, SeverityAmber, "high", "ac2", 1),
				claim("a.go", "correctness", 1, 7, SeverityAmber, "high", "ac1", 0),
			},
			[]survivor{{"z2", 2}, {"as", 1}, {"ac2", 2}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := foldOverlapping(tc.findings)
			if len(got) != len(tc.want) {
				t.Fatalf("want %d claims, got %d: %+v", len(tc.want), len(got), got)
			}
			for i, w := range tc.want {
				if got[i].Evidence != w.evidence || got[i].Corroboration != w.corroboration {
					t.Errorf("claim %d is %q corroborated by %d, want %q by %d",
						i, got[i].Evidence, got[i].Corroboration, w.evidence, w.corroboration)
				}
			}
		})
	}
}

func intp(n int) *int { return &n }
