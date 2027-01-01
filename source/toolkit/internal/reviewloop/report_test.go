package reviewloop

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"go.pedromvgomes.dev/agentic-toolkit/reviewloop"
)

// finding is a triaged ledger entry of pass at a.go's line, as the triage
// checker records one.
func finding(pass int64, fp, severity, decision, outcome string) obj {
	return obj{"pass": pass, "fingerprint": fp, "path": "a.go", "line": int64(3), "severity": severity,
		"decision": decision, "escalation": nil, "outcome": outcome, "reason": "", "evidence": []any{},
		"dismissal_check": nil}
}

// remark is a GREEN remark of pass, ending outcome.
func remark(pass int64, fp, outcome string) obj {
	return obj{"pass": pass, "fingerprint": fp, "path": "a.go", "line": int64(5), "severity": "GREEN",
		"decision": nil, "escalation": nil, "outcome": outcome, "reason": "", "dismissal_check": nil}
}

// recordStep records the open step as the triage checker does: a pass with
// its entries, or a check with its verdicts set on the entries at their
// indexes. The commits are those made since the step began.
func (r *repo) recordStep(entries []obj, unfixed []string, verdicts map[int]obj) {
	r.t.Helper()
	ledger, lost, err := Load(r.dir, "local")
	if err != nil || ledger == nil {
		r.t.Fatalf("the ledger did not load: %v %q", err, lost)
	}
	defer ledger.Release()
	open, _ := ledger.Open()
	commits, err := ledger.git.CommitsBetween(open.Head, r.head())
	if err != nil {
		r.t.Fatal(err)
	}
	s := Step{HeadAfter: r.head(), Commits: commits, Unfixed: unfixed}
	if open.Step == "pass" {
		ledger.AppendPass(s, entries, "")
	} else {
		ledger.ApplyVerdicts(verdicts)
		ledger.AppendCheck(s)
	}
	ledger.ClearOpen()
	if err := ledger.Save(); err != nil {
		r.t.Fatal(err)
	}
}

func (r *repo) report(json bool) result {
	r.t.Helper()
	return r.run(func(o Options) (int, error) { return Report(o, ReportOptions{Phase: "local", JSON: json}) })
}

// mustReport is the phase's markdown report, and fails the test unless it
// printed one, silently.
func (r *repo) mustReport() string {
	r.t.Helper()
	res := r.report(false)
	if res.code != 0 || res.stderr != "" {
		r.t.Fatalf("report exited %d:\n%s", res.code, res.stderr)
	}
	return res.stdout
}

// cappedAfterTheCheck is a phase capped at two passes: the first fixed a RED
// finding and dismissed two AMBER ones, the second fixed a GREEN remark and
// noted another, and the Dismissal check agreed with one dismissal and
// overturned the other, whose fix no review has read.
func cappedAfterTheCheck(t *testing.T) *repo {
	r := newRepo(t)
	r.begin(BeginOptions{Max: 2})
	r.commit("a.go", 1)
	dismissed := finding(1, "fp-amber-1", "AMBER", "dismiss", "dismissed")
	dismissed["reason"] = "the caller\nchecks it"
	dismissed["evidence"] = []any{"a.go:1-2", "b.go:4"}
	r.recordStep([]obj{finding(1, "fp-red", "RED", "fix", "fixed"), dismissed,
		finding(1, "fp-amber-2", "AMBER", "dismiss", "dismissed"), remark(1, "fp-green-1", "left")}, nil, nil)
	r.mustBegin("pass")
	r.commit("a.go", 2)
	r.recordStep([]obj{remark(2, "fp-green-2", "fixed"), remark(2, "fp-green-3", "noted")}, nil, nil)
	r.mustBegin("check")
	r.commit("a.go", 3)
	r.recordStep(nil, nil, map[int]obj{
		1: {"dismissal_check": "agree", "check_reason": ""},
		2: {"dismissal_check": "overturn", "check_reason": "", "outcome": "fixed"},
	})
	return r
}

// The report of a capped phase names it not clean and why, counts every
// pass's findings by severity and outcome, lists the commits no review read
// and each dismissal with the check's verdict, and gives the owner the raise
// that lets one more pass run.
func TestReportAccountsForACappedPhase(t *testing.T) {
	r := cappedAfterTheCheck(t)
	unreviewed := strings.Fields(r.git("rev-list", "--reverse", "HEAD~2..HEAD"))
	want := "<!-- agtk:loop-report local -->\n" +
		"## Review loop (local): capped\n\n" +
		"The phase is not clean: the pass cap was reached with fixes no review has read.\n\n" +
		"Passes taken: 2 of 2.\n\n" +
		"| Pass | RED | AMBER | GREEN | fixed | unfixed | dismissed | deferred | accepted | carried | asked | left for a person | GREEN left | GREEN noted |\n" +
		"|---|--:|--:|--:|--:|--:|--:|--:|--:|--:|--:|--:|--:|--:|\n" +
		"| 1 | 1 | 2 | 1 | 2 | 0 | 1 | 0 | 0 | 0 | 0 | 0 | 1 | 0 |\n" +
		"| 2 | 0 | 0 | 2 | 1 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 1 |\n" +
		"| **Total** | 1 | 2 | 3 | 3 | 0 | 1 | 0 | 0 | 0 | 0 | 0 | 1 | 1 |\n" +
		"\n### Unreviewed commits\n\n" +
		"- `" + unreviewed[0][:12] + "` `fix: change a.go`\n" +
		"- `" + unreviewed[1][:12] + "` `fix: change a.go`\n" +
		"\n### Dismissals\n\n" +
		"- `fp-amber-1` at `a.go:3` (pass 1), Dismissal check: agree. the caller checks it\n" +
		"  - Evidence: `a.go:1-2`, `b.go:4`\n" +
		"- `fp-amber-2` at `a.go:3` (pass 1), Dismissal check: overturn\n" +
		"\nTo let the phase take another pass, the owner asks the agent to run `agtk code-review loop raise --phase local --max 3`, or runs it.\n"
	if got := r.mustReport(); got != want {
		t.Errorf("report =\n%s\nwant\n%s", got, want)
	}
}

// A report reads the ledger and nothing that changes between two runs, so
// the same ledger prints the same bytes, and the report writes nothing.
func TestReportIsTheSameForTheSameLedger(t *testing.T) {
	r := cappedAfterTheCheck(t)
	before := r.ledger()
	for _, asJSON := range []bool{false, true} {
		first, second := r.report(asJSON), r.report(asJSON)
		if first.code != 0 || first.stdout == "" || first.stdout != second.stdout {
			t.Errorf("two reports (json %v) differ:\n%s\n%s", asJSON, first.stdout, second.stdout)
		}
	}
	if after := r.ledger(); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Errorf("report changed the ledger:\n%v\n%v", before, after)
	}
}

// --json carries the same account as data.
func TestReportAsJSON(t *testing.T) {
	r := cappedAfterTheCheck(t)
	var got struct {
		Outcome string `json:"outcome"`
		Clean   bool   `json:"clean"`
		Passes  []struct {
			Pass     int            `json:"pass"`
			Found    map[string]int `json:"found"`
			Outcomes map[string]int `json:"outcomes"`
		} `json:"passes"`
		Unreviewed []map[string]string `json:"unreviewed"`
		Dismissals []map[string]any    `json:"dismissals"`
		Deferrals  []any               `json:"deferrals"`
		Accepted   []any               `json:"accepted"`
		Standing   []any               `json:"standing"`
	}
	if err := json.Unmarshal([]byte(r.report(true).stdout), &got); err != nil {
		t.Fatal(err)
	}
	if got.Outcome != "capped" || got.Clean || len(got.Passes) != 2 || len(got.Unreviewed) != 2 ||
		len(got.Dismissals) != 2 || got.Deferrals == nil || got.Accepted == nil || got.Standing == nil {
		t.Fatalf("report --json = %+v", got)
	}
	if p := got.Passes[1]; p.Pass != 2 || p.Found["GREEN"] != 2 || p.Found["RED"] != 0 || p.Outcomes["fixed"] != 1 || p.Outcomes["noted"] != 1 {
		t.Errorf("pass 2 = %+v", p)
	}
	if d := got.Dismissals[1]; d["fingerprint"] != "fp-amber-2" || d["check"] != "overturn" {
		t.Errorf("the overturned dismissal = %v", d)
	}
}

// Each outcome the phase can end in is named, with whether it is clean, and
// the lists that keep it from clean.
func TestReportNamesEachOutcome(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(r *repo)
		want  []string
	}{
		{"clean", func(r *repo) {
			r.begin(BeginOptions{})
			r.recordStep([]obj{remark(1, "fp-green", "left")}, nil, nil)
		}, []string{
			"## Review loop (local): clean\n\nThe phase is clean: every finding is settled and every commit has been reviewed.\n",
			"| 1 | 0 | 0 | 1 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 1 | 0 |\n",
			"\nNothing is left for the owner to decide.\n",
		}},
		{"dismissals unchecked at the cap", func(r *repo) {
			r.begin(BeginOptions{Max: 1})
			r.commit("a.go", 1)
			r.recordStep([]obj{finding(1, "fp-red", "RED", "fix", "fixed"), finding(1, "fp-amber", "AMBER", "dismiss", "dismissed")}, nil, nil)
		}, []string{
			"## Review loop (local): check, then capped\n\n" +
				"The phase is not clean: dismissals or deferrals await the Dismissal check, and once it is recorded the phase is capped.\n",
			"- `fp-amber` at `a.go:3` (pass 1), Dismissal check: unchecked\n",
			"### Unreviewed commits\n",
			"`agtk code-review loop raise --phase local --max 2`",
		}},
		{"dismissals unchecked with a finding left unfixed", func(r *repo) {
			r.begin(BeginOptions{})
			r.recordStep([]obj{finding(1, "fp-red", "RED", "fix", "unfixed"), finding(1, "fp-amber", "AMBER", "dismiss", "dismissed")},
				[]string{"fp-red"}, nil)
		}, []string{
			"## Review loop (local): check, then stalled\n",
			"### Left unfixed\n\n- `fp-red`\n",
			"\nStalled: the findings left unfixed stand. No further pass opens in this phase, raising the cap does not change that, and a fix committed by hand stays unreviewed.\n",
		}},
		{"a step still open", func(r *repo) {
			r.begin(BeginOptions{})
		}, []string{
			"## Review loop (local): open\n\nThe phase is not clean: a pass step is open and not yet recorded.\n",
			"\nThe loop has not finished this phase.\n",
		}},
		{"stalled", func(r *repo) {
			r.begin(BeginOptions{})
			r.recordStep([]obj{finding(1, "fp-red", "RED", "fix", "unfixed")}, []string{"fp-red"}, nil)
		}, []string{
			"## Review loop (local): stalled\n\nThe phase is not clean: its last step left findings unfixed.\n",
			"### Left unfixed\n\n- `fp-red`\n",
			"\nStalled: the findings left unfixed stand. No further pass opens in this phase, raising the cap does not change that, and a fix committed by hand stays unreviewed.\n",
		}},
		{"stalled with a fix landed", func(r *repo) {
			r.begin(BeginOptions{})
			r.commit("a.go", 1)
			r.recordStep([]obj{finding(1, "fp-fixed", "RED", "fix", "fixed"), finding(1, "fp-red", "RED", "fix", "unfixed")},
				[]string{"fp-red"}, nil)
		}, []string{
			"## Review loop (local): stalled\n",
			"### Unreviewed commits\n\n- `",
			"### Left unfixed\n\n- `fp-red`\n",
		}},
		{"left for a person", func(r *repo) {
			r.begin(BeginOptions{})
			r.recordStep([]obj{finding(1, "fp-inject", "GREEN", "escalate", "left")}, nil, nil)
		}, []string{
			"## Review loop (local): left\n\nThe phase is not clean: findings are left for a person.\n",
			"| 1 | 0 | 0 | 1 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 1 | 0 | 0 |\n",
			"### Left for a person\n\n- `fp-inject` at `a.go:3` (pass 1)\n",
			"\nLeft: nothing more is reviewed; the findings left for a person stand until a person settles them.\n",
		}},
		{"deferred and accepted", func(r *repo) {
			r.begin(BeginOptions{})
			deferred := finding(1, "fp-defer", "AMBER", "defer", "deferred")
			deferred["issue"] = "#12"
			accepted := finding(1, "fp-accept", "RED", "accept", "accepted")
			accepted["risk"], accepted["tracked"] = "it fails", "none"
			r.recordStep([]obj{deferred, accepted}, nil, nil)
		}, []string{
			"## Review loop (local): check\n",
			"### Deferrals\n\n- `fp-defer` at `a.go:3` (pass 1), issue: #12, Dismissal check: unchecked\n",
			"### Accepted by the owner\n\n- `fp-accept`, risk: it fails, tracked: none\n",
		}},
		{"at the ceiling", func(r *repo) {
			r.begin(BeginOptions{Max: Cap})
			ledger := r.ledger()
			ledger["max"] = Cap
			for n := 1; n <= Cap; n++ {
				ledger["steps"] = append(ledger["steps"].([]any), obj{"step": "pass", "pass": n, "head_before": r.head(),
					"head_after": r.head(), "commits": []any{}, "unfixed": []any{}})
			}
			ledger["open"] = nil
			if err := save(r.ledgerFile(), ledger); err != nil {
				r.t.Fatal(err)
			}
			r.commit("a.go", 1)
		}, []string{
			"## Review loop (local): capped\n",
			"\n| 1 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |\n",
			"\nThe cap is already 10, the most passes a phase takes: no raise is left.\n",
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t)
			c.setup(r)
			got := r.mustReport()
			if !strings.HasPrefix(got, "<!-- agtk:loop-report local -->\n") {
				t.Errorf("the report does not start with its marker:\n%s", got)
			}
			for _, want := range c.want {
				if !strings.Contains(got, want) {
					t.Errorf("the report does not hold %q:\n%s", want, got)
				}
			}
		})
	}
}

// A phase with no ledger, or a lost one, has nothing to report.
func TestReportRefusesAPhaseWithNoLedger(t *testing.T) {
	r := newRepo(t)
	wantFailure(t, "a report with no ledger", r.report(false), "refused: no ledger to report (absent)\n")
	r.writeFile(".git/agtk-review-ledger/feat/local.json", "{")
	wantFailure(t, "a report of a lost ledger", r.report(false), "refused: no ledger to report (unreadable: unexpected EOF)\n")
}

// The passes of a pull request hold only findings with a thread, so its report
// says where the others are. A local pass holds every finding.
func TestReportSaysWhereAPullRequestsOtherFindingsAre(t *testing.T) {
	const others = "\nA finding on a file this pull request does not change has no thread, so no pass counts it. " +
		"The summary of the review that found it lists it.\n"
	for phase, want := range map[string]bool{"pr": true, "local": false} {
		if got := (report{Phase: phase, Outcome: "capped", Max: 5, Taken: 5}).comment(); strings.Contains(got, others) != want {
			t.Errorf("the %s report says where the uncounted findings are = %v, want %v:\n%s", phase, !want, want, got)
		}
	}
}

// A list with nothing in it has no heading.
func TestReportLeavesOutTheListsThatAreEmpty(t *testing.T) {
	r := newRepo(t)
	r.begin(BeginOptions{})
	r.recordStep([]obj{remark(1, "fp-green", "left")}, nil, nil)
	if got := r.mustReport(); strings.Contains(got, "\n### ") {
		t.Errorf("the report of a phase with nothing to list holds a list:\n%s", got)
	}
}

// Only as many unreviewed commits as asked for have their subject looked up;
// every one is still listed.
func TestReportLooksUpNoMoreSubjectsThanAsked(t *testing.T) {
	r := cappedAfterTheCheck(t)
	ledger, lost, err := Load(r.dir, "local")
	if err != nil || ledger == nil {
		t.Fatalf("the ledger did not load: %v %q", err, lost)
	}
	defer ledger.Release()
	const subject = "fix: change a.go"
	for asked, want := range map[int][]string{-1: {subject, subject}, 0: {"", ""}, 1: {subject, ""}, 2: {subject, subject}} {
		rep, err := ledger.report("local", asked)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, c := range rep.Unreviewed {
			got = append(got, c.Subject)
		}
		if !slices.Equal(got, want) {
			t.Errorf("with %d subjects asked for, the unreviewed commits have %q, want %q", asked, got, want)
		}
	}
}

// A finding filed against a whole file has no line to name.
func TestReportNamesAFindingWithNoLineByItsFile(t *testing.T) {
	if got, want := findingText(reportFinding{Fingerprint: "fp", Pass: 1, Path: "a.go"}), "`fp` at `a.go` (pass 1)"; got != want {
		t.Errorf("findingText = %q, want %q", got, want)
	}
}

// A list longer than its cap says how many rows it left out, and one that fits
// says nothing.
func TestReportCountsTheRowsPastItsListCap(t *testing.T) {
	for _, rows := range []int{0, 3} {
		items := make([]string, rows+2)
		var b strings.Builder
		writeCapped(&b, items, rows, func(string) string { return "row" })
		if got, want := b.String(), strings.Repeat("- row\n", rows)+"- … and 2 more\n"; got != want {
			t.Errorf("a list of %d capped at %d printed:\n%s\nwant\n%s", len(items), rows, got, want)
		}
		b.Reset()
		writeCapped(&b, items[:rows], rows, func(string) string { return "row" })
		if got, want := b.String(), strings.Repeat("- row\n", rows); got != want {
			t.Errorf("a list that fits its cap of %d printed:\n%s\nwant\n%s", rows, got, want)
		}
	}
}

// dismissedFor is a capped phase's report holding n dismissals, each for
// reason.
func dismissedFor(n int, reason string) report {
	r := report{Phase: "pr", Outcome: "capped", Max: 5, Taken: 5}
	for range n {
		r.Dismissals = append(r.Dismissals, reportDismissal{reportFinding: reportFinding{Fingerprint: "fp", Pass: 1}, Reason: reason, Check: "agree"})
	}
	return r
}

// GitHub refuses a comment past its limit, so a report too long for one is
// rendered with fewer rows until it fits, and still counts the rows it left
// out and ends with what the owner can do.
func TestReportDropsRowsUntilItFitsAComment(t *testing.T) {
	const fewer = "- … and %d more\n"
	for _, c := range []struct {
		name   string
		report report
		rows   int
	}{
		{"every row fits", dismissedFor(50, strings.Repeat("x", 100)), 50},
		{"half the rows fit", dismissedFor(50, strings.Repeat("x", 1400)), 25},
		{"no row fits", dismissedFor(2, strings.Repeat("x", 2*reportLimit)), 0},
		{"a row that fits only before its controls are escaped", dismissedFor(1, strings.Repeat("\x01", reportLimit/2)), 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := c.report.comment()
			if n := utf8.RuneCountInString(got); n > reportLimit {
				t.Errorf("the report is %d characters, past its limit of %d", n, reportLimit)
			}
			if n := strings.Count(got, "- `fp` (pass 1)"); n != c.rows {
				t.Errorf("the report lists %d rows, want %d", n, c.rows)
			}
			left := len(c.report.Dismissals) - c.rows
			if want := fmt.Sprintf(fewer, left); strings.Contains(got, want) != (left > 0) {
				t.Errorf("with %d rows left out, the report holds %q: %v", left, want, left <= 0)
			}
			if !strings.HasPrefix(got, "<!-- agtk:loop-report pr -->\n") || !strings.HasSuffix(got, "`agtk code-review loop raise --phase pr --max 6`, or runs it.\n") {
				t.Error("the report lost its marker or its footer")
			}
		})
	}
}

// The limit counts characters, not bytes, and a report exactly at it keeps its
// rows.
func TestReportKeepsItsRowsUpToTheLimit(t *testing.T) {
	spare := reportLimit - utf8.RuneCountInString(dismissedFor(1, "é").comment()) + 1
	if got := dismissedFor(1, strings.Repeat("é", spare)).comment(); utf8.RuneCountInString(got) != reportLimit || !strings.Contains(got, "- `fp` (pass 1)") {
		t.Errorf("a report exactly at the limit is %d characters and lost its row", utf8.RuneCountInString(got))
	}
	if got := dismissedFor(1, strings.Repeat("é", spare+1)).comment(); !strings.Contains(got, "- … and 1 more\n") {
		t.Error("a report one character past the limit kept its row")
	}
}

// The report is printed to the owner's terminal, so a control character in a
// commit subject or a ledger field is shown as its escape, while the report's
// own line breaks survive.
func TestReportShowsControlCharactersAsEscapes(t *testing.T) {
	r := newRepo(t)
	r.begin(BeginOptions{Max: 1})
	r.writeFile("a.go", "// 1\n")
	r.git("add", "-A")
	r.git("commit", "--quiet", "-m", "fix: \x1b[2Jgone")
	dismissed := finding(1, "fp-dismiss", "AMBER", "dismiss", "dismissed")
	dismissed["path"] = "a\x1b]0;t\x07.go"
	r.recordStep([]obj{finding(1, "fp-red", "RED", "fix", "fixed"), dismissed}, nil, nil)

	got := r.mustReport()
	for _, want := range []string{"` `fix: \\x1b[2Jgone`\n", "- `fp-dismiss` at `a\\x1b]0;t\\x07.go:3` (pass 1)"} {
		if !strings.Contains(got, want) {
			t.Errorf("the report does not hold %q:\n%q", want, got)
		}
	}
	if strings.ContainsAny(got, "\x1b\x07") {
		t.Errorf("the report writes a control character:\n%q", got)
	}
}

// A commit subject is whatever its author wrote, so it is printed as code,
// where a markdown link in it is text.
func TestReportPrintsACommitSubjectAsCode(t *testing.T) {
	r := report{Outcome: "capped", Unreviewed: []reportCommit{{SHA: "0123456789abcdef", Subject: "fix: [`docs`](https://example.com)"}, {SHA: "0123456789abcdef"}}}
	want := "- `0123456789ab` `fix: ['docs'](https://example.com)`\n- `0123456789ab`\n"
	if got := r.comment(); !strings.Contains(got, want) {
		t.Errorf("the report does not hold %q:\n%s", want, got)
	}
}

// A stalled phase lists the commits its steps landed, up to HEAD, beside the
// findings that stalled it, whether or not a pass is left; a step that landed
// none lists none.
func TestAStalledPhaseKeepsItsUnreviewedCommits(t *testing.T) {
	unfixed := finding(1, "fp-red", "RED", "fix", "unfixed")
	for _, max := range []int{1, 5} {
		r := newRepo(t)
		r.begin(BeginOptions{Max: max})
		landed := r.commit("a.go", 1)
		r.recordStep([]obj{finding(1, "fp-fixed", "RED", "fix", "fixed"), unfixed}, []string{"fp-red"}, nil)
		byHand := r.commit("a.go", 2)
		wantFields(t, "the stalled phase", r.status(),
			map[string]any{"next": "stalled", "standing": []any{"fp-red"}, "unreviewed": []any{landed, byHand}})
	}
	r := newRepo(t)
	r.begin(BeginOptions{})
	r.recordStep([]obj{unfixed}, []string{"fp-red"}, nil)
	st := r.status()
	wantFields(t, "the stalled phase that landed nothing", st, map[string]any{"next": "stalled", "standing": []any{"fp-red"}})
	if got, ok := st["unreviewed"]; ok {
		t.Errorf("a stalled phase that landed nothing lists unreviewed commits: %v", got)
	}
}

// A dismissal the check overturns and fixes in a phase already due to stall is
// one more commit no review has read, so the check's commit is listed too.
func TestAStalledPhaseListsTheCheckersCommit(t *testing.T) {
	r := newRepo(t)
	r.begin(BeginOptions{})
	r.recordStep([]obj{finding(1, "fp-red", "RED", "fix", "unfixed"), finding(1, "fp-amber", "AMBER", "dismiss", "dismissed")}, []string{"fp-red"}, nil)
	r.mustBegin("check")
	sha := r.commit("a.go", 1)
	r.recordStep(nil, nil, map[int]obj{1: {"dismissal_check": "overturn", "check_reason": "", "outcome": "fixed"}})
	wantFields(t, "the stalled phase", r.status(),
		map[string]any{"next": "stalled", "standing": []any{"fp-red"}, "unreviewed": []any{sha}})
	if got, want := r.mustReport(), "### Unreviewed commits\n\n- `"+sha[:12]+"` `fix: change a.go`\n"; !strings.Contains(got, want) {
		t.Errorf("the report does not hold %q:\n%s", want, got)
	}
}

// Free text from the ledger and git cannot open an HTML comment, close a code
// span early or mention a user: the footer survives and only the report's own
// marker opens a comment.
func TestReportEscapesFreeText(t *testing.T) {
	const hostile = "<!-- `x` @x"
	r := newRepo(t)
	r.begin(BeginOptions{Max: 1})
	dismissed := finding(1, "fp-dismiss", "AMBER", "dismiss", "dismissed")
	dismissed["reason"] = hostile
	dismissed["evidence"] = []any{hostile}
	accepted := finding(1, "fp-accept", "RED", "accept", "accepted")
	accepted["risk"], accepted["tracked"] = hostile, hostile
	r.recordStep([]obj{dismissed, accepted}, nil, nil)
	r.writeFile("a.go", "// 1\n")
	r.git("add", "-A")
	r.git("commit", "--quiet", "-m", "fix: "+hostile)

	got := r.mustReport()
	outside := regexp.MustCompile("`[^`]*`").ReplaceAllString(got, "``")
	if n := strings.Count(outside, "<!--"); n != 1 {
		t.Errorf("the report opens %d HTML comments outside code spans, want only its marker:\n%s", n, got)
	}
	if strings.Contains(outside, "@x") {
		t.Errorf("the report mentions a user outside code spans:\n%s", got)
	}
	if n := strings.Count(got, "`"); n%2 != 0 {
		t.Errorf("the report has %d backticks, so a code span is left open:\n%s", n, got)
	}
	for _, want := range []string{"&lt;!-- 'x' &#64;x", "`<!-- 'x' @x`"} {
		if !strings.Contains(got, want) {
			t.Errorf("the report does not hold %q:\n%s", want, got)
		}
	}
	if !strings.HasSuffix(got, "\nThe loop has not finished this phase.\n") {
		t.Errorf("the report has no footer:\n%s", got)
	}
}

// A rejected phase's report says so, lists every violation of its rejected
// reports and leaves the next step to the owner; a phase whose rejected report
// can still be corrected reads as open.
func TestTheReportShowsARejectedPhaseAndItsViolations(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	reject := func(errs ...string) {
		t.Helper()
		ledger, _, err := Load(r.dir, "local")
		if err != nil || ledger == nil {
			t.Fatalf("the ledger did not load: %v", err)
		}
		defer ledger.Release()
		ledger.RejectReport(errs, r.head(), Locks{"fp-1": {LockSeverity: "RED"}}, nil)
		if err := ledger.Save(); err != nil {
			t.Fatal(err)
		}
	}
	reject("fp-1: `one` <b>")
	reject("two", "three")
	if out := r.mustReport(); !strings.Contains(out, "## Review loop (local): open\n") || strings.Contains(out, "### Violations") {
		t.Errorf("a correctable step does not read as open:\n%s", out)
	}
	reject("four")
	out := r.mustReport()
	for _, want := range []string{
		"## Review loop (local): rejected\n",
		"The phase is not clean: its open pass is not recorded: 3 reports of this pass were rejected.\n",
		"### Violations\n\n- fp-1: 'one' &lt;b>\n- two\n- three\n- four\n",
		"Rejected: the loop takes no further step in this phase until the owner decides what happens to the open one.\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the report does not say %q:\n%s", want, out)
		}
	}
	wantFields(t, "the JSON report", r.report(true).out(t), map[string]any{"outcome": "rejected", "step": "pass", "clean": false,
		"reason": "3 reports of this pass were rejected", "violations": []any{"fp-1: `one` <b>", "two", "three", "four"}})
}

// A pass holding a rejected report is corrected, never reviewed again: a
// review would restart it at HEAD, past the commits its report must name.
func TestOpenReviewRefusesAPassHoldingARejectedReport(t *testing.T) {
	for name, change := range map[string]func(open map[string]any){
		"a pass with no review": func(map[string]any) {},
		"a pass holding its review": func(open map[string]any) {
			open["reviewed"] = obj{"head": someCommit, "at": "t", "available": true, "already_reviewed": false, "cost_usd": 0, "scope": ""}
		},
		"a pass that `begin` opened": func(open map[string]any) { delete(open, reviewloop.OpenedByKey) },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRepo(t)
			if _, res := r.openReview(nil); res.code != 0 {
				t.Fatalf("the pass did not open:\n%s", res.stderr)
			}
			ledger := r.ledger()
			open := ledger["open"].(map[string]any)
			open["violations"] = []any{obj{"at": "t", "head": r.head(), "errors": []any{"wrong"}}}
			change(open)
			if err := save(r.ledgerFile(), ledger); err != nil {
				t.Fatal(err)
			}
			r.commit("a.go", 1)
			_, res := r.openReview(nil)
			wantFailure(t, "a review of a rejected pass", res, "refused: this pass holds a rejected report; correct it and record it again "+
				"with `agtk code-review triage record`\n")
		})
	}
}

// A pass whose step a ledger marks unreliable reopens from its own start: a
// review never restarts it at HEAD.
func TestOpenReviewNeverRestartsAReopenedUnreliablePass(t *testing.T) {
	r := newRepo(t)
	if _, res := r.openReview(nil); res.code != 0 {
		t.Fatalf("the pass did not open:\n%s", res.stderr)
	}
	ledger := r.ledger()
	ledger["unreliable"] = "pass 1: wrong"
	if err := save(r.ledgerFile(), ledger); err != nil {
		t.Fatal(err)
	}
	start := r.head()
	r.commit("a.go", 1)
	_, res := r.openReview(nil)
	if res.code != 1 || !strings.Contains(res.stderr, "its start is kept") {
		t.Errorf("the review exited %d:\n%s", res.code, res.stderr)
	}
	wantFields(t, "the phase", r.status(), map[string]any{"next": "open", "began_at": start})
}

// A head git no longer holds cannot be shown to be in the history, so the step
// it was rejected at is not taken up again.
func TestARejectedHeadGitNoLongerHoldsRejectsThePhase(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	gone := strings.Repeat("d", 40)
	ledger := r.ledger()
	ledger["open"].(map[string]any)["violations"] = []any{obj{"at": "t", "head": gone, "errors": []any{"wrong"}}}
	if err := save(r.ledgerFile(), ledger); err != nil {
		t.Fatal(err)
	}
	wantFields(t, "the phase", r.status(), map[string]any{"next": "rejected", "missing": []any{gone}})
}

// The report lists each commit a step made that no finding's fix names, with
// its reason and the step it belongs to.
func TestTheReportListsTheOtherCommitsOfEachStep(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	sha := r.commit("a.go", 1)
	r.recordStep(nil, nil, nil)
	if out := r.mustReport(); strings.Contains(out, "### Other commits") {
		t.Errorf("a phase with no other commits lists some:\n%s", out)
	}
	ledger := r.ledger()
	ledger["steps"].([]any)[0].(map[string]any)["other_commits"] = []any{obj{"commit": sha, "reason": "kills a <mutant>"}}
	if err := save(r.ledgerFile(), ledger); err != nil {
		t.Fatal(err)
	}
	if out, want := r.mustReport(), "### Other commits\n\n- `"+sha[:12]+"` (pass 1): kills a &lt;mutant>\n"; !strings.Contains(out, want) {
		t.Errorf("the report does not say %q:\n%s", want, out)
	}
	wantFields(t, "the JSON report", r.report(true).out(t), map[string]any{"other_commits": []any{
		map[string]any{"sha": sha, "step": "pass", "pass": 1.0, "reason": "kills a <mutant>"}}})
}

// A dismissal is listed with the ground it was made on. A ledger entry may
// hold improbable, a ground the checker does not take, and is still reported
// with it.
func TestTheReportNamesTheGroundOfEachDismissal(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	var entries []obj
	for _, key := range []string{"not_worth", "no_gain", "improbable"} {
		e := finding(1, "fp-"+key, "AMBER", "dismiss", "dismissed")
		flag := key
		if key == "not_worth" {
			flag = "not_worth_fixing"
		}
		e[flag], e[key+"_because"] = true, "nothing <calls> it"
		entries = append(entries, e)
	}
	entries[1]["gap_because"] = "no <small> change removes it"
	plain := finding(1, "fp-plain", "AMBER", "dismiss", "dismissed")
	plain["improbable"], plain["improbable_because"] = false, nil
	unlikely := finding(1, "fp-unlikely", "AMBER", "dismiss", "dismissed")
	unlikely["not_worth_fixing"], unlikely["not_worth_because"] = true, nil
	unlikely["needs"] = []any{obj{"condition": "a <retry>", "line": "a.go:8"}, obj{"condition": "a restart", "line": "a.go:9"}}
	r.recordStep(append(entries, plain, unlikely), nil, nil)
	out := r.mustReport()
	for _, want := range []string{
		"- `fp-not_worth` at `a.go:3` (pass 1), Dismissal check: unchecked. Not worth fixing: nothing &lt;calls> it\n",
		"- `fp-no_gain` at `a.go:3` (pass 1), Dismissal check: unchecked. No gain: nothing &lt;calls> it. Gap stays: no &lt;small> change removes it\n",
		"- `fp-improbable` at `a.go:3` (pass 1), Dismissal check: unchecked. Improbable: nothing &lt;calls> it\n",
		"- `fp-plain` at `a.go:3` (pass 1), Dismissal check: unchecked\n",
		"- `fp-unlikely` at `a.go:3` (pass 1), Dismissal check: unchecked. Not worth fixing. Needs: a &lt;retry> (`a.go:8`); a restart (`a.go:9`)\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the report does not hold %q:\n%s", want, out)
		}
	}
	dismissals := r.report(true).out(t)["dismissals"].([]any)
	wantFields(t, "the improbable dismissal", dismissals[2].(map[string]any),
		map[string]any{"ground": "Improbable", "because": "nothing <calls> it"})
	for _, key := range []string{"ground", "because"} {
		if got, ok := dismissals[3].(map[string]any)[key]; ok {
			t.Errorf("the plain dismissal names a %s: %v", key, got)
		}
	}
}

// A finding matched to an accepted one is listed by its own place and scenario, with
// the verdict on the match, one the check overturned included, and never as the
// owner's. The finding it was matched to stands accepted all the while.
func TestTheReportListsEachMatchToAnAcceptedFinding(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	accepted := finding(1, "fp-accept", "AMBER", "accept", "accepted")
	accepted["risk"], accepted["tracked"] = "node is unpinned", "none"
	match := func(fp, outcome string, words obj) obj {
		e := finding(1, fp, "AMBER", "dismiss", outcome)
		e["same_as"], e["reason"], e["finding"] = "fp-accept", "the same <node>", words
		return e
	}
	overturned := match("fp-wrong", "fixed", obj{"issue": "the token leaks"})
	overturned["dismissal_check"] = "overturn"
	r.recordStep([]obj{accepted, overturned, match("fp-accept", "dismissed", obj{"failure_scenario": "a job runs <another> node", "issue": "unpinned"})}, nil, nil)
	out := r.mustReport()
	for _, want := range []string{
		"### Dismissals\n\n" +
			"- `fp-wrong` at `a.go:3` (pass 1), Dismissal check: overturn. Same risk as an accepted finding: fp-accept. Fails when: the token leaks. the same &lt;node>\n" +
			"- `fp-accept` at `a.go:3` (pass 1), Dismissal check: unchecked. Same risk as an accepted finding: fp-accept. Fails when: a job runs &lt;another> node. the same &lt;node>\n",
		"### Accepted by the owner\n\n- `fp-accept`, risk: node is unpinned, tracked: none\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the report does not hold %q:\n%s", want, out)
		}
	}
}

// Each finding held worth fixing is listed with what reaches it and who loses
// by it, whichever way it ended. A dismissed one is not, whatever its entry
// carries: it was held not worth fixing.
func TestTheReportSaysWhatMadeEachFindingWorthFixing(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	deferred := finding(1, "fp-defer", "AMBER", "defer", "deferred")
	unfixed := finding(1, "fp-red", "RED", "fix", "unfixed")
	dismissed := finding(1, "fp-dismiss", "AMBER", "dismiss", "dismissed")
	for _, e := range []obj{deferred, unfixed, dismissed} {
		e["reachable_by"], e["loses"] = "a.go:7", "the @caller"
	}
	unfixed["needs"] = []any{}
	deferred["needs"] = []any{obj{"condition": "a <retry>", "line": "a.go:8"}, obj{"condition": "a restart", "line": "a.go:9"}}
	r.recordStep([]obj{deferred, unfixed, dismissed}, []string{"fp-red"}, nil)
	want := "### Worth fixing\n\n" +
		"- `fp-defer` at `a.go:3` (pass 1), deferred, reachable by: `a.go:7`, loses: the &#64;caller, needs: a &lt;retry> (`a.go:8`); a restart (`a.go:9`)\n" +
		"- `fp-red` at `a.go:3` (pass 1), unfixed, reachable by: `a.go:7`, loses: the &#64;caller\n"
	if out := r.mustReport(); !strings.Contains(out, want) {
		t.Errorf("the report does not hold %q:\n%s", want, out)
	}
	wantFields(t, "the JSON report", r.report(true).out(t), map[string]any{"worth_fixing": []any{
		map[string]any{"fingerprint": "fp-defer", "pass": 1.0, "path": "a.go", "line": 3.0, "outcome": "deferred", "reachable_by": "a.go:7", "loses": "the @caller",
			"needs": []any{map[string]any{"condition": "a <retry>", "line": "a.go:8"}, map[string]any{"condition": "a restart", "line": "a.go:9"}}},
		map[string]any{"fingerprint": "fp-red", "pass": 1.0, "path": "a.go", "line": 3.0, "outcome": "unfixed", "reachable_by": "a.go:7", "loses": "the @caller"}}})
}
