package reviewrun

import (
	"bytes"
	"strings"
	"testing"
)

func render(r *Review) string {
	var b bytes.Buffer
	Render(&b, r)
	return b.String()
}

// Numbered continuously across severities, so somebody can say "fix 1, 4 and
// 7" without saying which table they meant.
func TestFindingsAreNumberedContinuouslyAcrossSeverities(t *testing.T) {
	out := render(&Review{
		Available: true, Panel: "deep", Manifest: "m", Range: "main...HEAD",
		Findings: []Finding{
			{Severity: SeverityRed, Path: "a.go", StartLine: ptr(1), Category: "correctness", Issue: "one"},
			{Severity: SeverityAmber, Path: "b.go", StartLine: ptr(2), Category: "security", Issue: "two"},
			{Severity: SeverityGreen, Path: "c.go", StartLine: ptr(3), Category: "perf", Issue: "three"},
		},
	})
	for _, want := range []string{" 1. a.go:1", " 2. b.go:2", " 3. c.go:3"} {
		if !strings.Contains(out, want) {
			t.Errorf("the numbering omits %q:\n%s", want, out)
		}
	}
	for _, want := range []string{"RED", "AMBER", "GREEN", "must fix before merge"} {
		if !strings.Contains(out, want) {
			t.Errorf("the output omits %q:\n%s", want, out)
		}
	}
}

func TestAnEmptySeverityGetsNoTable(t *testing.T) {
	out := render(&Review{
		Available: true, Panel: "quick",
		Findings: []Finding{{Severity: SeverityRed, Path: "a.go", StartLine: ptr(1), Issue: "one"}},
	})
	if strings.Contains(out, "GREEN") {
		t.Errorf("an empty severity was given a heading:\n%s", out)
	}
}

func TestACleanReviewSaysSoRatherThanPrintingNothing(t *testing.T) {
	out := render(&Review{Available: true, Panel: "quick"})
	if !strings.Contains(out, "No findings survived") {
		t.Errorf("a clean review printed no verdict:\n%s", out)
	}
}

// A reviewer that ran and found nothing gets a line. Absent from the tables it
// is indistinguishable from one that never ran, and they mean opposite things.
func TestAReviewerThatFoundNothingIsNamedRatherThanAbsent(t *testing.T) {
	out := render(&Review{
		Available: true, Panel: "standard",
		Reports: []RunReport{
			{Label: "security", Role: RoleReviewer, Report: Answered(nil)},
			{Label: "correctness", Role: RoleReviewer, Report: Answered([]Finding{{Path: "a.go"}})},
		},
	})
	if !strings.Contains(out, "Ran and reported nothing: security") {
		t.Errorf("the silent reviewer is not named:\n%s", out)
	}
	if strings.Contains(out, "nothing: security, correctness") {
		t.Errorf("a reviewer that found something was called silent:\n%s", out)
	}
}

func TestARunThatCouldNotAnswerIsNamedWithItsReason(t *testing.T) {
	out := render(&Review{
		Available: true, Panel: "standard",
		Reports: []RunReport{{Label: "security", Role: RoleReviewer, Report: Unavailable("the CLI timed out")}},
	})
	for _, want := range []string{"Could not answer (1)", "security", "the CLI timed out"} {
		if !strings.Contains(out, want) {
			t.Errorf("the failed run is not reported: %q missing from:\n%s", want, out)
		}
	}
}

// A review with no verdict must not print an empty findings table, which would
// read as a clean review.
func TestAnUnavailableReviewSaysWhyAndPrintsNoTables(t *testing.T) {
	out := render(&Review{
		Panel: "deep", Reason: "the judge could not be run",
		Reports: []RunReport{{Label: "judge", Role: RoleJudge, Report: Unavailable("the judge could not be run")}},
	})
	if !strings.Contains(out, "could not reach a verdict") {
		t.Errorf("an unavailable review does not say so:\n%s", out)
	}
	if strings.Contains(out, "No findings survived") {
		t.Errorf("an unavailable review reads as a clean one:\n%s", out)
	}
}

func TestARecoveredFallbackNamesThePanelItFellBackFrom(t *testing.T) {
	out := render(&Review{Panel: "quick-codex", FallbackFrom: "quick", Available: true})
	if !strings.Contains(out, "fallback: quick -> quick-codex") {
		t.Errorf("the record does not name the fallback: %s", out)
	}
}

// The fallback line names what sent the review to its twin, read off the
// first panel's own unanswered runs.
func TestTheFallbackLineNamesTheCauseOfTheRetry(t *testing.T) {
	for _, tc := range []struct {
		name    string
		reports []RunReport
		want    string
	}{
		{"blocked", []RunReport{{Panel: "quick-codex", Report: Blocked("spent")}}, "(provider blocked)"},
		{"missing", []RunReport{{Panel: "quick-codex", Report: Missing("no codex on PATH")}}, "(provider missing)"},
		{"both", []RunReport{
			{Panel: "quick-codex", Report: Blocked("spent")},
			{Panel: "quick-codex", Report: Missing("no codex on PATH")},
		}, "(provider blocked and missing)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reports := append(tc.reports, RunReport{Panel: "quick", Report: Answered(nil)})
			out := render(&Review{Panel: "quick", FallbackFrom: "quick-codex", Available: true, Reports: reports})
			if want := "fallback: quick-codex -> quick " + tc.want; !strings.Contains(out, want) {
				t.Errorf("the fallback line omits %q:\n%s", want, out)
			}
		})
	}
}

func TestARegularReviewNamesNoFallback(t *testing.T) {
	out := render(&Review{Panel: "quick", Available: true})
	if strings.Contains(out, "fallback:") {
		t.Errorf("a review that never fell back names one:\n%s", out)
	}
}

// A block the fallback line already names is not a gap in this review: it is
// the reason the review ran on a different panel, and the retry answered.
// Presenting it under "Could not answer" too would say the retry did not
// work when it did.
func TestABlockedRunTheFallbackAnsweredForIsNotReportedAsAGap(t *testing.T) {
	out := render(&Review{
		Panel: "quick", FallbackFrom: "quick-codex", Available: true,
		Reports: []RunReport{
			{Label: "unified-codex", Role: RoleReviewer, Panel: "quick-codex", Report: Blocked("the credential was exhausted")},
			{Label: "unified", Role: RoleReviewer, Panel: "quick", Report: Answered(nil)},
		},
	})
	if strings.Contains(out, "Could not answer") {
		t.Errorf("a block the fallback already answered for still reads as a gap:\n%s", out)
	}
}

// A run left unanswered on the fallback panel's own attempt is still a real
// gap, fallback or not.
func TestARunMissingOnTheFallbackPanelItselfStillReadsAsAGap(t *testing.T) {
	out := render(&Review{
		Panel: "quick", FallbackFrom: "quick-codex", Available: true,
		Reports: []RunReport{
			{Label: "unified-codex", Role: RoleReviewer, Panel: "quick-codex", Report: Blocked("the credential was exhausted")},
			{Label: "judge", Role: RoleJudge, Panel: "quick", Report: Unavailable("the judge timed out")},
		},
	})
	for _, want := range []string{"Could not answer (1)", "judge", "the judge timed out"} {
		if !strings.Contains(out, want) {
			t.Errorf("a run still missing after the fallback is not reported: %q missing from:\n%s", want, out)
		}
	}
	if strings.Contains(out, "unified-codex") {
		t.Errorf("the block the fallback answered for is reported alongside the real gap:\n%s", out)
	}
}

// A fallback panel that reaches no verdict at all — one of its own runs
// blocked, another failing for an ordinary reason — answered for nothing.
// The run the original panel's block replaced is still a real gap here: it
// is superseded only once the fallback panel it moved to actually answers.
func TestABlockOnAPanelThatNeverFellBackToAVerdictIsStillAGap(t *testing.T) {
	out := render(&Review{
		Panel: "quick", FallbackFrom: "quick-codex", Available: false,
		Reason: "the judge could not be run",
		Reports: []RunReport{
			{Label: "unified-codex", Role: RoleReviewer, Panel: "quick-codex", Report: Blocked("the credential was exhausted")},
			{Label: "judge", Role: RoleJudge, Panel: "quick", Report: Unavailable("the judge timed out")},
		},
	})
	for _, want := range []string{"Could not answer (2)", "unified-codex", "judge"} {
		if !strings.Contains(out, want) {
			t.Errorf("a block on a fallback that never reached a verdict is not reported as a gap: %q missing from:\n%s", want, out)
		}
	}
}

func TestTheDiscardedJudgeIDsAreReported(t *testing.T) {
	out := render(&Review{Available: true, Panel: "quick", DiscardedIDs: []string{"f99"}})
	if !strings.Contains(out, "f99") || !strings.Contains(out, "did not issue") {
		t.Errorf("the discarded ids are not reported:\n%s", out)
	}
}

func TestWhatIsAbsentFromTheReviewedCopyIsReported(t *testing.T) {
	out := render(&Review{
		Available: true, Panel: "quick",
		Skipped: []Skipped{{"AGENTS.md", SkipInstructionFile}},
	})
	if !strings.Contains(out, "Absent from the reviewed copy") || !strings.Contains(out, "AGENTS.md") {
		t.Errorf("the filtered paths are not reported:\n%s", out)
	}
}

func TestTheGoodListIsRenderedWhenTheJudgeGivesOne(t *testing.T) {
	out := render(&Review{Available: true, Panel: "quick", Good: []string{"clear naming"}})
	if !strings.Contains(out, "What's good") || !strings.Contains(out, "clear naming") {
		t.Errorf("the what's-good list is missing:\n%s", out)
	}
}

func TestAFindingRendersItsCorroborationAndVerdict(t *testing.T) {
	out := render(&Review{
		Available: true, Panel: "deep",
		Findings: []Finding{{
			Severity: SeverityRed, Path: "a.go", StartLine: ptr(1), Category: "c",
			Issue: "boom", Suggestion: "do not", Reviewer: "security",
			Corroboration: 2, Verdict: &Verdict{Verdict: VerdictUpheld},
		}},
	})
	for _, want := range []string{"security", "2 instances agreed", "validator upheld", "fix: do not"} {
		if !strings.Contains(out, want) {
			t.Errorf("the finding omits %q:\n%s", want, out)
		}
	}
}

func TestLocationRendersEveryShape(t *testing.T) {
	for _, tc := range []struct {
		f    Finding
		want string
	}{
		{Finding{}, "(no file)"},
		{Finding{Path: "a.go"}, "a.go"},
		{Finding{Path: "a.go", StartLine: ptr(4)}, "a.go:4"},
		{Finding{Path: "a.go", StartLine: ptr(4), EndLine: ptr(9)}, "a.go:4-9"},
	} {
		if got := location(tc.f); got != tc.want {
			t.Errorf("location(%+v) = %q, want %q", tc.f, got, tc.want)
		}
	}
}

func TestSeverityGlossCoversTheLadder(t *testing.T) {
	for _, s := range Severities {
		if severityGloss(s) == "" {
			t.Errorf("%s has no gloss", s)
		}
	}
	if severityGloss(Severity("CRITICAL")) != "" {
		t.Error("an invented severity was given a gloss")
	}
}

// A preview that withheld the prompts would not be a preview of what gets
// sent.
func TestThePlanPrintsThePromptsAndTheRuns(t *testing.T) {
	var b bytes.Buffer
	RenderPlan(&b, &Plan{
		Panel: "quick", Manifest: "m", Range: "main...HEAD",
		Material: Material{
			Root:  &Root{Code: "/tmp/x/root", Work: "/tmp/x/work"},
			Notes: []Note{{Path: "notes/rules.md"}},
		},
		Runs: []PlannedRun{{
			Label: "correctness", Role: RoleReviewer, Provider: "claudecode",
			Model: "sonnet", Prompt: "THE ASSEMBLED PROMPT",
		}},
	})
	out := b.String()
	for _, want := range []string{"quick", "/tmp/x/root", "/tmp/x/work", "notes/rules.md",
		"1 run(s) would be made", "nothing was spent", "correctness", "claudecode",
		"sonnet", "THE ASSEMBLED PROMPT"} {
		if !strings.Contains(out, want) {
			t.Errorf("the plan omits %q:\n%s", want, out)
		}
	}
}

func TestThePlanSaysWhenNoReviewNoteApplies(t *testing.T) {
	var b bytes.Buffer
	RenderPlan(&b, &Plan{
		Panel:    "quick",
		Material: Material{Root: &Root{Code: "/r", Work: "/w"}},
	})
	if !strings.Contains(b.String(), "notes:    none apply") {
		t.Errorf("an empty notes list is not reported:\n%s", b.String())
	}
}

// A runner that names no model leaves the CLI's own default, and the preview
// has to say that rather than print an empty column.
func TestThePlanNamesTheDefaultModelExplicitly(t *testing.T) {
	var b bytes.Buffer
	RenderPlan(&b, &Plan{
		Panel:    "quick",
		Material: Material{Root: &Root{Code: "/r", Work: "/w"}},
		Runs:     []PlannedRun{{Label: "x", Role: RoleReviewer, Provider: "claudecode"}},
	})
	if !strings.Contains(b.String(), "the CLI's own default") {
		t.Errorf("an unset model renders as blank:\n%s", b.String())
	}
}

// A finding is read beside the failure it claims and the code it quotes, so a
// reader can check one against the other, and beside what a validator made of
// it.
func TestAFindingRendersItsScenarioEvidenceAndVerdict(t *testing.T) {
	out := render(&Review{
		Available: true, Panel: "deep", Validated: true,
		Findings: []Finding{{
			Severity: SeverityRed, Path: "a.go", StartLine: ptr(1), Category: "correctness",
			Issue: "off by one", FailureScenario: "an empty slice reaches the loop",
			Evidence: "for i := 0; i <= n; i++ {\n\tuse(x[i])", Reviewer: "correctness",
			Verdict: &Verdict{Verdict: VerdictUpheld, Reason: "x[n] is read past the end"},
		}},
	})
	for _, want := range []string{
		"fails when: an empty slice reaches the loop",
		"| for i := 0; i <= n; i++ {",
		"| \tuse(x[i])",
		"validator upheld: x[n] is read past the end",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the finding omits %q:\n%s", want, out)
		}
	}
}

// An unverified finding counts one severity lower than it was filed at, and a
// reader weighing it needs both.
func TestAnUnverifiedFindingIsMarkedWithTheSeverityItWasFiledAt(t *testing.T) {
	out := render(&Review{
		Available: true, Panel: "deep", Validated: true,
		Findings: []Finding{{
			Severity: SeverityAmber, FiledSeverity: SeverityRed, Path: "a.go", StartLine: ptr(4),
			Category: "concurrency", Issue: "racy counter", FailureScenario: "two requests at once",
			Verdict: &Verdict{Verdict: VerdictUnverified, Severity: SeverityAmber, Reason: "no lock is visible either way"},
		}},
	})
	for _, want := range []string{"AMBER", "[unverified, filed RED]", "validator unverified: no lock is visible either way"} {
		if !strings.Contains(out, want) {
			t.Errorf("the unverified finding omits %q:\n%s", want, out)
		}
	}
}

// A pre-existing finding is tagged in the terminal report, and an introduced
// one is not.
func TestAPreexistingFindingIsTaggedInTheReport(t *testing.T) {
	out := render(&Review{
		Available: true, Panel: "deep",
		Findings: []Finding{
			{Severity: SeverityRed, Path: "a.go", StartLine: ptr(4), Category: "old", Issue: "was broken",
				FailureScenario: "x", Origin: OriginPreexisting},
			{Severity: SeverityRed, Path: "b.go", StartLine: ptr(5), Category: "new", Issue: "is broken",
				FailureScenario: "y", Origin: OriginIntroduced},
		},
	})
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.Contains(line, "a.go:4"):
			if !strings.Contains(line, "[pre-existing]") {
				t.Errorf("the pre-existing finding is not tagged: %q", line)
			}
		case strings.Contains(line, "b.go:5"):
			if strings.Contains(line, "pre-existing") {
				t.Errorf("an introduced finding is tagged: %q", line)
			}
		}
	}
	if !strings.Contains(out, "[pre-existing]") {
		t.Errorf("no finding is tagged:\n%s", out)
	}
}

// A rejection stands only on the code it cites, so the rejected finding is
// listed beside its disproof rather than only counted.
func TestARejectedFindingIsListedWithItsDisproof(t *testing.T) {
	out := render(&Review{
		Available: true, Panel: "deep", Validated: true, DroppedByValidator: 1,
		Rejected: []Finding{{
			Severity: SeverityRed, Path: "b.go", StartLine: ptr(9), Category: "correctness",
			Issue: "nil dereference", FailureScenario: "a request with no user",
			Verdict: &Verdict{Verdict: VerdictRejected, Reason: "auth.go:12 refuses a request with no user"},
		}},
	})
	for _, want := range []string{
		"Rejected by a validator (1)", "b.go:9", "nil dereference",
		"fails when: a request with no user", "disproof: auth.go:12 refuses a request with no user",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the rejected finding omits %q:\n%s", want, out)
		}
	}
}

// A reviewer that filed nothing gave a clean review only through the attacks
// it says it tried, and one that names none is said to.
func TestAReviewerThatFoundNothingListsTheAttacksItTried(t *testing.T) {
	clean := Answered(nil)
	clean.Attacks = []string{"an empty body: rejected by the decoder", "a replayed token: expiry checked"}
	out := render(&Review{
		Available: true, Panel: "standard", Validated: true,
		Reports: []RunReport{
			{Label: "attacker", Role: RoleReviewer, Report: clean},
			{Label: "security", Role: RoleReviewer, Report: Answered(nil)},
		},
	})
	for _, want := range []string{
		"Attacks tried by the reviewers that reported nothing",
		"attacker:", "- an empty body: rejected by the decoder", "- a replayed token: expiry checked",
		"security: named none",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the attacks omit %q:\n%s", want, out)
		}
	}
}

// Findings nothing tried to disprove read exactly like upheld ones unless the
// report says so.
func TestAnUncheckedReviewSaysItsFindingsWereNotChecked(t *testing.T) {
	findings := []Finding{{Severity: SeverityRed, Path: "a.go", StartLine: ptr(1), Issue: "one"}}
	if out := render(&Review{Available: true, Panel: "custom", Findings: findings}); !strings.Contains(out, "not checked") {
		t.Errorf("an unvalidated review does not say its findings were not checked:\n%s", out)
	}
	if out := render(&Review{Available: true, Panel: "deep", Validated: true, Findings: findings}); strings.Contains(out, "not checked") {
		t.Errorf("a validated review says its findings were not checked:\n%s", out)
	}
}

// A finding refused for stating no failure scenario is counted where the run
// is accounted for.
func TestTheRefusedCountIsReported(t *testing.T) {
	refused := Answered(nil)
	refused.Refused = 3
	out := render(&Review{
		Available: true, Panel: "deep", Validated: true,
		Reports: []RunReport{{Label: "correctness", Role: RoleReviewer, Report: refused}},
	})
	if !strings.Contains(out, "3 refused for stating no failure scenario") {
		t.Errorf("the refused count is not reported:\n%s", out)
	}
}

// A reviewed file and a model's prose are both untrusted, and an escape
// sequence quoted from either reaches the terminal as visible text rather than
// moving the cursor or erasing lines. Tabs and newlines are layout, and stay.
func TestTheTerminalReportShowsEscapeSequencesRatherThanSendingThem(t *testing.T) {
	const esc = "\x1b[1A\x1b[2K"
	attacked := Answered(nil)
	attacked.Attacks = []string{"tried " + esc + "a replay"}
	out := render(&Review{
		Available: true, Panel: "deep", Validated: true,
		Findings: []Finding{{
			Severity: SeverityRed, Path: "a.go", StartLine: ptr(3), Category: "correctness" + esc,
			Issue: "bad", FailureScenario: "a request " + esc + "with no user",
			Evidence: "\tx := \"" + esc + "\"\n\ty := 2\r", Reviewer: "attacker" + esc,
			Verdict: &Verdict{Verdict: VerdictUpheld, Reason: "reached " + esc},
		}},
		Rejected: []Finding{{
			Severity: SeverityAmber, Path: "b.go", Category: "c", Issue: "gone",
			Verdict: &Verdict{Verdict: VerdictRejected, Reason: "disproved " + esc + "by b.go:1"},
		}},
		Reports: []RunReport{{Label: "security", Role: RoleReviewer, Report: attacked}},
	})
	if strings.ContainsAny(out, "\x1b\r") {
		t.Errorf("the report carries a raw control byte: %q", out)
	}
	for _, want := range []string{
		`a request \x1b[1A\x1b[2Kwith no user`,
		"        | \tx := \"\\x1b[1A\\x1b[2K\"\n        | \ty := 2\\x0d\n",
		`disproof: disproved \x1b[1A\x1b[2Kby b.go:1`,
		`- tried \x1b[1A\x1b[2Ka replay`,
		`correctness\x1b[1A\x1b[2K`,
		`attacker\x1b[1A\x1b[2K`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the report omits %q:\n%s", want, out)
		}
	}
}

// A C1 control and a byte that is not UTF-8 are both read as controls by some
// terminals, and DEL is a control everywhere; each is shown, not sent.
func TestVisibleEscapesEveryControlButTabAndNewline(t *testing.T) {
	for in, want := range map[string]string{
		"a\tb\nc":    "a\tb\nc",
		"\x7f":       `\x7f`,
		"\u009b2J":   `\u009b2J`,
		"\x9b2J":     `\x9b2J`,
		"\x00\x07":   `\x00\x07`,
		"naïve — ok": "naïve — ok",
	} {
		if got := visible(in); got != want {
			t.Errorf("visible(%q) = %q, want %q", in, got, want)
		}
	}
}

// Each block of the report ends in a blank line, so the next one starts on a
// line of its own rather than running on from the last line of this one.
func TestEveryReportBlockEndsInABlankLine(t *testing.T) {
	clean := Answered(nil)
	clean.Attacks = []string{"a replayed token"}
	out := render(&Review{
		Available: true, Panel: "deep",
		Findings: []Finding{{
			Severity: SeverityRed, Path: "a.go", StartLine: ptr(1), Category: "correctness",
			Issue: "off by one", Evidence: "x[n]", Reviewer: "correctness",
		}},
		Rejected: []Finding{{
			Severity: SeverityAmber, Path: "b.go", StartLine: ptr(9), Category: "correctness",
			Issue: "nil dereference", Verdict: &Verdict{Verdict: VerdictRejected, Reason: "auth.go:12 refuses it"},
		}},
		Reports: []RunReport{
			{Label: "attacker", Role: RoleReviewer, Report: clean},
			{Label: "security", Role: RoleReviewer, Report: Answered(nil)},
		},
	})
	for _, want := range []string{
		"or no validator run answered.\n\nRED",
		"      evidence:\n        | x[n]\n",
		"disproof: auth.go:12 refuses it\n\nRan and reported nothing",
		"  security: named none\n\nReview record:",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the report does not carry %q:\n%s", want, out)
		}
	}
}

// A finding no validator was asked about carries no validator line.
func TestAFindingNoValidatorSawHasNoVerdictLine(t *testing.T) {
	if v := verdictLine(Finding{Severity: SeverityRed}); v != "" {
		t.Errorf("a finding no validator saw has the verdict line %q", v)
	}
	out := render(&Review{
		Available: true, Panel: "deep", Validated: true,
		Findings: []Finding{{Severity: SeverityRed, Path: "a.go", StartLine: ptr(1), Category: "c", Issue: "boom", Reviewer: "security"}},
	})
	if strings.Contains(out, "validator") {
		t.Errorf("a finding no validator saw is reported with a verdict:\n%s", out)
	}
}

// Unverified findings the judge dropped and agtk put back are named exactly
// when there are any.
func TestReattachedUnverifiedFindingsAreNamedOnlyWhenThereAreAny(t *testing.T) {
	const notice = "unverified finding(s) without naming a finding it merged them into"
	if out := render(&Review{Available: true, Panel: "deep"}); strings.Contains(out, notice) {
		t.Errorf("a review that put nothing back says it did:\n%s", out)
	}
	out := render(&Review{Available: true, Panel: "deep", ReattachedUnverifiedIDs: []string{"f2"}})
	if !strings.Contains(out, "The judge dropped 1 "+notice+"; they were put back as they stood: f2") {
		t.Errorf("a put-back unverified finding is not named:\n%s", out)
	}
}

// terminalSafe reports every byte it was given as written, so a caller
// counting bytes sees the input's length rather than the escaped output's.
func TestTerminalSafeReportsTheBytesItWasGiven(t *testing.T) {
	var b bytes.Buffer
	in := []byte("plain\x1b[2Kline\n")
	n, err := terminalSafe{&b}.Write(in)
	if err != nil || n != len(in) {
		t.Errorf("Write returned %d, %v; want %d, nil", n, err, len(in))
	}
	if b.String() != `plain\x1b[2Kline`+"\n" {
		t.Errorf("wrote %q", b.String())
	}
}

// A plan with no judge run says its reviewers' findings are the review, and a
// plan with one does not.
func TestThePlanSaysWhenThePanelRunsNoJudge(t *testing.T) {
	plan := &Plan{
		Panel:    "solo",
		Material: Material{Root: &Root{Code: "/r", Work: "/w"}},
		Runs:     []PlannedRun{{Label: "unified", Role: RoleReviewer, Provider: "claudecode"}},
	}
	var b bytes.Buffer
	RenderPlan(&b, plan)
	if !strings.Contains(b.String(), "runs no judge") {
		t.Errorf("a judge-less plan does not say so:\n%s", b.String())
	}

	if strings.Contains(b.String(), "validated") {
		t.Errorf("a plan with no validator says its findings are validated:\n%s", b.String())
	}

	plan.Validator = &PlannedRun{Label: "validator", Role: RoleValidator, Provider: "claudecode"}
	b.Reset()
	RenderPlan(&b, plan)
	if !strings.Contains(b.String(), "once suppressed and validated") {
		t.Errorf("a validating judge-less plan does not say its findings are validated:\n%s", b.String())
	}

	plan.Runs = append(plan.Runs, PlannedRun{Label: "judge", Role: RoleJudge, Provider: "claudecode"})
	b.Reset()
	RenderPlan(&b, plan)
	if strings.Contains(b.String(), "runs no judge") {
		t.Errorf("a judged plan says it runs no judge:\n%s", b.String())
	}
}

func TestAReviewThatDoesNotVouchSaysWhy(t *testing.T) {
	const line = "does not vouch"
	out := render(&Review{Available: true, Reported: Reported{Reason: "the caller named the panel"}})
	if !strings.Contains(out, line) || !strings.Contains(out, "the caller named the panel\n\n") {
		t.Errorf("the reason is not reported:\n%s", out)
	}
	if out := render(&Review{Available: true, Reported: Reported{Vouched: true}}); strings.Contains(out, line) {
		t.Errorf("a review that vouches says it does not:\n%s", out)
	}
}

// What a run withheld, put back or could not match is told, since a review without it
// looks the same as one where none of it happened.
func TestAReviewTellsWhatItWithheldAndWhatItCouldNotCheck(t *testing.T) {
	out := render(&Review{Available: true, Panel: "deep",
		Findings:      []Finding{{Severity: SeverityRed, Path: "a.go", StartLine: ptr(1), Issue: "first\nsecond", NotValidated: true}},
		ReattachedIDs: []string{"f1", "f2"},
		Suppressed:    []Suppression{{Finding: Finding{Path: "b.go", StartLine: ptr(2), Category: "security"}, Reason: "said before"}},
		Threads:       ThreadsRead([]Thread{{Fingerprint: "0123456789ab", Version: FingerprintVersion + "x"}}),
	})
	for _, want := range []string{
		"validator did not answer, so nothing checked this finding",
		"The judge dropped 2 prompt-injection finding(s); they were put back, because that category is not the judge's to drop: f1, f2",
		"Already on the pull request (1), so not posted again:\n  - b.go:2  security — said before\n",
		"1 existing thread(s) carry a fingerprint from another scheme version",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the review omits %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\nsecond") {
		t.Errorf("the second line of an issue starts a row of its own:\n%s", out)
	}
}

// A document a note includes and the base does not hold is named: the reviewer runs
// without it.
func TestAPlanNamesTheDocumentsItCouldNotInclude(t *testing.T) {
	var out strings.Builder
	RenderPlan(&out, &Plan{Material: Material{Root: &Root{}}, MissingIncludes: []string{"docs/A.md", "docs/B.md"}})
	if want := "missing:  docs/A.md, docs/B.md (absent at the "; !strings.Contains(out.String(), want) {
		t.Errorf("the plan omits %q:\n%s", want, out.String())
	}
}
