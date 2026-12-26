package reviewrun

import (
	"fmt"
	"io"
	"strings"

	"github.com/pedromvgomes/agentic-toolkit/internal/termsafe"
)

// Render writes a review as the triage tables a person reads.
//
// Numbered continuously across severities, so somebody can say "fix 1, 4 and
// 7" without saying which table they meant.
//
// Everything written passes through terminalSafe: a finding quotes the
// reviewed file and the models' prose verbatim, and either can carry escape
// sequences that would otherwise move the cursor or rewrite the operator's
// screen.
func Render(w io.Writer, r *Review) {
	w = terminalSafe{w}
	fmt.Fprintf(w, "manifest: %s\n", r.Manifest)
	fmt.Fprintf(w, "range:    %s\n", r.Range)
	fmt.Fprintf(w, "panel:    %s\n", r.Panel)
	if r.FallbackFrom != "" {
		fmt.Fprintf(w, "fallback: %s -> %s (provider %s)\n", r.FallbackFrom, r.Panel, r.FallbackCause())
	}
	fmt.Fprintln(w)

	if !r.Available {
		fmt.Fprintf(w, "This review could not reach a verdict: %s\n\n", r.Reason)
		renderRuns(w, r)
		return
	}

	if !r.Validated {
		fmt.Fprintln(w, "These findings were not checked: this panel does not validate, or no validator run answered.")
		fmt.Fprintln(w)
	}

	n := 0
	for _, sev := range Severities {
		group := findingsAt(r.Findings, sev)
		if len(group) == 0 {
			continue
		}
		fmt.Fprintf(w, "%s — %s\n", sev, severityGloss(sev))
		for _, f := range group {
			n++
			renderFinding(w, n, f)
		}
		fmt.Fprintln(w)
	}

	if len(r.Findings) == 0 {
		fmt.Fprintln(w, "No findings survived the panel.")
		fmt.Fprintln(w)
	}

	renderRejected(w, r.Rejected)

	if len(r.Good) > 0 {
		fmt.Fprintln(w, "What's good")
		for _, g := range r.Good {
			fmt.Fprintf(w, "  - %s\n", g)
		}
		fmt.Fprintln(w)
	}

	renderRuns(w, r)
	fmt.Fprintf(w, "Review record: %s\n", r.Record())
}

// renderFinding writes one numbered row.
//
// The failure scenario and the quoted code sit beside the claim, so a reader
// can check one against the other without opening the file. An unverified
// finding is marked and names the severity it was filed at: it counts one step
// lower, and a reader weighing it needs both. A pre-existing finding is marked
// too; an introduced one carries no tag, since that is what a finding is unless
// it says otherwise.
func renderFinding(w io.Writer, n int, f Finding) {
	head := fmt.Sprintf("  %2d. %s  %s", n, location(f), f.Category)
	if f.Unverified() {
		head += "  [unverified"
		if f.FiledSeverity != "" {
			head += ", filed " + string(f.FiledSeverity)
		}
		head += "]"
	}
	if f.Origin == OriginPreexisting {
		head += "  [pre-existing]"
	}
	fmt.Fprintln(w, head)
	writeIndented(w, "      ", "", f.Issue)
	if f.FailureScenario != "" {
		writeIndented(w, "      ", "fails when: ", f.FailureScenario)
	}
	if e := strings.TrimRight(f.Evidence, "\n"); strings.TrimSpace(e) != "" {
		fmt.Fprintln(w, "      evidence:")
		for _, line := range strings.Split(e, "\n") {
			fmt.Fprintf(w, "        | %s\n", line)
		}
	}
	if f.Suggestion != "" {
		writeIndented(w, "      ", "fix: ", f.Suggestion)
	}
	if v := verdictLine(f); v != "" {
		writeIndented(w, "      ", "", v)
	}
	detail := fmt.Sprintf("      — %s", f.Reviewer)
	if f.Corroboration > 1 {
		detail += fmt.Sprintf(", %d instances agreed", f.Corroboration)
	}
	fmt.Fprintln(w, detail)
}

// verdictLine says what a validator made of a finding, with its reason, and is
// empty when no validator was asked.
func verdictLine(f Finding) string {
	switch {
	case f.Verdict != nil && f.Verdict.Reason != "":
		return fmt.Sprintf("validator %s: %s", f.Verdict.Verdict, f.Verdict.Reason)
	case f.Verdict != nil:
		return "validator " + f.Verdict.Verdict
	case f.NotValidated:
		return "validator did not answer, so nothing checked this finding"
	}
	return ""
}

// renderRejected lists the findings a validator rejected, each beside the
// disproof that rejected it.
//
// Listed rather than counted: a rejection stands only on the code it cites, and
// a reader can check that citation against the failure scenario it answers.
func renderRejected(w io.Writer, rejected []Finding) {
	if len(rejected) == 0 {
		return
	}
	fmt.Fprintf(w, "Rejected by a validator (%d):\n", len(rejected))
	for _, f := range rejected {
		fmt.Fprintf(w, "  - %s  %s  %s\n", location(f), f.Category, f.Severity)
		writeIndented(w, "      ", "", f.Issue)
		if f.FailureScenario != "" {
			writeIndented(w, "      ", "fails when: ", f.FailureScenario)
		}
		if f.Verdict != nil && f.Verdict.Reason != "" {
			writeIndented(w, "      ", "disproof: ", f.Verdict.Reason)
		}
	}
	fmt.Fprintln(w)
}

// writeIndented writes label and text under indent, holding every line of a
// multi-line text at the same indent so it stays inside the row it belongs to.
func writeIndented(w io.Writer, indent, label, text string) {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	fmt.Fprintf(w, "%s%s%s\n", indent, label, lines[0])
	pad := indent + strings.Repeat(" ", len([]rune(label)))
	for _, line := range lines[1:] {
		fmt.Fprintf(w, "%s%s\n", pad, line)
	}
}

// renderRuns reports what ran, what did not answer, and who had no opinion.
//
// A reviewer that ran and found nothing gets a line. Absent from the tables it
// looks identical to a reviewer that never ran, and the two mean opposite
// things: one is evidence, the other is a gap.
func renderRuns(w io.Writer, r *Review) {
	if _, missing := r.Superseded(); len(missing) > 0 {
		fmt.Fprintf(w, "Could not answer (%d):\n", len(missing))
		for _, run := range missing {
			fmt.Fprintf(w, "  - %s: %s\n", run.Label, run.Report.Reason)
		}
		fmt.Fprintln(w)
	}
	if silent := r.Silent(); len(silent) > 0 {
		names := make([]string, 0, len(silent))
		for _, run := range silent {
			names = append(names, run.Label)
		}
		fmt.Fprintf(w, "Ran and reported nothing: %s\n\n", strings.Join(names, ", "))
		renderAttacks(w, silent)
	}
	if len(r.ReattachedIDs) > 0 {
		fmt.Fprintf(w, "The judge dropped %d prompt-injection finding(s); they were put back, because that category is not the judge's to drop: %s\n\n",
			len(r.ReattachedIDs), strings.Join(r.ReattachedIDs, ", "))
	}
	if len(r.ReattachedUnverifiedIDs) > 0 {
		fmt.Fprintf(w, "The judge dropped %d unverified finding(s) without naming a finding it merged them into; they were put back as they stood: %s\n\n",
			len(r.ReattachedUnverifiedIDs), strings.Join(r.ReattachedUnverifiedIDs, ", "))
	}
	if len(r.DiscardedIDs) > 0 {
		fmt.Fprintf(w, "The judge returned %d id(s) this review did not issue, and they were discarded: %s\n\n",
			len(r.DiscardedIDs), strings.Join(r.DiscardedIDs, ", "))
	}
	if len(r.Skipped) > 0 {
		fmt.Fprintf(w, "Absent from the reviewed copy (%d):\n", len(r.Skipped))
		for _, line := range summariseSkipped(r.Skipped) {
			fmt.Fprintf(w, "  - %s\n", line)
		}
		fmt.Fprintln(w)
	}
	if reason := r.Reported.Reason; reason != "" {
		fmt.Fprintf(w, "This review does not vouch that it lists every finding still present, so one it does not report is not shown to be fixed: %s\n\n", reason)
	}
	renderThreads(w, r)
}

// renderAttacks lists what each reviewer that reported nothing says it tried.
//
// A reviewer that files nothing gave a clean review only through this list. One
// that names no attack is said to, because an empty list and a run that never
// looked print the same nothing.
func renderAttacks(w io.Writer, silent []RunReport) {
	fmt.Fprintln(w, "Attacks tried by the reviewers that reported nothing:")
	for _, run := range silent {
		if len(run.Report.Attacks) == 0 {
			fmt.Fprintf(w, "  %s: named none\n", run.Label)
			continue
		}
		fmt.Fprintf(w, "  %s:\n", run.Label)
		for _, a := range run.Report.Attacks {
			writeIndented(w, "    ", "- ", a)
		}
	}
	fmt.Fprintln(w)
}

// renderThreads says what the pull request already carried and what that
// withheld.
//
// A review that found nothing already said and a review whose thread list
// never arrived print the same tables, and they mean opposite things: the
// first checked, the second does not know. A thread read that failed is
// therefore stated, because "nothing was suppressed" is the output of both.
func renderThreads(w io.Writer, r *Review) {
	if !r.Threads.Available {
		// A review of a working tree reads no threads and has none to report:
		// there is no pull request holding any. Only a read that was attempted
		// and failed carries a reason.
		if r.Threads.Reason == "" {
			return
		}
		fmt.Fprintf(w, "Could not read the existing threads on this pull request: %s\n", r.Threads.Reason)
		fmt.Fprintf(w, "Nothing was withheld, so this review may repeat what the pull request already carries.\n\n")
		return
	}
	if read := r.Threads.Count(); read > 0 {
		identified := len(r.Threads.Identified())
		if identified == 0 {
			fmt.Fprintf(w, "%d existing thread(s) read, none carrying a fingerprint this run can match. Nothing could be withheld on identity.\n\n", read)
		} else {
			fmt.Fprintf(w, "%d existing thread(s) read, %d carrying a fingerprint this run can match.\n\n", read, identified)
		}
	}
	if n := len(r.Suppressed); n > 0 {
		fmt.Fprintf(w, "Already on the pull request (%d), so not posted again:\n", n)
		for _, s := range r.Suppressed {
			fmt.Fprintf(w, "  - %s  %s — %s\n", location(s.Finding), s.Finding.Category, s.Reason)
		}
		fmt.Fprintln(w)
	}
	if other := r.Threads.AtOtherVersion(); len(other) > 0 {
		fmt.Fprintf(w, "%d existing thread(s) carry a fingerprint from another scheme version, which identifies nothing this run computes; a finding matching one is posted again.\n\n",
			len(other))
	}
}

// findingsAt returns the findings carrying one severity, in report order.
func findingsAt(findings []Finding, sev Severity) []Finding {
	var out []Finding
	for _, f := range findings {
		if f.Severity == sev {
			out = append(out, f)
		}
	}
	return out
}

// location renders where a finding is.
func location(f Finding) string {
	if f.Path == "" {
		return "(no file)"
	}
	if !f.HasLine() {
		return f.Path
	}
	return f.Path + ":" + lineRange(f)
}

// severityGloss says what a severity obliges.
func severityGloss(s Severity) string {
	switch s {
	case SeverityRed:
		return "must fix before merge"
	case SeverityAmber:
		return "should fix"
	case SeverityGreen:
		return "nice to have"
	}
	return ""
}

// RenderPlan writes what a review would do and what it would send.
//
// The prompts quote the reviewed files, so the plan passes through
// terminalSafe as a review does.
func RenderPlan(w io.Writer, p *Plan) {
	w = terminalSafe{w}
	fmt.Fprintf(w, "manifest: %s\n", p.Manifest)
	fmt.Fprintf(w, "range:    %s\n", p.Range)
	fmt.Fprintf(w, "panel:    %s\n", p.Panel)
	fmt.Fprintf(w, "root:     %s\n", p.Material.Root.Code)
	fmt.Fprintf(w, "workdir:  %s\n", p.Material.Root.Work)
	if notes := p.Material.NotePaths(); len(notes) > 0 {
		fmt.Fprintf(w, "notes:    %s\n", strings.Join(notes, ", "))
	} else {
		fmt.Fprintf(w, "notes:    none apply at the %s\n", RulesAt(p.RulesBase))
	}
	for _, n := range p.Material.AppliedStackNotes() {
		fmt.Fprintf(w, "stack:    %s from %s\n", n.Name, describeStack(n.Stack, RulesAt(p.RulesBase)))
	}
	if len(p.MissingIncludes) > 0 {
		fmt.Fprintf(w, "missing:  %s (absent at the %s)\n",
			strings.Join(p.MissingIncludes, ", "), RulesAt(p.RulesBase))
	}
	fmt.Fprintf(w, "\n%d run(s) would be made, and nothing was spent:\n", len(p.Runs))
	if v := p.Validator; v != nil {
		model := v.Model
		if model == "" {
			model = "the CLI's own default"
		}
		fmt.Fprintf(w, "Up to one validator run (%s, %s) is added per distinct candidate finding, which is not known until the reviewers answer.\n\n", v.Provider, model)
	} else {
		fmt.Fprintf(w, "This panel does not validate, so its findings are not checked by a validator.\n\n")
	}
	if !p.Judged() {
		checked := "once suppressed"
		if p.Validator != nil {
			checked = "once suppressed and validated"
		}
		fmt.Fprintf(w, "This panel runs no judge, so what its reviewers find, %s, is the review.\n\n", checked)
	}
	for _, run := range p.Runs {
		model := run.Model
		if model == "" {
			model = "the CLI's own default"
		}
		fmt.Fprintf(w, "  %s (%s) — %s, %s\n", run.Label, run.Role, run.Provider, model)
	}
	for _, run := range p.Runs {
		fmt.Fprintf(w, "\n%s\n=== prompt for %s (%d bytes) ===\n%s\n",
			strings.Repeat("-", 72), run.Label, len(run.Prompt), run.Prompt)
	}
}

// terminalSafe writes what it is given with every control character other than
// tab and newline replaced by a visible escape: the C0 controls including ESC
// and CR, DEL, the C1 controls U+0080 to U+009F, and any byte that is not valid
// UTF-8, which an 8-bit terminal can read as a C1 control. Text a reviewed file
// or a model wrote reaches the terminal as text, never as a live escape
// sequence.
//
// Each Write is escaped on its own, so a multi-byte character split across two
// writes would be escaped byte by byte; every fmt.Fprint call is one Write,
// which keeps each character whole.
type terminalSafe struct{ w io.Writer }

func (t terminalSafe) Write(p []byte) (int, error) {
	if _, err := io.WriteString(t.w, visible(string(p))); err != nil {
		return 0, err
	}
	return len(p), nil
}

// visible replaces every control character in s other than tab and newline
// with its escape — \x1b for a C0 control or DEL, \u009b for a C1 control —
// and every byte that is not valid UTF-8 with its \x escape.
func visible(s string) string { return termsafe.Visible(s) }

// describeStack names a Stack and the commit its notes were read at: the
// pinned commit for a remote Stack, the commit at names, as RulesAt does, for
// one in the repo's own tree.
func describeStack(s NoteStack, at string) string {
	if s.URL == "" {
		return s.Path + " at the " + at
	}
	if s.Path == "" {
		return s.URL + " at " + s.SHA
	}
	return s.URL + " " + s.Path + " at " + s.SHA
}
