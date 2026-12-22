package reviewrun

import (
	"context"
	"reflect"
	"strings"
	"testing"

	agentic "go.pedromvgomes.dev/agentic-driver"

	"github.com/pedromvgomes/agentic-toolkit/internal/review"
)

// reportedAs is the entry the harness's a.go correctness finding quoting
// evidence is reported under.
func reportedAs(evidence string, severity Severity) ReportedFinding {
	f := Finding{Path: "a.go", Category: "correctness", Evidence: evidence}
	return ReportedFinding{Fingerprint: f.Fingerprint(), Severity: severity}
}

func wantReported(t *testing.T, out *Review, want ...ReportedFinding) {
	t.Helper()
	if !reflect.DeepEqual(out.Reported.Findings, want) {
		t.Errorf("reported %+v, want %+v", out.Reported.Findings, want)
	}
}

// wantUnvouched checks that the review does not vouch, for a reason naming
// want, and that an empty want means it vouches.
func wantUnvouched(t *testing.T, out *Review, want string) {
	t.Helper()
	if want == "" {
		if !out.Reported.Vouched || out.Reported.Reason != "" {
			t.Errorf("the review does not vouch: %q", out.Reported.Reason)
		}
		return
	}
	if out.Reported.Vouched || !strings.Contains(out.Reported.Reason, want) {
		t.Errorf("vouched = %v for reason %q, want a reason naming %q", out.Reported.Vouched, out.Reported.Reason, want)
	}
}

func correctnessFindings(findings ...string) []string {
	return []string{`{"findings":[` + strings.Join(findings, ",") + `]}`}
}

func TestAReviewReportsEveryFindingNoValidatorDisproved(t *testing.T) {
	x := findingBody("a.go", "correctness", "AMBER", "x := 1")
	y := findingBody("a.go", "correctness", "RED", "y := 2")
	for name, tc := range map[string]struct {
		validator, judge bool
		threads          Threads
		script           *scripted
		want             []ReportedFinding
	}{
		"nothing found": {script: &scripted{}},
		"withheld by an open thread": {
			threads: alreadyPosted(t, "a.go", "correctness", "x := 1", false),
			script:  &scripted{reviewer: correctnessFindings(x)},
			want:    []ReportedFinding{reportedAs("x := 1", SeverityAmber)},
		},
		"withheld by a resolved thread": {
			threads: alreadyPosted(t, "a.go", "correctness", "x := 1", true),
			script:  &scripted{reviewer: correctnessFindings(x)},
			want:    []ReportedFinding{reportedAs("x := 1", SeverityAmber)},
		},
		"rejected": {
			validator: true,
			script: &scripted{reviewer: correctnessFindings(x),
				validator: []string{`{"verdict":"rejected","severity":"AMBER","reason":"a.go:1 refuses it"}`}},
		},
		"lowered by the validator and surviving": {
			validator: true,
			script: &scripted{reviewer: correctnessFindings(y),
				validator: []string{`{"verdict":"downgraded","severity":"GREEN","reason":"rare"}`}},
			want: []ReportedFinding{reportedAs("y := 2", SeverityGreen)},
		},
		"merged by the judge": {
			judge: true,
			script: &scripted{reviewer: correctnessFindings(x, y),
				judge: `{"findings":[{"id":"f1","severity":"GREEN"},{"id":"f2","merged_into":"f1"}]}`},
			want: []ReportedFinding{reportedAs("x := 1", SeverityGreen), reportedAs("y := 2", SeverityRed)},
		},
		"dropped by the judge": {
			judge:  true,
			script: &scripted{reviewer: correctnessFindings(x), judge: `{"findings":[]}`},
			want:   []ReportedFinding{reportedAs("x := 1", SeverityAmber)},
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, 1, tc.validator, tc.judge)
			h.threads = tc.threads
			out := h.pipeline(t, tc.script)
			wantReported(t, out, tc.want...)
			wantUnvouched(t, out, "")
		})
	}
}

// foldOverlapping merges two instances' findings on one line, and each keeps
// its own entry.
func TestAFindingFoldedIntoAnOverlappingOneIsStillReported(t *testing.T) {
	h := newHarness(t, 2, false, false)
	out := h.pipeline(t, &scripted{reviewer: []string{
		findingJSONFor("a.go", "correctness", "AMBER", "x := 1"),
		findingJSONFor("a.go", "correctness", "RED", "y := 2"),
	}})
	if len(out.Findings) != 1 {
		t.Fatalf("the findings did not fold: %+v", out.Findings)
	}
	got := map[ReportedFinding]bool{}
	for _, f := range out.Reported.Findings {
		got[f] = true
	}
	if len(got) != 2 || !got[reportedAs("x := 1", SeverityAmber)] || !got[reportedAs("y := 2", SeverityRed)] {
		t.Errorf("reported %+v, want both findings", out.Reported.Findings)
	}
}

// The first panel's judge is blocked after its reviewer raised two findings
// and its validator rejected one; the fallback panel finds neither.
func TestAFallbackReportsWhatTheFirstPanelRaised(t *testing.T) {
	r, base := repoWithManifest(t, strings.Replace(testManifestWithFallback,
		"    reviewers: [correctness]\n", "    reviewers: [correctness]\n    validate: true\n", 1))
	inv := &scripted{
		limits: map[string]int{"claudecode": 1, "codex": 1},
		reviewer: []string{
			correctnessFindings(findingBody("a.go", "correctness", "AMBER", "x := 1"),
				findingBody("a.go", "correctness", "RED", "y := 2"))[0],
			`{"findings":[]}`,
		},
		failValidator: func(n int) (agentic.Result, error) {
			verdict := []string{"rejected", "upheld"}[n]
			return agentic.Result{Structured: []byte(`{"verdict":"` + verdict + `","severity":"RED","reason":"read it"}`)}, nil
		},
		failJudge: func() (agentic.Result, error) {
			return agentic.Result{IsError: true, Text: "quota exhausted", Blocked: &agentic.Block{Reason: agentic.BlockExhausted}}, nil
		},
	}
	out, err := Run(context.Background(), Options{Dir: r.dir, Base: base, Head: "HEAD", Context: review.ContextWorktree, invoker: inv})
	if err != nil {
		t.Fatal(err)
	}
	if out.FallbackFrom != "quick" || len(out.Findings) != 0 {
		t.Fatalf("the fallback did not run clean: from %q, %+v", out.FallbackFrom, out.Findings)
	}
	if len(out.Reported.Findings) != 1 {
		t.Fatalf("reported %+v, want the one finding the validator did not reject", out.Reported.Findings)
	}
	wantUnvouched(t, out, "")
}

func TestAFindingTwoPanelsReportKeepsTheHighestSeverity(t *testing.T) {
	red, amber := reportedAs("x := 1", SeverityRed), reportedAs("x := 1", SeverityAmber)
	other := reportedAs("y := 2", SeverityGreen)
	for _, got := range [][]ReportedFinding{
		mergeReported([]ReportedFinding{red}, []ReportedFinding{amber, other}),
		mergeReported([]ReportedFinding{amber}, []ReportedFinding{red, other}),
	} {
		if want := []ReportedFinding{red, other}; !reflect.DeepEqual(got, want) {
			t.Errorf("merged to %+v, want %+v", got, want)
		}
	}
}

func TestAReviewThatMayMissAFindingDoesNotVouch(t *testing.T) {
	if (&Review{}).Reported.Vouched {
		t.Error("the zero value vouches")
	}
	answered := RunReport{Role: RoleReviewer, Report: Answered(nil)}
	refused := answered
	refused.Report.Refused = 1
	failed := RunReport{Role: RoleReviewer, Report: Unavailable("timed out")}
	open := alreadyPosted(t, "a.go", "correctness", "x := 1", false)
	for name, tc := range map[string]struct {
		review Review
		named  bool
		want   string
	}{
		"whole":                          {review: Review{Available: true}},
		"no verdict":                     {review: Review{}, want: "no verdict"},
		"partial":                        {review: Review{Available: true, Reports: []RunReport{answered, failed}}, want: "partial"},
		"delta":                          {review: Review{Available: true, Since: "abc123"}, want: "changed since abc123"},
		"refused":                        {review: Review{Available: true, Reports: []RunReport{refused}}, want: "refused"},
		"named panel":                    {review: Review{Available: true}, named: true, want: "named the panel"},
		"threads unreadable":             {review: Review{Available: true, Threads: ThreadsUnreadable("502")}, want: "could not be read"},
		"judge omitted beside a thread":  {review: Review{Available: true, Threads: open, omittedByJudge: 1}, want: "the judge"},
		"judge omitted beside no thread": {review: Review{Available: true, omittedByJudge: 1}},
	} {
		t.Run(name, func(t *testing.T) {
			tc.review.vouch(tc.named, nil, t.TempDir())
			wantUnvouched(t, &tc.review, tc.want)
		})
	}
}

func TestAJudgeShownOpenThreadsVouchesOnlyForWhatItAnswered(t *testing.T) {
	for name, tc := range map[string]struct{ judge, want string }{
		"kept":    {`{"findings":[{"id":"f1"},{"id":"f2"}]}`, ""},
		"merged":  {`{"findings":[{"id":"f1"},{"id":"f2","merged_into":"f1"}]}`, ""},
		"omitted": {`{"findings":[{"id":"f1"}]}`, "left out 1 finding(s)"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, 1, false, true)
			h.threads = alreadyPosted(t, "a.go", "correctness", "z := 3", false)
			out := h.pipeline(t, &scripted{judge: tc.judge, reviewer: correctnessFindings(
				findingBody("a.go", "correctness", "AMBER", "x := 1"),
				findingBody("a.go", "correctness", "RED", "y := 2"))})
			wantUnvouched(t, out, tc.want)
		})
	}
}

// Run hands the review what its own stages cannot see: whether the panel was
// named, and which files the reviewers were not shown.
func TestRunVouchesOnlyWhenEveryThreadedFileWasShown(t *testing.T) {
	r := newGitRepo(t)
	r.write(review.ManifestRelPath, testManifest)
	r.write("CLAUDE.md", "# House rules\n")
	r.write("a.go", "package main\n")
	r.write("go.sum", "one\n")
	r.write("gone/go.sum", "one\n")
	r.write("old.txt", "one\ntwo\nthree\n")
	base := r.commit("base")
	r.write("a.go", "package main\n\nfunc main() {}\n")
	r.write("go.sum", "two\n")
	r.run("rm", "gone/go.sum")
	r.run("mv", "old.txt", "new.txt")
	r.commit("the change")

	for name, tc := range map[string]struct{ thread, panel, want string }{
		"reviewed file":       {thread: "a.go"},
		"deleted file":        {thread: "gone/go.sum"},
		"excluded file":       {thread: "go.sum", want: "go.sum carries a comment thread"},
		"skipped file":        {thread: "CLAUDE.md", want: "CLAUDE.md carries a comment thread"},
		"renamed, new name":   {thread: "new.txt", want: "new.txt carries a comment thread"},
		"renamed, old name":   {thread: "old.txt", want: "new.txt carries a comment thread"},
		"panel by the caller": {thread: "a.go", panel: "quick", want: "named the panel"},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := Run(context.Background(), Options{
				Dir: r.dir, Base: base, Head: "HEAD", Context: review.ContextPR, Panel: tc.panel,
				Threads: ThreadsRead([]Thread{{Path: tc.thread}}), invoker: &scripted{},
			})
			if err != nil {
				t.Fatal(err)
			}
			wantUnvouched(t, out, tc.want)
		})
	}
}
