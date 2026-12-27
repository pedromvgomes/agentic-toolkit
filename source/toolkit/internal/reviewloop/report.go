package reviewloop

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
	"github.com/pedromvgomes/agentic-toolkit/internal/termsafe"
)

// ReportOptions are the phase a report is made of and how it is printed.
type ReportOptions struct {
	Phase string
	// JSON prints the report's data rather than its markdown.
	JSON bool
}

// reportListCap is the most rows the markdown lists of one kind. The rows past
// it are counted on a line of their own, so none is dropped silently.
const reportListCap = 50

// reportRowCaps are the row caps comment renders under, loosest first. The
// last lists no row and leaves each list its heading and its count.
var reportRowCaps = []int{reportListCap, 25, 10, 3, 0}

// reportLimit is the most characters comment lets a report reach, below the
// 65,536 GitHub accepts in one comment.
const reportLimit = 60000

// reportSeverities are the severities a pass's findings are counted by.
var reportSeverities = []string{"RED", "AMBER", "GREEN"}

// reportOutcomes are the outcomes a pass's entries are counted by, in the
// order the table prints them. escalated is a finding left for a person; left
// and noted are a GREEN remark's. A GREEN remark fixed counts as fixed.
var reportOutcomes = []string{"fixed", "unfixed", "dismissed", "deferred", "accepted", "carried", "asked", "escalated", "left", "noted"}

// reportOutcomeHeads are the table's headings for reportOutcomes.
var reportOutcomeHeads = []string{"fixed", "unfixed", "dismissed", "deferred", "accepted", "carried", "asked", "left for a person", "GREEN left", "GREEN noted"}

// report is the account `loop report` prints of a phase's ledger. Every field
// is read from the ledger, or from git for an unreviewed commit's subject.
type report struct {
	Phase   string `json:"phase"`
	Outcome string `json:"outcome"`
	// Then is the outcome a phase due the Dismissal check answers once the
	// check is recorded, and empty when it answers none.
	Then string `json:"then,omitempty"`
	// Step is the open step's name when the outcome is open or rejected.
	Step  string `json:"step,omitempty"`
	Clean bool   `json:"clean"`
	// Reason is why a rejected phase is rejected, and Violations every
	// violation of the reports that were.
	Reason     string         `json:"reason,omitempty"`
	Violations []string       `json:"violations,omitempty"`
	Max        int64          `json:"max"`
	Taken      int64          `json:"passes_taken"`
	Passes     []reportPass   `json:"passes"`
	Unreviewed []reportCommit `json:"unreviewed"`
	// OtherCommits is the commits the steps landed that no finding's fix names.
	OtherCommits []reportOther `json:"other_commits"`
	// WorthFixing is the findings decided worth fixing, however each ended.
	WorthFixing []reportWorthFixing `json:"worth_fixing"`
	Dismissals  []reportDismissal   `json:"dismissals"`
	Deferrals   []reportDeferral    `json:"deferrals"`
	Accepted    []reportAcceptance  `json:"accepted"`
	// Redesigns is every finding a redesign was run for, however it ended.
	Redesigns []reportRedesign `json:"redesigns"`
	// Carried and Asked are the findings a redesign did not close that stand.
	Carried []reportFinding `json:"carried"`
	Asked   []reportFinding `json:"asked"`
	// Answers is every answer of the owner applied to the phase.
	Answers []reportAnswer `json:"answers"`
	// Standing is the findings left for a person.
	Standing []reportFinding `json:"standing"`
	// Unfixed is the findings a stalled phase's last step left unfixed.
	Unfixed []string `json:"unfixed"`
}

type reportPass struct {
	Pass     int64            `json:"pass"`
	Found    map[string]int64 `json:"found"`
	Outcomes map[string]int64 `json:"outcomes"`
}

type reportCommit struct {
	SHA     string `json:"sha"`
	Subject string `json:"subject,omitempty"`
}

type reportOther struct {
	SHA string `json:"sha"`
	// Step is pass or check, and Pass the pass it is or follows.
	Step   string `json:"step"`
	Pass   int64  `json:"pass"`
	Reason string `json:"reason"`
}

type reportFinding struct {
	Fingerprint string `json:"fingerprint"`
	Pass        int64  `json:"pass"`
	Path        string `json:"path,omitempty"`
	Line        int64  `json:"line,omitempty"`
}

// reportWorthFixing is a finding with what reaches its scenario, who loses
// what by it and the unlikely conditions it depends on.
type reportWorthFixing struct {
	reportFinding
	Outcome     string `json:"outcome"`
	ReachableBy string `json:"reachable_by"`
	Loses       string `json:"loses"`
	Needs       []Need `json:"needs,omitempty"`
}

// reportRedesign is a finding a redesign was run for: the commit that fixed
// it, when one did, and the fix it replaced.
type reportRedesign struct {
	reportFinding
	Outcome  string `json:"outcome"`
	Commit   string `json:"commit,omitempty"`
	Replaces string `json:"replaces,omitempty"`
}

type reportDismissal struct {
	reportFinding
	// Ground is the named ground the finding was dismissed on, and Because what
	// the entry gives for it. A plain dismissal has neither, and one that rests
	// on its scenario's unlikely conditions has Needs, with or without Because.
	Ground  string `json:"ground,omitempty"`
	Because string `json:"because,omitempty"`
	// Gap is why a no-gain finding's gap was left open.
	Gap      string   `json:"gap,omitempty"`
	Needs    []Need   `json:"needs,omitempty"`
	Reason   string   `json:"reason"`
	Evidence []string `json:"evidence"`
	// Check is the Dismissal check's verdict: agree, overturn, superseded, or
	// unchecked when no check reached it.
	Check string `json:"check"`
}

// checkedByOwner stands for the Dismissal check's verdict on a deferral the
// owner chose.
const checkedByOwner = "owner"

type reportDeferral struct {
	reportFinding
	Issue string `json:"issue"`
	// Check is as a dismissal's, or checkedByOwner for a deferral the owner
	// chose, which no check judges.
	Check string `json:"check"`
}

// reportAnswer is what the owner decided about a finding or a rejected step.
type reportAnswer struct {
	About  string `json:"about"`
	Option string `json:"option"`
	How    string `json:"how,omitempty"`
	By     string `json:"by"`
	URL    string `json:"url"`
}

type reportAcceptance struct {
	Fingerprint string `json:"fingerprint"`
	Risk        string `json:"risk"`
	Tracked     string `json:"tracked"`
	// SameAs is the finding the owner accepted whose risk this one repeats, and
	// is empty for one the owner accepted itself.
	SameAs string `json:"same_as,omitempty"`
	// Match is the finding that was matched, and is nil for one the owner
	// accepted itself: Risk is what they said of the other.
	Match *reportMatch `json:"match,omitempty"`
}

// reportMatch is what tells the owner whether a finding is the risk they accepted.
type reportMatch struct {
	reportFinding
	Severity string `json:"severity"`
	Category string `json:"category"`
	// Scenario is the finding's failure scenario, or its issue when it has none.
	Scenario string `json:"scenario"`
	// Reason is why the triager judged the two one risk.
	Reason string `json:"reason"`
	// Check is as a dismissal's.
	Check string `json:"check"`
}

func matchOf(e obj) *reportMatch {
	f, _ := e["finding"].(obj)
	m := reportMatch{reportFinding: findingOf(e), Severity: ledgerdoc.AsString(e["severity"]), Category: ledgerdoc.AsString(e["category"]),
		Scenario: ledgerdoc.AsString(f["failure_scenario"]), Reason: ledgerdoc.AsString(e["reason"]), Check: verdictOf(e)}
	if strings.TrimSpace(m.Scenario) == "" {
		m.Scenario = ledgerdoc.AsString(f["issue"])
	}
	return &m
}

// verdictOf is the Dismissal check's verdict on e, or unchecked.
func verdictOf(e obj) string {
	if check := ledgerdoc.AsString(e["dismissal_check"]); check != "" {
		return check
	}
	return "unchecked"
}

// Report prints an account of the phase's ledger: what the phase does next,
// what each pass found and how each finding ended, and every decision that
// leaves the phase short of clean. It reads the ledger without its lock, as
// Status does, and writes nothing. A phase with no ledger, or a lost one, has
// nothing to report and is refused.
func Report(o Options, r ReportOptions) (int, error) {
	lp := newLoop(o)
	return lp.finish(lp.report(r))
}

func (lp *loop) report(r ReportOptions) error {
	h, _, err := homeHere(lp.git, r.Phase)
	if err != nil {
		return err
	}
	ledger, lost, err := load(lp.git, h)
	if err != nil {
		return err
	}
	if ledger == nil {
		if lost == "" {
			lost = "absent"
		}
		return ledgerdoc.Refuse("no ledger to report (%s)", lost)
	}
	// The markdown lists at most reportListCap commits, so only those subjects
	// are looked up; the JSON carries them all.
	subjects := -1
	if !r.JSON {
		subjects = reportListCap
	}
	rep, err := ledger.report(r.Phase, subjects)
	if err != nil {
		return err
	}
	if r.JSON {
		return ledgerdoc.Print(lp.Stdout, rep)
	}
	_, err = io.WriteString(lp.Stdout, rep.comment())
	return err
}

// report reads the phase's ledger. It looks up the subject of the first
// subjects unreviewed commits, or of all of them when subjects is negative.
func (l *Ledger) report(phase string, subjects int) (report, error) {
	st, err := l.state()
	if err != nil {
		return report{}, err
	}
	entries := l.Entries()
	rep := report{
		Phase:        phase,
		Outcome:      ledgerdoc.AsString(st["next"]),
		Then:         ledgerdoc.AsString(st["then"]),
		Reason:       ledgerdoc.AsString(st["reason"]),
		Max:          ledgerdoc.AsInt(l.doc["max"]),
		Taken:        passes(l.doc),
		Passes:       reportPasses(l.doc, entries),
		Unreviewed:   []reportCommit{},
		OtherCommits: reportOthers(l.doc),
		WorthFixing:  []reportWorthFixing{},
		Dismissals:   []reportDismissal{},
		Deferrals:    []reportDeferral{},
		Accepted:     reportAcceptances(l.doc, entries),
		Redesigns:    []reportRedesign{},
		Carried:      reportHandedOn(l.doc, entries, "carried"),
		Asked:        reportHandedOn(l.doc, entries, "asked"),
		Answers:      []reportAnswer{},
		Standing:     slices.DeleteFunc(reportEnded(entries, "left"), func(f reportFinding) bool { return l.Cleared(f.Fingerprint) }),
		Unfixed:      []string{},
	}
	for _, a := range l.Answers() {
		rep.Answers = append(rep.Answers, reportAnswer{About: a.Finding + a.Step, Option: a.Option, How: a.How, By: a.By, URL: a.URL})
	}
	rep.Clean = rep.Outcome == "clean"
	if rep.Outcome == "open" || rep.Outcome == "rejected" {
		rep.Step = ledgerdoc.AsString(st["step"])
	}
	if rep.Outcome == "rejected" {
		rep.Violations = violationErrors(ledgerdoc.AsList(st["violations"]))
	}
	if rep.Outcome == "stalled" || rep.Then == "stalled" {
		rep.Unfixed = append(rep.Unfixed, ledgerdoc.AsStrings(st["standing"])...)
	}
	for i, sha := range ledgerdoc.AsStrings(st["unreviewed"]) {
		var subject string
		if subjects < 0 || i < subjects {
			subject = l.git.GitQuiet("log", "-1", "--format=%s", sha)
		}
		rep.Unreviewed = append(rep.Unreviewed, reportCommit{SHA: sha, Subject: subject})
	}
	for _, e := range entries {
		if by := ledgerdoc.AsString(e["reachable_by"]); by != "" && e["outcome"] != "dismissed" {
			rep.WorthFixing = append(rep.WorthFixing, reportWorthFixing{reportFinding: findingOf(e),
				Outcome: ledgerdoc.AsString(e["outcome"]), ReachableBy: by, Loses: ledgerdoc.AsString(e["loses"]), Needs: NeedsOf(e)})
		}
		if ledgerdoc.Truthy(e["redesign"]) {
			rep.Redesigns = append(rep.Redesigns, reportRedesign{reportFinding: findingOf(e),
				Outcome: ledgerdoc.AsString(e["outcome"]), Commit: fixCommit(e), Replaces: EntryLanding(e).Commit})
		}
		check := verdictOf(e)
		// A dismissal or deferral the check overturned ends fixed or unfixed and
		// keeps its decision, so it is still listed with the verdict that
		// overturned it.
		overturned := check == "overturn"
		if e["owner_answer"] != nil {
			check = checkedByOwner
		}
		switch {
		case e["outcome"] == "deferred" || (overturned && e["decision"] == "defer"):
			rep.Deferrals = append(rep.Deferrals, reportDeferral{reportFinding: findingOf(e), Issue: issueText(e["issue"]), Check: check})
		case e["outcome"] == "dismissed" || (overturned && e["decision"] != "accept"):
			ground, because := groundOf(e)
			rep.Dismissals = append(rep.Dismissals, reportDismissal{reportFinding: findingOf(e), Ground: ground, Because: because, Gap: ledgerdoc.AsString(e["gap_because"]), Needs: NeedsOf(e),
				Reason: ledgerdoc.AsString(e["reason"]), Evidence: evidenceOf(e), Check: check})
		}
	}
	return rep, nil
}

// reportPasses counts, for every pass the ledger records, the findings its
// entries hold by severity and by how each ended. A pass with no entries is
// listed with every count zero.
func reportPasses(ledger obj, entries []obj) []reportPass {
	var numbers []int64
	for _, s := range ledgerdoc.AsList(ledger["steps"]) {
		if step := s.(obj); step["step"] == "pass" {
			numbers = append(numbers, ledgerdoc.AsInt(step["pass"]))
		}
	}
	for _, e := range entries {
		numbers = append(numbers, ledgerdoc.AsInt(e["pass"]))
	}
	slices.Sort(numbers)
	numbers = slices.Compact(numbers)
	out := make([]reportPass, 0, len(numbers))
	at := map[int64]int{}
	for _, n := range numbers {
		p := reportPass{Pass: n, Found: map[string]int64{}, Outcomes: map[string]int64{}}
		for _, sev := range reportSeverities {
			p.Found[sev] = 0
		}
		for _, o := range reportOutcomes {
			p.Outcomes[o] = 0
		}
		at[n] = len(out)
		out = append(out, p)
	}
	for _, e := range entries {
		p := out[at[ledgerdoc.AsInt(e["pass"])]]
		if sev := ledgerdoc.AsString(e["severity"]); slices.Contains(reportSeverities, sev) {
			p.Found[sev]++
		}
		if key := outcomeKey(e); key != "" {
			p.Outcomes[key]++
		}
	}
	return out
}

// reportOthers is every commit the ledger's steps name with a reason of its
// own, in the order the steps were recorded.
func reportOthers(ledger obj) []reportOther {
	out := []reportOther{}
	for _, s := range ledgerdoc.AsList(ledger["steps"]) {
		step := s.(obj)
		for _, raw := range ledgerdoc.AsList(step["other_commits"]) {
			o := raw.(obj)
			out = append(out, reportOther{SHA: ledgerdoc.AsString(o["commit"]), Step: ledgerdoc.AsString(step["step"]),
				Pass: ledgerdoc.AsInt(step["pass"]), Reason: ledgerdoc.AsString(o["reason"])})
		}
	}
	return out
}

// outcomeKey is the column of reportOutcomes entry is counted in, and "" for
// an outcome the report does not count.
func outcomeKey(e obj) string {
	outcome := ledgerdoc.AsString(e["outcome"])
	switch outcome {
	case "fixed", "unfixed", "dismissed", "deferred", "accepted", "carried", "asked":
		return outcome
	case "left":
		if !Remark(e) {
			return "escalated"
		}
		return outcome
	case "noted":
		if Remark(e) {
			return outcome
		}
	}
	return ""
}

// reportAcceptances is every finding that stands accepted, with the risk and
// tracked issue of the entry that accepted it last.
func reportAcceptances(ledger obj, entries []obj) []reportAcceptance {
	out := []reportAcceptance{}
	for _, raw := range standingAcceptances(ledger) {
		a := raw.(obj)
		fp := ledgerdoc.AsString(a["fingerprint"])
		var risk string
		var match *reportMatch
		for _, e := range entries {
			if !Remark(e) && e["fingerprint"] == fp && e["outcome"] == "accepted" {
				risk, match = ledgerdoc.AsString(e["risk"]), nil
				if matched(e) {
					match = matchOf(e)
				}
			}
		}
		out = append(out, reportAcceptance{Fingerprint: fp, Risk: risk, Tracked: issueText(a["tracked"]),
			SameAs: ledgerdoc.AsString(a["same_as"]), Match: match})
	}
	return out
}

// reportEnded is every finding that ended outcome, once, in the order each was
// first recorded. Those that ended left keep a phase left rather than clean.
func reportEnded(entries []obj, outcome string) []reportFinding {
	out, seen := []reportFinding{}, map[string]bool{}
	for _, e := range entries {
		fp := ledgerdoc.AsString(e["fingerprint"])
		if e["outcome"] != outcome || Remark(e) || seen[fp] {
			continue
		}
		seen[fp] = true
		out = append(out, findingOf(e))
	}
	return out
}

// reportHandedOn is every finding that ended outcome, carried or asked, and
// still stands.
func reportHandedOn(ledger obj, entries []obj, outcome string) []reportFinding {
	standing := handedOn(ledger)
	return slices.DeleteFunc(reportEnded(entries, outcome), func(f reportFinding) bool {
		return !slices.Contains(standing, f.Fingerprint)
	})
}

func findingOf(e obj) reportFinding {
	return reportFinding{Fingerprint: ledgerdoc.AsString(e["fingerprint"]), Pass: ledgerdoc.AsInt(e["pass"]),
		Path: ledgerdoc.AsString(e["path"]), Line: ledgerdoc.AsInt(e["line"])}
}

// groundOf is the named ground a dismissal was made on and what its entry gives
// for it, and "" for a plain one. improbable is a ground only a ledger holds:
// the checker records none.
func groundOf(e obj) (ground, because string) {
	for _, g := range []struct{ flag, because, name string }{
		{"not_worth_fixing", "not_worth_because", "Not worth fixing"},
		{"no_gain", "no_gain_because", "No gain"},
		{"improbable", "improbable_because", "Improbable"},
	} {
		if ledgerdoc.Truthy(e[g.flag]) {
			return g.name, ledgerdoc.AsString(e[g.because])
		}
	}
	return "", ""
}

// needsText is a finding's unlikely conditions as the report prints them, each
// with its line.
func needsText(needs []Need) string {
	out := make([]string, len(needs))
	for i, n := range needs {
		out[i] = mdText(n.Condition) + " (" + code(n.Line) + ")"
	}
	return strings.Join(out, "; ")
}

func evidenceOf(e obj) []string {
	out := []string{}
	for _, item := range ledgerdoc.AsList(e["evidence"]) {
		out = append(out, ledgerdoc.Str(item))
	}
	return out
}

// issueText is an issue or tracked field as the report prints it, and none
// when the entry names none.
func issueText(v any) string {
	if v == nil || v == "" {
		return "none"
	}
	return ledgerdoc.Str(v)
}

// comment is the report as one pull request comment, rendered again under
// tighter row caps until it fits within reportLimit: GitHub refuses a longer
// comment whole, and the owner is left with no account at all.
func (r report) comment() string {
	var text string
	for _, rows := range reportRowCaps {
		text = r.markdown(rows)
		if utf8.RuneCountInString(text) <= reportLimit {
			break
		}
	}
	return text
}

// markdown is the report with at most rows rows in each list. Its first line
// marks the comment, so a later report of the same phase finds and replaces
// it. The text also reaches the owner's terminal, so its control characters
// are escaped.
func (r report) markdown(rows int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "<!-- agtk:loop-report %s -->\n", r.Phase)
	fmt.Fprintf(&b, "## Review loop (%s): %s\n\n", r.Phase, r.outcomeName())
	fmt.Fprintf(&b, "%s\n\n", r.sentence())
	fmt.Fprintf(&b, "Passes taken: %d of %d.\n\n", r.Taken, r.Max)
	r.writeTable(&b)
	if r.Phase == "pr" {
		b.WriteString("\nA finding on a file this pull request does not change has no thread, so no pass counts it. " +
			"The summary of the review that found it lists it.\n")
	}
	if len(r.Violations) > 0 {
		b.WriteString("\n### Violations\n\n")
		writeCapped(&b, r.Violations, rows, mdText)
	}
	if len(r.Unreviewed) > 0 {
		b.WriteString("\n### Unreviewed commits\n\n")
		writeCapped(&b, r.Unreviewed, rows, func(c reportCommit) string {
			if c.Subject == "" {
				return code(ledgerdoc.Prefix(c.SHA, 12))
			}
			return code(ledgerdoc.Prefix(c.SHA, 12)) + " " + code(c.Subject)
		})
	}
	if len(r.OtherCommits) > 0 {
		b.WriteString("\n### Other commits\n\n")
		writeCapped(&b, r.OtherCommits, rows, func(o reportOther) string {
			return fmt.Sprintf("%s (%s %d): %s", code(ledgerdoc.Prefix(o.SHA, 12)), mdText(o.Step), o.Pass, mdText(o.Reason))
		})
	}
	if len(r.WorthFixing) > 0 {
		b.WriteString("\n### Worth fixing\n\n")
		writeCapped(&b, r.WorthFixing, rows, func(w reportWorthFixing) string {
			line := fmt.Sprintf("%s, %s, reachable by: %s, loses: %s", findingText(w.reportFinding), mdText(w.Outcome),
				code(w.ReachableBy), mdText(w.Loses))
			if len(w.Needs) > 0 {
				line += ", needs: " + needsText(w.Needs)
			}
			return line
		})
	}
	if len(r.Redesigns) > 0 {
		b.WriteString("\n### Redesigns\n\n")
		writeCapped(&b, r.Redesigns, rows, func(d reportRedesign) string {
			line := findingText(d.reportFinding) + ", " + mdText(d.Outcome)
			if d.Commit != "" {
				line += " by " + code(ledgerdoc.Prefix(d.Commit, 12))
				if d.Replaces != "" {
					line += ", in place of " + code(ledgerdoc.Prefix(d.Replaces, 12))
				}
			}
			return line
		})
	}
	if len(r.Dismissals) > 0 {
		b.WriteString("\n### Dismissals\n\n")
		writeCapped(&b, r.Dismissals, rows, func(d reportDismissal) string {
			line := fmt.Sprintf("%s, Dismissal check: %s", findingText(d.reportFinding), mdText(d.Check))
			if d.Ground != "" {
				line += ". " + d.Ground
			}
			if d.Because != "" {
				line += ": " + mdText(d.Because)
			}
			if d.Gap != "" {
				line += ". Gap stays: " + mdText(d.Gap)
			}
			if len(d.Needs) > 0 {
				line += ". Needs: " + needsText(d.Needs)
			}
			if d.Reason != "" {
				line += ". " + mdText(d.Reason)
			}
			if len(d.Evidence) > 0 {
				cites := make([]string, len(d.Evidence))
				for i, c := range d.Evidence {
					cites[i] = code(c)
				}
				line += "\n  - Evidence: " + strings.Join(cites, ", ")
			}
			return line
		})
	}
	if len(r.Deferrals) > 0 {
		b.WriteString("\n### Deferrals\n\n")
		writeCapped(&b, r.Deferrals, rows, func(d reportDeferral) string {
			decided := "Dismissal check: " + mdText(d.Check)
			if d.Check == checkedByOwner {
				decided = "deferred by the owner"
			}
			return fmt.Sprintf("%s, issue: %s, %s", findingText(d.reportFinding), mdText(d.Issue), decided)
		})
	}
	if len(r.Accepted) > 0 {
		b.WriteString("\n### Accepted by the owner\n\n")
		writeCapped(&b, r.Accepted, rows, func(a reportAcceptance) string {
			if m := a.Match; m != nil {
				return fmt.Sprintf("%s, %s %s: %s. Matched by the triage to %s, accepted with risk: %s, tracked: %s. Why: %s. Dismissal check: %s",
					findingText(m.reportFinding), mdText(m.Severity), mdText(m.Category), mdText(m.Scenario),
					code(a.SameAs), mdText(a.Risk), mdText(a.Tracked), mdText(m.Reason), mdText(m.Check))
			}
			return fmt.Sprintf("%s, risk: %s, tracked: %s", code(a.Fingerprint), mdText(a.Risk), mdText(a.Tracked))
		})
	}
	if len(r.Answers) > 0 {
		b.WriteString("\n### Answered by the owner\n\n")
		writeCapped(&b, r.Answers, rows, func(a reportAnswer) string {
			line := fmt.Sprintf("%s: %s, by %s: %s", code(a.About), mdText(a.Option), mdText(a.By), a.URL)
			if a.How != "" {
				line += ". " + mdText(a.How)
			}
			return line
		})
	}
	if len(r.Carried) > 0 {
		b.WriteString("\n### Carried\n\n")
		writeCapped(&b, r.Carried, rows, findingText)
	}
	if len(r.Asked) > 0 {
		b.WriteString("\n### Asked\n\n")
		writeCapped(&b, r.Asked, rows, findingText)
	}
	if len(r.Standing) > 0 {
		b.WriteString("\n### Left for a person\n\n")
		writeCapped(&b, r.Standing, rows, findingText)
	}
	if len(r.Unfixed) > 0 {
		b.WriteString("\n### Left unfixed\n\n")
		writeCapped(&b, r.Unfixed, rows, code)
	}
	fmt.Fprintf(&b, "\n%s\n", r.footer())
	return termsafe.Visible(b.String())
}

func (r report) outcomeName() string {
	if r.Outcome == "check" && r.Then != "" {
		return "check, then " + r.Then
	}
	return r.Outcome
}

// sentence says whether the phase is clean and, when it is not, why.
func (r report) sentence() string {
	why := map[string]string{
		"left":     "findings are left for a person",
		"carried":  "findings a redesign did not close are carried to the pull request",
		"asked":    "findings a redesign did not close are the owner's to decide",
		"stalled":  "its last step left findings unfixed",
		"stopped":  "its owner ended the loop",
		"capped":   "the pass cap was reached with fixes no review has read",
		"review":   "commits await a review pass",
		"rejected": "its open " + mdText(r.Step) + " is not recorded: " + mdText(r.Reason),
		"open":     "a " + mdText(r.Step) + " step is open and not yet recorded",
	}
	switch r.Outcome {
	case "clean":
		return "The phase is clean: every finding is settled and every commit has been reviewed."
	case "check":
		s := "The phase is not clean: dismissals, deferrals or matches to an acceptance await the Dismissal check"
		if r.Then != "" {
			s += ", and once it is recorded the phase is " + r.Then
		}
		return s + "."
	}
	if reason, ok := why[r.Outcome]; ok {
		return "The phase is not clean: " + reason + "."
	}
	return "The phase is not clean: it is " + mdText(r.Outcome) + "."
}

// footer says what the owner can do about the outcome.
func (r report) footer() string {
	ending := r.Outcome
	if ending == "check" && r.Then != "" {
		ending = r.Then
	}
	switch ending {
	case "clean":
		return "Nothing is left for the owner to decide."
	case "capped":
		if r.Max >= RaiseCeiling {
			return fmt.Sprintf("The cap is already %d, the most passes a phase takes: no raise is left.", RaiseCeiling)
		}
		return fmt.Sprintf("To let the phase take another pass, the owner runs `agtk code-review loop raise --phase %s --max %d` in a terminal.",
			r.Phase, r.Max+1)
	case "stalled":
		return "Stalled: the findings left unfixed stand. No further pass opens in this phase, raising the cap does not change that, " +
			"and a fix committed by hand stays unreviewed."
	case "left":
		return "Left: nothing more is reviewed; the findings left for a person stand until a person settles them."
	case "carried":
		return "Carried: no further fix is tried in this phase; the findings stand."
	case "asked":
		return "Asked: no further fix is tried; the findings stand until the owner decides what happens to each."
	case "stopped":
		return "Stopped: the owner ended the loop, and no further step is taken."
	case "rejected":
		return "Rejected: the loop takes no further step in this phase until the owner decides what happens to the open one."
	}
	return "The loop has not finished this phase."
}

func (r report) writeTable(b *strings.Builder) {
	b.WriteString("| Pass | RED | AMBER | GREEN | " + strings.Join(reportOutcomeHeads, " | ") + " |\n")
	b.WriteString("|---" + strings.Repeat("|--:", len(reportSeverities)+len(reportOutcomes)) + "|\n")
	found, outcomes := map[string]int64{}, map[string]int64{}
	for _, p := range r.Passes {
		fmt.Fprintf(b, "| %d", p.Pass)
		for _, sev := range reportSeverities {
			fmt.Fprintf(b, " | %d", p.Found[sev])
			found[sev] += p.Found[sev]
		}
		for _, o := range reportOutcomes {
			fmt.Fprintf(b, " | %d", p.Outcomes[o])
			outcomes[o] += p.Outcomes[o]
		}
		b.WriteString(" |\n")
	}
	b.WriteString("| **Total**")
	for _, sev := range reportSeverities {
		fmt.Fprintf(b, " | %d", found[sev])
	}
	for _, o := range reportOutcomes {
		fmt.Fprintf(b, " | %d", outcomes[o])
	}
	b.WriteString(" |\n")
}

// writeCapped writes items as a markdown list, at most rows of them, and a
// line counting the rest.
func writeCapped[T any](b *strings.Builder, items []T, rows int, line func(T) string) {
	for _, item := range items[:min(len(items), rows)] {
		fmt.Fprintf(b, "- %s\n", line(item))
	}
	if rest := len(items) - rows; rest > 0 {
		fmt.Fprintf(b, "- … and %d more\n", rest)
	}
}

func findingText(f reportFinding) string {
	where := f.Path
	if where != "" && f.Line > 0 {
		where = fmt.Sprintf("%s:%d", where, f.Line)
	}
	if where == "" {
		return fmt.Sprintf("%s (pass %d)", code(f.Fingerprint), f.Pass)
	}
	return fmt.Sprintf("%s at %s (pass %d)", code(f.Fingerprint), code(where), f.Pass)
}

// code is s as a one-line code span; a backtick in s cannot close it early.
func code(s string) string {
	return "`" + strings.ReplaceAll(strings.Join(strings.Fields(s), " "), "`", "'") + "`"
}

// mdText is s with every run of whitespace, line breaks included, folded to
// one space, so a ledger field cannot break the list item it is printed in.
// Backticks, '<' and '@' are replaced as well: free text from the ledger or git
// cannot open an HTML comment that hides the rest of the comment, close a code
// span early or mention a user.
func mdText(s string) string {
	return mdEscape.Replace(strings.Join(strings.Fields(s), " "))
}

var mdEscape = strings.NewReplacer("`", "'", "<", "&lt;", "@", "&#64;")
