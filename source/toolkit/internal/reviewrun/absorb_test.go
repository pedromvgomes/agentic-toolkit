package reviewrun

import (
	"reflect"
	"strings"
	"testing"
)

// The runs a finding was reached by are listed in run order, however the
// instances that reached it were counted.
func TestCorroborationListsTheRunsInOrder(t *testing.T) {
	f := Finding{Path: "a.go", Category: "correctness", Evidence: "x := 1", Severity: SeverityAmber}
	instances := make([][]Finding, 64)
	want := make([]int, len(instances))
	for i := range instances {
		instances[i] = []Finding{f}
		want[i] = i
	}
	got := corroborate(instances)
	if len(got) != 1 {
		t.Fatalf("one claim in %d instances became %d findings", len(instances), len(got))
	}
	if !reflect.DeepEqual(got[0].runs, want) {
		t.Errorf("the runs are %v, want %v", got[0].runs, want)
	}
}

// A merge counts distinct runs only when both findings carry them. When
// either does not, the counts are added, because there is nothing to tell a
// shared run from two separate ones.
func TestAbsorbCountsRunsOnlyWhenBothFindingsCarryThem(t *testing.T) {
	for _, tc := range []struct {
		name             string
		survivor, merged Finding
		want             int
		wantRuns         []int
	}{
		{
			name:     "the survivor carries no runs",
			survivor: Finding{Corroboration: 2},
			merged:   Finding{Corroboration: 1, runs: []int{0}},
			want:     3,
		},
		{
			name:     "the merged finding carries no runs",
			survivor: Finding{Corroboration: 1, runs: []int{0}},
			merged:   Finding{Corroboration: 2},
			want:     3,
			wantRuns: []int{0},
		},
		{
			name:     "both carry runs, one of them shared",
			survivor: Finding{Corroboration: 2, runs: []int{0, 1}},
			merged:   Finding{Corroboration: 2, runs: []int{1, 2}},
			want:     3,
			wantRuns: []int{0, 1, 2},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := tc.survivor
			f.absorb(tc.merged)
			if f.Corroboration != tc.want {
				t.Errorf("corroboration is %d, want %d", f.Corroboration, tc.want)
			}
			if !reflect.DeepEqual(f.runs, tc.wantRuns) {
				t.Errorf("the runs are %v, want %v", f.runs, tc.wantRuns)
			}
		})
	}
}

// The union of two findings' runs is listed in run order.
func TestAbsorbListsTheUnionOfRunsInOrder(t *testing.T) {
	var own, merged, want []int
	for i := 0; i < 64; i++ {
		if i < 32 {
			own = append(own, i)
		} else {
			merged = append(merged, i)
		}
		want = append(want, i)
	}
	f := Finding{Corroboration: len(own), runs: own}
	f.absorb(Finding{Corroboration: len(merged), runs: merged})
	if !reflect.DeepEqual(f.runs, want) {
		t.Errorf("the runs are %v, want %v", f.runs, want)
	}
	if f.Corroboration != len(want) {
		t.Errorf("corroboration is %d, want %d", f.Corroboration, len(want))
	}
}

// A survivor that is not unverified is raised only by a merged unverified
// finding more serious than it: a milder or equally serious one leaves the
// judge's severity where it is.
func TestAbsorbRaisesAConfirmedSurvivorOnlyToAMoreSeriousUnverifiedFloor(t *testing.T) {
	unverified := func(s Severity) Finding {
		return Finding{Severity: s, FiledSeverity: SeverityRed, Verdict: &Verdict{Verdict: VerdictUnverified, Severity: s}}
	}
	for _, tc := range []struct {
		name     string
		survivor Severity
		merged   Finding
		want     Severity
	}{
		{"a more serious unverified merge raises it", SeverityAmber, unverified(SeverityRed), SeverityRed},
		{"a milder unverified merge leaves it", SeverityRed, unverified(SeverityAmber), SeverityRed},
		{"a merge at the same rank leaves it", Severity("CRITICAL"), unverified(Severity("SEVERE")), Severity("CRITICAL")},
		{"a confirmed merge leaves it", SeverityAmber, Finding{Severity: SeverityRed, Verdict: &Verdict{Verdict: VerdictUpheld}}, SeverityAmber},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := Finding{Severity: tc.survivor, Verdict: &Verdict{Verdict: VerdictUpheld}}
			f.absorb(tc.merged)
			if f.Severity != tc.want {
				t.Errorf("the survivor stands at %s, want %s", f.Severity, tc.want)
			}
		})
	}
}

// An unverified survivor's floor and filed severity move together, and a tie
// on the floor goes to the more serious filed severity. A tie on both keeps
// what the survivor already holds.
func TestAbsorbSettlesATieOnTheUnverifiedFloorByTheFiledSeverity(t *testing.T) {
	unverified := func(at, filed Severity) Finding {
		return Finding{Severity: at, FiledSeverity: filed, Verdict: &Verdict{Verdict: VerdictUnverified, Severity: at}}
	}
	for _, tc := range []struct {
		name             string
		survivor, merged Finding
		wantAt, wantFile Severity
	}{
		{
			name:     "a milder filed severity at the same floor is not taken",
			survivor: unverified(SeverityGreen, SeverityAmber),
			merged:   unverified(SeverityGreen, SeverityGreen),
			wantAt:   SeverityGreen, wantFile: SeverityAmber,
		},
		{
			name:     "a more serious filed severity at the same floor is taken",
			survivor: unverified(SeverityGreen, SeverityGreen),
			merged:   unverified(SeverityGreen, SeverityAmber),
			wantAt:   SeverityGreen, wantFile: SeverityAmber,
		},
		{
			name:     "a filed severity of the same rank is not taken",
			survivor: unverified(SeverityAmber, Severity("CRITICAL")),
			merged:   unverified(SeverityAmber, Severity("SEVERE")),
			wantAt:   SeverityAmber, wantFile: Severity("CRITICAL"),
		},
		{
			name:     "a more serious floor is taken with its filed severity",
			survivor: unverified(SeverityGreen, SeverityAmber),
			merged:   unverified(SeverityAmber, SeverityRed),
			wantAt:   SeverityAmber, wantFile: SeverityRed,
		},
		{
			name:     "a milder floor is not taken",
			survivor: unverified(SeverityAmber, SeverityRed),
			merged:   unverified(SeverityGreen, SeverityAmber),
			wantAt:   SeverityAmber, wantFile: SeverityRed,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := tc.survivor
			f.absorb(tc.merged)
			if f.Severity != tc.wantAt || f.FiledSeverity != tc.wantFile {
				t.Errorf("the survivor stands at %s filed %s, want %s filed %s",
					f.Severity, f.FiledSeverity, tc.wantAt, tc.wantFile)
			}
			if !f.Unverified() || f.Verdict.Severity != tc.wantAt {
				t.Errorf("the survivor's verdict is %+v, want unverified at %s", f.Verdict, tc.wantAt)
			}
		})
	}
}

// A confirmation outranks another by severity first, then an upheld verdict
// over a downgraded one, then the lesser reason; an equal confirmation
// outranks nothing.
func TestOutranksOrdersBySeverityThenVerdictThenReason(t *testing.T) {
	merged := func(sev Severity, verdict, reason string) Finding {
		return Finding{Severity: sev, Verdict: &Verdict{Verdict: verdict, Reason: reason}}
	}
	held := func(sev Severity, verdict, reason string) Verdict {
		return Verdict{Verdict: verdict, Severity: sev, Reason: reason}
	}
	for _, tc := range []struct {
		name   string
		merged Finding
		held   Verdict
		want   bool
	}{
		{"more serious", merged(SeverityRed, VerdictUpheld, "b"), held(SeverityAmber, VerdictUpheld, "a"), true},
		{"less serious", merged(SeverityAmber, VerdictUpheld, "a"), held(SeverityRed, VerdictUpheld, "b"), false},
		{"upheld over downgraded", merged(SeverityAmber, VerdictUpheld, "b"), held(SeverityAmber, VerdictDowngraded, "a"), true},
		{"downgraded under upheld", merged(SeverityAmber, VerdictDowngraded, "a"), held(SeverityAmber, VerdictUpheld, "b"), false},
		{"lesser reason", merged(SeverityAmber, VerdictUpheld, "a"), held(SeverityAmber, VerdictUpheld, "b"), true},
		{"greater reason", merged(SeverityAmber, VerdictUpheld, "b"), held(SeverityAmber, VerdictUpheld, "a"), false},
		{"equal", merged(SeverityAmber, VerdictUpheld, "a"), held(SeverityAmber, VerdictUpheld, "a"), false},
	} {
		if got := outranks(tc.merged, tc.held); got != tc.want {
			t.Errorf("%s: outranks = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A candidate finding shown to the judge states what its validator made of it,
// and a finding shown to a validator carries no validator line at all.
func TestACandidateFindingRendersItsValidatorState(t *testing.T) {
	cases := []struct {
		name string
		f    Finding
		want string
	}{
		{"unverified", Finding{Verdict: &Verdict{Verdict: VerdictUnverified, Reason: "cannot reproduce"}},
			"- validator: unverified, severity already lowered one step — cannot reproduce\n"},
		{"upheld", Finding{Verdict: &Verdict{Verdict: VerdictUpheld, Reason: "the loop is unbounded"}},
			"- validator: " + VerdictUpheld + " — the loop is unbounded\n"},
		{"downgraded", Finding{Verdict: &Verdict{Verdict: VerdictDowngraded, Reason: "rare input"}},
			"- validator: " + VerdictDowngraded + " — rare input\n"},
		{"not validated", Finding{NotValidated: true},
			"- validator: did not answer, so nothing checked it\n"},
		{"did not run", Finding{},
			"- validator: did not run\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := renderCandidateFinding(tc.f, true)
			if n := strings.Count(got, "- validator:"); n != 1 || !strings.Contains(got, tc.want) {
				t.Errorf("rendered finding has %d validator lines and lacks %q:\n%s", n, tc.want, got)
			}
			if bare := renderCandidateFinding(tc.f, false); strings.Contains(bare, "validator:") {
				t.Errorf("a finding rendered without an ID still has a validator line:\n%s", bare)
			}
		})
	}
}
