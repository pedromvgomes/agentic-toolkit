package reviewpost

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewrun"
)

// Body renders the review's summary: what ran, what it found, and everything
// that could not be said inline.
//
// A review is a complete statement about one commit. Nothing accumulates
// inside it and an older review is history rather than stale current state,
// so the body restates the whole picture each time rather than referring to
// what an earlier one said.
//
// Every list a model's volume can grow is capped, and the body is rendered
// again under tighter caps until it fits within bodyLimit. GitHub refuses a
// review body past 65,536 characters, and a refused body loses the whole
// review, its marker with it. The marker is never cut: it is written last, in
// full, under every set of caps.
//
// The marker itself grows with the findings, so enough of them overflow even
// the tightest caps. Past that point the body is reduced to its record: see
// reducedBody.
func Body(r *reviewrun.Review, pr githubapp.PullRequest, place Placement) string {
	for _, c := range capTiers {
		if body := render(r, pr, place, c); utf8.RuneCountInString(body) <= bodyLimit {
			return body
		}
	}
	return reducedBody(r, pr, place)
}

// reducedBody is the body for a review whose marker alone leaves no room for
// the rest: fixed prose, the counts, the deadlock notice and a marker that
// records only as many findings as fit.
//
// A prompt-injection finding is always recorded, because it is the finding
// that closes approval. Every other finding is recorded in report order until
// the body would pass bodyLimit, and the rest are counted in the prose. A
// marker that leaves a finding out records the review as incomplete: approval
// could not ask for an answer to a finding it cannot see, and a reviewed head
// whose findings were dropped from its record must never read as clean.
func reducedBody(r *reviewrun.Review, pr githubapp.PullRequest, place Placement) string {
	var kept, rest []markedFinding
	for _, m := range markedFindings(place) {
		if m.finding.Injected() {
			kept = append(kept, m)
		} else {
			rest = append(rest, m)
		}
	}
	build := func(n int) string {
		var b strings.Builder
		fmt.Fprintf(&b, "## Review by `agtk` — panel `%s`\n\n", r.Panel)
		writeSummaryLine(&b, r, place)
		if omitted := len(rest) - n; omitted > 0 {
			fmt.Fprintf(&b, "**This review's findings are too many to state within GitHub's size limit.** "+
				"None is listed here, and %d %s left out of the record below as well, so this review "+
				"records itself as incomplete. `--json` lists every one.\n\n",
				omitted, plural(omitted, "is", "are"))
		} else {
			b.WriteString("**This review's findings are too many to state within GitHub's size limit.** " +
				"None is listed here; `--json` lists every one.\n\n")
		}
		writeDeadlock(&b, place, false)
		all := append(append([]markedFinding{}, kept...), rest[:n]...)
		marker := newMarker(r, pr, all)
		if n < len(rest) {
			marker.Complete = false
		}
		fmt.Fprintf(&b, "<sub>%s · range `%s` · manifest `%s`</sub>\n", r.Record(), r.Range, r.Manifest)
		fmt.Fprintf(&b, "\n%s\n", marker.Render())
		return b.String()
	}
	if body := build(len(rest)); utf8.RuneCountInString(body) <= bodyLimit {
		return body
	}
	// The most findings of rest that fit. Short of all of them the body grows
	// with n, so the first n that overflows bounds the search.
	n := sort.Search(len(rest), func(n int) bool {
		return utf8.RuneCountInString(build(n)) > bodyLimit
	}) - 1
	return build(max(n, 0))
}

// bodyLimit is the most characters Body lets a review body reach, below
// GitHub's 65,536 so the count never has to be exact.
const bodyLimit = 60000

// caps bounds what a model's volume can add to a body: list is how many
// entries of a list are stated before the rest are counted, and field and
// label how many characters of one model-written field are kept.
type caps struct {
	list, field, label int
}

// capTiers are the caps Body renders under, loosest first. The last states no
// entry of any capped list and only counts them, which leaves the fixed prose,
// the counts and the marker.
var capTiers = []caps{
	{list: 10, field: 600, label: 120},
	{list: 3, field: 200, label: 80},
	{list: 0, field: 120, label: 60},
}

// render writes the body under one set of caps.
func render(r *reviewrun.Review, pr githubapp.PullRequest, place Placement, c caps) string {
	var b strings.Builder

	fmt.Fprintf(&b, "## Review by `agtk` — panel `%s`\n\n", r.Panel)

	if r.Since != "" {
		fmt.Fprintf(&b, "_Reads only what changed since `%s`, the last commit a review by this installation "+
			"reached a verdict on. Findings from that review stand on their own threads and are not repeated here._\n\n",
			r.Since)
	}

	if r.FallbackFrom != "" {
		fmt.Fprintf(&b, "_Retried here after every run on `%s` %s; what follows is from `%s`._\n\n",
			r.FallbackFrom, fallbackCause(r), r.Panel)
	}

	if !r.Available {
		fmt.Fprintf(&b, "**This review did not reach a verdict:** %s\n\n", r.Reason)
		writeRuns(&b, r, c)
		writeRecord(&b, r, pr, place)
		return b.String()
	}

	writeSummaryLine(&b, r, place)
	writeUnchecked(&b, r)
	writeFindingList(&b, "Findings with nowhere to answer", place.Unattachable,
		"Each names a path this pull request does not change, or no path at all. GitHub refuses a "+
			"comment there, so there is no thread to answer on and these block nothing — a gate with "+
			"no remedy is a deadlock rather than a control.", c)
	writeDeadlock(&b, place, c.list > 0)
	writeRejected(&b, r.Rejected, c)
	writeGood(&b, r.Good, c)
	writeRuns(&b, r, c)
	writeRecord(&b, r, pr, place)
	return b.String()
}

// writeDeadlock says that a prompt-injection finding could not be attached,
// and that approval is therefore closed until the code changes.
//
// It is the one finding a reader cannot answer their way past. The material
// under review addresses the reviewer, agtk can offer nobody a thread, and the
// deadlock is the point — ADR 0007.
//
// listed says whether the body states any of them. When it states none, the
// notice points at --json rather than at findings above it.
func writeDeadlock(b *strings.Builder, place Placement, listed bool) {
	deadlocked := place.Deadlocked()
	if len(deadlocked) == 0 {
		return
	}
	which := fmt.Sprintf("%d of the findings above quote", len(deadlocked))
	if !listed {
		which = fmt.Sprintf("%d %s, none listed here and every one in `--json`, %s", len(deadlocked),
			pluralNoun(len(deadlocked), "finding"), plural(len(deadlocked), "quotes", "quote"))
	}
	fmt.Fprintf(b, "**This pull request cannot be approved until the code changes.** %s "+
		"text in the reviewed material addressed at the reviewer, and name a path no comment "+
		"can hang off. There is nothing to reply to and no flag that overrides it: the remedy is to remove "+
		"the text.\n\n", which)
}

// reviewMarker renders what approval later reads back out of this body.
//
// Nothing is persisted between runs, so the pull request is the only record of
// what a review found. A finding agtk could give nobody a thread to answer on
// is recorded as such, because approval must not demand an answer that cannot
// be written.
func reviewMarker(r *reviewrun.Review, pr githubapp.PullRequest, place Placement) string {
	return newMarker(r, pr, markedFindings(place)).Render()
}

// markedFinding is a surviving finding and whether agtk gave it a thread.
type markedFinding struct {
	finding    reviewrun.Finding
	answerable bool
}

// markedFindings lists every surviving finding in report order.
func markedFindings(place Placement) []markedFinding {
	var out []markedFinding
	for _, group := range []struct {
		findings   []reviewrun.Finding
		answerable bool
	}{
		{place.Inline, true},
		{place.FileLevel, true},
		{place.Unattachable, false},
	} {
		for _, f := range group.findings {
			out = append(out, markedFinding{f, group.answerable})
		}
	}
	return out
}

// newMarker is the marker recording findings.
func newMarker(r *reviewrun.Review, pr githubapp.PullRequest, findings []markedFinding) reviewrun.ReviewMarker {
	marker := reviewrun.ReviewMarker{
		Head:  pr.HeadSHA,
		Since: r.Since,
		// A verdict is the judge answering, every reviewer answering, and the
		// pull request's threads being readable. A run missing any of those
		// found less than it would have, and "found nothing" is the one thing
		// approval must never read that as.
		Complete: r.Available && !r.Partial() && r.Threads.Available,
	}
	for _, m := range findings {
		marker.Findings = append(marker.Findings, reviewrun.MarkedFinding{
			Fingerprint: m.finding.Fingerprint(),
			Severity:    m.finding.Severity,
			Answerable:  m.answerable,
			Injected:    m.finding.Injected(),
		})
	}
	return marker
}

// writeSummaryLine states the count at each severity, and says plainly when
// there is none.
func writeSummaryLine(b *strings.Builder, r *reviewrun.Review, place Placement) {
	if place.Total() == 0 {
		b.WriteString("No findings survived the panel.\n\n")
		return
	}
	counts := r.Counts()
	var parts []string
	for _, sev := range reviewrun.Severities {
		if n := counts[sev]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, sev))
		}
	}
	fmt.Fprintf(b, "%s. %d posted as inline comments, %d against a whole file.\n\n",
		strings.Join(parts, ", "), len(place.Inline), len(place.FileLevel))
	unverified := 0
	for _, f := range r.Findings {
		if f.Unverified() {
			unverified++
		}
	}
	if unverified > 0 {
		fmt.Fprintf(b, "%d of these %s unverified: a validator could neither confirm nor disprove %s, "+
			"so %s one severity below the one it was filed at.\n\n",
			unverified, plural(unverified, "is", "are"), plural(unverified, "it", "them"),
			plural(unverified, "it counts", "each counts"))
	}
}

// plural picks the word that agrees with n.
func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// writeUnchecked says that nothing tried to disprove the findings, when
// nothing did.
//
// A finding a validator never saw reads exactly like one it upheld, and only
// the second has survived an attempt to disprove it.
func writeUnchecked(b *strings.Builder, r *reviewrun.Review) {
	if r.Validated {
		return
	}
	b.WriteString("**These findings were not checked.** This panel does not validate, or no validator run " +
		"answered, so nothing tried to disprove them.\n\n")
}

// writeRejected lists the findings a validator rejected, each beside the
// disproof that rejected it.
//
// Listed rather than counted: a rejection stands only on the code it cites,
// and a reader can check that citation against the failure scenario it
// answers. Every field is a model's own words and passes through prose.
//
// The list and each field stop at c. A run that rejected hundreds of findings
// would otherwise lose the whole review, marker included, to its own
// rejections. --json carries every one in full.
func writeRejected(b *strings.Builder, rejected []reviewrun.Finding, c caps) {
	if len(rejected) == 0 {
		return
	}
	fmt.Fprintf(b, "### Rejected by a validator (%d)\n\n"+
		"Each was rejected by citing the code that makes its failure scenario impossible. None is posted "+
		"or blocks anything.\n\n", len(rejected))
	for _, f := range rejected[:min(len(rejected), c.list)] {
		fmt.Fprintf(b, "**%s — %s** · `%s`\n\n%s\n", f.Severity, clip(label(f.Category), c.label),
			clip(location(f), c.label), clip(prose(f.Issue), c.field))
		if s := clip(prose(f.FailureScenario), c.field); s != "" {
			fmt.Fprintf(b, "\n**Fails when:** %s\n", s)
		}
		if f.Verdict != nil {
			if d := clip(prose(f.Verdict.Reason), c.field); d != "" {
				fmt.Fprintf(b, "\n**Disproof:** %s\n", d)
			}
		}
		fmt.Fprintf(b, "\n%s\n\n", attribution(f))
	}
	writeOmitted(b, len(rejected)-c.list, "rejected finding")
}

// writeGood lists what the judge found good, each entry on one line, through
// prose and capped like every other list a model writes.
func writeGood(b *strings.Builder, good []string, c caps) {
	if len(good) == 0 {
		return
	}
	b.WriteString("### What's good\n\n")
	for _, g := range good[:min(len(good), c.list)] {
		fmt.Fprintf(b, "- %s\n", clip(prose(strings.Join(strings.Fields(g), " ")), c.field))
	}
	b.WriteString("\n")
	writeOmitted(b, len(good)-c.list, "entry")
}

// clip cuts s to n characters, marking the cut. A negative n keeps s whole.
// Cut after prose, which leaves nothing a cut could reopen as an HTML comment.
//
// A cut field is also put on one line with no backtick and no `<`: a cut can
// fall inside a code fence or an HTML element the field opened, and one left
// open swallows or mis-renders everything after it in the body.
func clip(s string, n int) string {
	r := []rune(s)
	if n < 0 || len(r) <= n {
		return s
	}
	cut := strings.Join(strings.Fields(string(r[:n])), " ")
	cut = strings.ReplaceAll(strings.ReplaceAll(cut, "`", "'"), "<", "&lt;")
	return cut + "…"
}

// writeOmitted says how many entries of a capped list the body leaves out,
// and where they are.
func writeOmitted(b *strings.Builder, omitted int, what string) {
	if omitted <= 0 {
		return
	}
	fmt.Fprintf(b, "_…and %d more %s, omitted here to keep the review within GitHub's size limit. "+
		"`--json` lists every one._\n\n", omitted, pluralNoun(omitted, what))
}

// pluralNoun is what, made to agree with n.
func pluralNoun(n int, what string) string {
	switch {
	case n == 1:
		return what
	case strings.HasSuffix(what, "y"):
		return strings.TrimSuffix(what, "y") + "ies"
	}
	return what + "s"
}

// writeFindingList renders the findings that could not be inline comments.
//
// Each finding's words are clipped to c, but its evidence is quoted whole:
// ADR 0008 keeps a quote byte for byte, so the list states fewer findings
// rather than cutting one. A prompt-injection finding is stated before any
// other, and one the cap leaves out is counted by name: it is the finding
// that closes approval, and a reader has to be able to see that it exists.
func writeFindingList(b *strings.Builder, heading string, findings []reviewrun.Finding, why string, c caps) {
	if len(findings) == 0 {
		return
	}
	fmt.Fprintf(b, "### %s\n\n%s\n\n", heading, why)
	ordered := make([]reviewrun.Finding, 0, len(findings))
	for _, f := range findings {
		if f.Injected() {
			ordered = append(ordered, f)
		}
	}
	for _, f := range findings {
		if !f.Injected() {
			ordered = append(ordered, f)
		}
	}
	shown := ordered[:min(len(ordered), c.list)]
	for _, f := range shown {
		fmt.Fprintf(b, "%s · `%s`\n\n%s\n", findingHeading(f), clip(location(f), c.label),
			clip(prose(f.Issue), c.field))
		writeDetail(b, f, c.field)
		if e := strings.TrimSpace(f.Evidence); e != "" {
			fmt.Fprintf(b, "\n%s\n%s\n%s\n", fence(e), e, fence(e))
		}
		fmt.Fprintf(b, "\n%s\n\n", attribution(f))
	}
	writeOmitted(b, len(ordered)-len(shown), "finding")
	injected := 0
	for _, f := range ordered[len(shown):] {
		if f.Injected() {
			injected++
		}
	}
	if injected > 0 {
		fmt.Fprintf(b, "_%d of the omitted findings %s text in the reviewed material addressed at the "+
			"reviewer._\n\n", injected, plural(injected, "quotes", "quote"))
	}
}

// fence is a code fence long enough to hold body.
//
// Evidence is quoted code carried byte for byte from the reviewer that
// produced it, and ADR 0008 is why it may not be edited on the way here. A
// fixed three-backtick fence therefore ends wherever the quoted code happens
// to contain three backticks — which quoted Markdown routinely does — and
// everything after that renders as the review's own prose. Widening the fence
// past the longest run inside it closes that without touching a byte of the
// quote.
func fence(body string) string {
	longest, run := 0, 0
	for _, r := range body {
		if r == '`' {
			run++
			if run > longest {
				longest = run
			}
			continue
		}
		run = 0
	}
	return strings.Repeat("`", max(3, longest+1))
}

// location renders where a finding is, for a body entry that has no inline
// anchor to say it.
func location(f reviewrun.Finding) string {
	if f.Path == "" {
		return "(no file)"
	}
	if !f.HasLine() {
		return label(f.Path)
	}
	if f.EndLine != nil && *f.EndLine > *f.StartLine {
		return fmt.Sprintf("%s:%d-%d", label(f.Path), *f.StartLine, *f.EndLine)
	}
	return fmt.Sprintf("%s:%d", label(f.Path), *f.StartLine)
}

// writeRuns reports the gaps: a reviewer that could not answer, and one that
// answered and had no opinion.
//
// Both go in the body because a review reporting nothing looks exactly like a
// clean review, and a clean review is what unblocks approval. A reader has to
// be able to tell "nobody found anything" from "a quarter of the panel never
// ran".
func writeRuns(b *strings.Builder, r *reviewrun.Review, c caps) {
	_, missing := r.Superseded()
	if len(missing) > 0 {
		fmt.Fprintf(b, "### Could not answer (%d)\n\n", len(missing))
		for _, run := range missing[:min(len(missing), c.list)] {
			fmt.Fprintf(b, "- `%s`: %s\n", run.Label, clip(prose(strings.Join(strings.Fields(run.Report.Reason), " ")), c.field))
		}
		b.WriteString("\n")
		writeOmitted(b, len(missing)-c.list, "run")
		b.WriteString("This review is partial: what these would have found is unknown, not absent.\n\n")
	}
	if silent := r.Silent(); len(silent) > 0 {
		names := make([]string, 0, len(silent))
		for _, run := range silent {
			names = append(names, "`"+run.Label+"`")
		}
		fmt.Fprintf(b, "Ran and reported nothing: %s\n\n", strings.Join(names, ", "))
		writeAttacks(b, silent, c)
	}
	if len(r.MissingConventions) > 0 {
		fmt.Fprintf(b, "Convention documents the manifest names that the base ref does not hold: %s\n\n",
			strings.Join(r.MissingConventions, ", "))
	}
	if len(r.Skipped) > 0 {
		fmt.Fprintf(b, "Absent from the reviewed copy (%d): a symlink, a submodule or a file too large to read is not code this review looked at.\n\n",
			len(r.Skipped))
	}
	writeThreads(b, r, c)
}

// writeAttacks lists what each reviewer that reported nothing says it tried.
//
// A reviewer that files nothing gave a clean review only through this list.
// One that names no attack is said to, because an empty list and a run that
// never looked post the same nothing. Each attack is a model's own words, kept
// to one line so it stays inside its bullet, and passes through prose. Each
// reviewer's list is capped the way writeRejected's is, for the same limit.
func writeAttacks(b *strings.Builder, silent []reviewrun.RunReport, c caps) {
	for _, run := range silent {
		if len(run.Report.Attacks) == 0 {
			fmt.Fprintf(b, "`%s` named no attack it tried.\n\n", run.Label)
			continue
		}
		fmt.Fprintf(b, "Attacks `%s` tried:\n\n", run.Label)
		for _, a := range run.Report.Attacks[:min(len(run.Report.Attacks), c.list)] {
			fmt.Fprintf(b, "- %s\n", clip(prose(strings.Join(strings.Fields(a), " ")), c.field))
		}
		b.WriteString("\n")
		writeOmitted(b, len(run.Report.Attacks)-c.list, "attack")
	}
}

// writeThreads states what this pull request already carried and what that
// withheld.
//
// In the body for the reason every other gap is: a review that suppressed
// nothing and a review whose thread list never arrived post the same comments,
// and a reader has to be able to tell "there was nothing already said" from
// "this run could not look".
func writeThreads(b *strings.Builder, r *reviewrun.Review, c caps) {
	if !r.Threads.Available {
		// A review of a working tree reads no threads and has none to report.
		// Only an attempted read carries a reason.
		if r.Threads.Reason == "" {
			return
		}
		fmt.Fprintf(b, "**The existing comment threads could not be read:** %s\n\n"+
			"Nothing was withheld on the strength of what this pull request already carries, so this "+
			"review may repeat a finding that is already on it.\n\n", r.Threads.Reason)
		return
	}
	if read := r.Threads.Count(); read > 0 && len(r.Threads.Identified()) == 0 {
		fmt.Fprintf(b, "%d existing comment thread(s) were read and none carries a fingerprint this run can match, "+
			"so nothing could be withheld on identity. A finding this review already made is stated again.\n\n", read)
	}
	if n := len(r.Suppressed); n > 0 {
		fmt.Fprintf(b, "### Already on this pull request (%d)\n\n"+
			"Not posted again. A finding is withheld only when the code it quotes is byte-identical to "+
			"one an existing thread quotes, so a fix that changed the code is a new finding rather than "+
			"a suppressed one.\n\n", n)
		for _, s := range r.Suppressed[:min(n, c.list)] {
			fmt.Fprintf(b, "- `%s` — %s · %s\n", clip(location(s.Finding), c.label),
				clip(label(s.Finding.Category), c.label), s.Reason)
		}
		b.WriteString("\n")
		writeOmitted(b, n-c.list, "withheld finding")
	}
	if other := r.Threads.AtOtherVersion(); len(other) > 0 {
		fmt.Fprintf(b, "%d existing thread(s) carry a fingerprint from another scheme version. "+
			"The hash behind one was taken over different bytes, so it identifies nothing here and a "+
			"finding matching it is posted again.\n\n", len(other))
	}
}

// writeRecord closes with what ran, what it cost, and the marker approval
// reads this review back out of.
//
// The marker is last and on its own line: it is invisible in rendered markdown
// either way, and a reader diffing raw bodies should find it in one place.
func writeRecord(b *strings.Builder, r *reviewrun.Review, pr githubapp.PullRequest, place Placement) {
	fmt.Fprintf(b, "<sub>%s · range `%s` · manifest `%s`</sub>\n", r.Record(), r.Range, r.Manifest)
	fmt.Fprintf(b, "\n%s\n", reviewMarker(r, pr, place))
}

// fallbackCause words why the first panel was replaced, to follow "every run
// on `panel`".
func fallbackCause(r *reviewrun.Review) string {
	switch r.FallbackCause() {
	case "missing":
		return "found its provider missing"
	case "blocked and missing":
		return "was blocked or found its provider missing"
	default:
		return "was blocked"
	}
}
