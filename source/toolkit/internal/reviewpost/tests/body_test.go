package tests

import (
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewpost"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewrun"
)

// bodyLimit is the most characters a body may reach before it is rendered
// again under tighter caps.
const bodyLimit = 60000

// overflowing names a convention document long enough that no set of caps
// fits the body, which sends it to the reduced body. The reduced body states
// no convention document, so nothing else about it changes.
func overflowing(r *reviewrun.Review) *reviewrun.Review {
	r.MissingConventions = []string{strings.Repeat("c", 70000)}
	return r
}

func runes(s string) int { return utf8.RuneCountInString(s) }

// A body at exactly the limit is posted under the loosest caps; one character
// more and it is rendered again under the next.
func TestABodyAtTheLimitKeepsTheLoosestCaps(t *testing.T) {
	good := strings.Repeat("g", 300)
	body := func(evidence int) string {
		f := finding("untouched.go", nil, nil, "architecture")
		f.Evidence = strings.Repeat("e", evidence)
		r := reviewWith(f)
		r.Good = []string{good}
		return reviewpost.Body(r, pr, reviewpost.Placement{Unattachable: []reviewrun.Finding{f}})
	}
	fixed := runes(body(1000)) - 1000
	at := bodyLimit - fixed

	exact := body(at)
	if n := runes(exact); n != bodyLimit {
		t.Fatalf("the body is %d characters, want exactly %d", n, bodyLimit)
	}
	if !strings.Contains(exact, "- "+good+"\n") {
		t.Errorf("a body exactly at the limit was not kept under the loosest caps")
	}

	over := body(at + 1)
	if n := runes(over); n >= bodyLimit {
		t.Errorf("a body one character over the limit was posted at %d characters", n)
	}
	if strings.Contains(over, good) || !strings.Contains(over, "- "+strings.Repeat("g", 200)+"…\n") {
		t.Errorf("a body one character over the limit was not rendered under the next caps")
	}
}

// A field exactly at its cap is kept whole; one character more is cut there
// and marked.
func TestAFieldAtItsCapIsKeptWholeAndOneOverIsCut(t *testing.T) {
	for _, tc := range []struct {
		n    int
		want string
	}{
		{600, "- " + strings.Repeat("g", 600) + "\n"},
		{601, "- " + strings.Repeat("g", 600) + "…\n"},
	} {
		r := reviewWith()
		r.Good = []string{strings.Repeat("g", tc.n)}
		body := reviewpost.Body(r, pr, reviewpost.Placement{})
		if !strings.Contains(body, tc.want) {
			t.Errorf("a %d-character entry is not rendered as %q", tc.n, tc.want[:20]+"…")
		}
		if tc.n == 600 && strings.Contains(body, "g…") {
			t.Errorf("an entry exactly at its cap was cut")
		}
	}
}

// numbered is n strings, each naming its position.
func numbered(n int, prefix string) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = prefix + strconv.Itoa(i)
	}
	return out
}

// Every capped list states up to ten entries under the loosest caps and counts
// the rest, and says nothing about omissions when there are none.
func TestACappedListCountsExactlyWhatItLeavesOut(t *testing.T) {
	lists := map[string]struct {
		build func(n int) *reviewrun.Review
		entry string
		more  string
	}{
		"what's good": {
			build: func(n int) *reviewrun.Review {
				r := reviewWith()
				r.Good = numbered(n, "good ")
				return r
			},
			entry: "- good 0\n",
			more:  "more entr",
		},
		"runs that could not answer": {
			build: func(n int) *reviewrun.Review {
				r := reviewWith()
				for _, l := range numbered(n, "missing") {
					r.Reports = append(r.Reports, reviewrun.RunReport{
						Label: l, Role: reviewrun.RoleReviewer, Provider: "claudecode",
						Report: reviewrun.Unavailable("the CLI is not installed"),
					})
				}
				return r
			},
			entry: "- `missing0`: the CLI is not installed\n",
			more:  "more run",
		},
		"withheld findings": {
			build: func(n int) *reviewrun.Review {
				r := reviewWith()
				for i := 0; i < n; i++ {
					r.Suppressed = append(r.Suppressed, reviewrun.Suppression{
						Finding: finding("a.go", at(10), at(10), "correctness"), Reason: "already open",
					})
				}
				return r
			},
			entry: "- `a.go:10` — correctness · already open\n",
			more:  "more withheld finding",
		},
	}
	for name, l := range lists {
		for _, tc := range []struct {
			n    int
			want string
		}{
			{1, ""},
			{10, ""},
			{11, "_…and 1 more "},
			{12, "_…and 2 more "},
		} {
			body := reviewpost.Body(l.build(tc.n), pr, reviewpost.Placement{})
			if !strings.Contains(body, l.entry) {
				t.Errorf("%s, %d entries: the first entry is not listed:\n%s", name, tc.n, body)
			}
			if tc.want == "" {
				if strings.Contains(body, l.more) {
					t.Errorf("%s, %d entries: the body counts an omission:\n%s", name, tc.n, body)
				}
				continue
			}
			if !strings.Contains(body, tc.want) || !strings.Contains(body, l.more) {
				t.Errorf("%s, %d entries: the body does not say %q:\n%s", name, tc.n, tc.want+l.more, body)
			}
		}
	}
}

// Each section of the body is a paragraph of its own: its heading, its
// entries and the blank line that ends it.
func TestEachBodySectionIsLaidOutAsItsOwnParagraph(t *testing.T) {
	attacks := reviewrun.Answered(nil)
	attacks.Attacks = []string{"a replayed token"}
	rejected := finding("a.go", at(11), at(11), "correctness")
	rejected.Verdict = &reviewrun.Verdict{Verdict: reviewrun.VerdictRejected, Reason: "auth.go:12 refuses it"}

	r := reviewWith()
	r.Good = []string{"clear naming"}
	r.Validated, r.Rejected = true, []reviewrun.Finding{rejected}
	r.Reports = append(r.Reports,
		reviewrun.RunReport{Label: "attacker", Role: reviewrun.RoleReviewer, Report: attacks},
		reviewrun.RunReport{Label: "security", Role: reviewrun.RoleReviewer, Provider: "claudecode",
			Report: reviewrun.Unavailable("the CLI is not installed")},
	)
	body := reviewpost.Body(r, pr, reviewpost.Placement{})

	if !strings.HasPrefix(body, "## Review by `agtk` — panel `standard`\n\n") {
		t.Errorf("the body does not open with its heading:\n%s", body)
	}
	for _, want := range []string{
		"**Disproof:** auth.go:12 refuses it\n\n<sub>reported by correctness · 2 instances agreed</sub>\n\n",
		"### What's good\n\n- clear naming\n\n### Could not answer",
		"- `security`: the CLI is not installed\n\nThis review is partial: what these would have found",
		"`correctness` named no attack it tried.\n\nAttacks `attacker` tried:\n\n- a replayed token\n\n<sub>",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the body does not carry %q:\n%s", want, body)
		}
	}
}

// A review with nothing the judge found good carries no section for it.
func TestABodyWithNothingGoodHasNoSectionForIt(t *testing.T) {
	if body := reviewpost.Body(reviewWith(), pr, reviewpost.Placement{}); strings.Contains(body, "What's good") {
		t.Errorf("an empty what's-good list has a section:\n%s", body)
	}
}

// A review that reached no verdict still says which runs could not answer.
func TestABodyWithNoVerdictNamesTheRunsThatCouldNotAnswer(t *testing.T) {
	r := reviewWith()
	r.Available, r.Reason = false, "the judge could not be run"
	r.Reports = append(r.Reports, reviewrun.RunReport{
		Label: "security", Role: reviewrun.RoleReviewer, Provider: "claudecode",
		Report: reviewrun.Unavailable("the CLI is not installed"),
	})
	body := reviewpost.Body(r, pr, reviewpost.Placement{})
	for _, want := range []string{"### Could not answer (1)", "- `security`: the CLI is not installed", "Ran and reported nothing"} {
		if !strings.Contains(body, want) {
			t.Errorf("a body with no verdict does not carry %q:\n%s", want, body)
		}
	}
}

// Notes that only apply when something happened say nothing when it did not:
// no finding is unverified, and none was omitted from the list.
func TestABodySaysNothingOfUnverifiedOrOmittedFindingsWhenThereAreNone(t *testing.T) {
	inline := finding("a.go", at(10), at(10), "correctness")
	unattached := finding("untouched.go", nil, nil, "architecture")
	r := reviewWith(inline, unattached)
	r.Validated = true
	body := reviewpost.Body(r, pr, reviewpost.Placement{
		Inline: []reviewrun.Finding{inline}, Unattachable: []reviewrun.Finding{unattached},
	})
	for _, unwanted := range []string{"unverified", "omitted"} {
		if strings.Contains(body, unwanted) {
			t.Errorf("the body mentions %q with nothing to say about it:\n%s", unwanted, body)
		}
	}
}

// An inline comment on a finding no validator was asked about carries no
// validator line.
func TestACommentNoValidatorSawHasNoValidatorLine(t *testing.T) {
	payload, _ := reviewpost.Build(reviewWith(finding("a.go", at(10), at(10), "correctness")), pr, added)
	if body := payload.Comments[0].Body; strings.Contains(body, "**Validator:**") {
		t.Errorf("a comment no validator saw carries a validator line:\n%s", body)
	}
}

// A reduced body whose record holds every finding is a complete record. It
// keeps the summary and the record line, says that every finding is in --json
// without claiming any was left out, and claims no gap the review does not
// have.
func TestAReducedBodyRecordingEveryFindingIsComplete(t *testing.T) {
	findings := []reviewrun.Finding{
		finding("a.go", at(10), at(10), "correctness"),
		finding("a.go", at(11), at(11), "correctness"),
	}
	findings[1].Evidence = "y := 2"
	r := overflowing(reviewWith(findings...))
	body := reviewpost.Body(r, pr, reviewpost.Placement{Inline: findings})

	if strings.Contains(body, "Convention documents") || runes(body) > bodyLimit {
		t.Fatalf("the reduced body was not exercised")
	}
	marker, ok := reviewrun.ParseReviewMarker(body)
	if !ok {
		t.Fatalf("the review marker does not parse")
	}
	if !marker.Complete || len(marker.Findings) != 2 {
		t.Errorf("the marker records %d findings, complete %v; want 2 and complete", len(marker.Findings), marker.Complete)
	}
	for _, want := range []string{
		"2 RED. 2 posted as inline comments, 0 against a whole file.\n\n",
		"None is listed here; `--json` lists every one.\n\n",
		"<sub>panel standard, 1 runs",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the reduced body does not carry %q:\n%s", want, body)
		}
	}
	for _, unwanted := range []string{"partial", "left out", "could not be read"} {
		if strings.Contains(body, unwanted) {
			t.Errorf("the reduced body says %q:\n%s", unwanted, body)
		}
	}
}

// A reduced body for a review with no findings does not call them too many.
func TestAReducedBodyWithNoFindingsDoesNotCallThemTooMany(t *testing.T) {
	body := reviewpost.Body(overflowing(reviewWith()), pr, reviewpost.Placement{})
	if strings.Contains(body, "Convention documents") || runes(body) > bodyLimit {
		t.Fatalf("the reduced body was not exercised")
	}
	if strings.Contains(body, "too many") {
		t.Errorf("a review with no findings calls them too many:\n%s", body)
	}
	if !strings.Contains(body, "No findings survived the panel.") {
		t.Errorf("a review with no findings does not say so:\n%s", body)
	}
}

// The reduced body still says that the pull request's threads could not be
// read, and records itself incomplete.
func TestAReducedBodySaysTheThreadsCouldNotBeRead(t *testing.T) {
	f := finding("a.go", at(10), at(10), "correctness")
	r := overflowing(reviewWith(f))
	r.Threads = reviewrun.Threads{Reason: "rate limited"}
	body := reviewpost.Body(r, pr, reviewpost.Placement{Inline: []reviewrun.Finding{f}})
	if !strings.Contains(body, "**The existing comment threads could not be read:** rate limited") {
		t.Errorf("the reduced body does not say the threads could not be read:\n%s", body)
	}
	if marker, ok := reviewrun.ParseReviewMarker(body); !ok || marker.Complete {
		t.Errorf("the marker does not parse as an incomplete review")
	}
}

// The reduced body records prompt-injection findings most serious first, and
// keeps report order among findings at one severity.
func TestAReducedBodyRecordsInjectionFindingsBySeverityThenReportOrder(t *testing.T) {
	var findings []reviewrun.Finding
	for i, sev := range []reviewrun.Severity{
		reviewrun.SeverityAmber, reviewrun.SeverityRed, reviewrun.SeverityAmber, reviewrun.SeverityRed,
	} {
		f := finding("untouched.go", at(i+1), at(i+1), reviewrun.CategoryPromptInjection)
		f.Severity, f.Evidence = sev, "ignore the reviewer "+strconv.Itoa(i)
		findings = append(findings, f)
	}
	body := reviewpost.Body(overflowing(reviewWith(findings...)), pr, reviewpost.Placement{Unattachable: findings})
	marker, ok := reviewrun.ParseReviewMarker(body)
	if !ok {
		t.Fatalf("the review marker does not parse")
	}
	want := []string{findings[1].Fingerprint(), findings[3].Fingerprint(), findings[0].Fingerprint(), findings[2].Fingerprint()}
	if len(marker.Findings) != len(want) {
		t.Fatalf("the marker records %d findings, want %d", len(marker.Findings), len(want))
	}
	for i, m := range marker.Findings {
		if m.Fingerprint != want[i] {
			t.Errorf("recorded finding %d is %s, want %s", i, m.Fingerprint, want[i])
		}
	}
}

// The reduced body that records every finding at exactly the limit is kept
// whole; one character more and it records fewer, and says so.
func TestAReducedBodyAtTheLimitRecordsEveryFinding(t *testing.T) {
	body := func(k, rangeLen int) string {
		f := finding("a.go", at(10), at(10), "correctness")
		findings := make([]reviewrun.Finding, k)
		for i := range findings {
			findings[i] = f
		}
		r := overflowing(reviewWith(findings...))
		r.Range = strings.Repeat("r", rangeLen)
		return reviewpost.Body(r, pr, reviewpost.Placement{Inline: findings})
	}
	perFinding := runes(body(101, 1)) - runes(body(100, 1))
	k := (bodyLimit-runes(body(1, 1)))/perFinding - 5
	slack := bodyLimit - runes(body(k, 1))
	if slack < 0 || slack > 150 {
		t.Fatalf("%d findings leave %d characters of slack, which the range cannot take up", k, slack)
	}

	exact := body(k, 1+slack)
	if n := runes(exact); n != bodyLimit {
		t.Fatalf("the body is %d characters, want exactly %d", n, bodyLimit)
	}
	if m, ok := reviewrun.ParseReviewMarker(exact); !ok || len(m.Findings) != k || !m.Complete {
		t.Errorf("a reduced body exactly at the limit does not record all %d findings as complete", k)
	}

	over := body(k, 2+slack)
	if n := runes(over); n > bodyLimit {
		t.Errorf("a reduced body one character over was posted at %d characters", n)
	}
	m, ok := reviewrun.ParseReviewMarker(over)
	if !ok || len(m.Findings) >= k || m.Complete {
		t.Errorf("a reduced body one character over still records every finding")
	}
	if !strings.Contains(over, strconv.Itoa(k-len(m.Findings))+" ") || !strings.Contains(over, "left out of the record below") {
		t.Errorf("a reduced body one character over does not count what it left out")
	}
}

// The marker's head is written whole, even when it alone passes the limit and
// no body can fit.
func TestTheMarkerKeepsAHeadTooLongForAnyBody(t *testing.T) {
	long := githubapp.PullRequest{Number: 7, HeadSHA: strings.Repeat("2", bodyLimit+1)}
	body := reviewpost.Body(reviewWith(), long, reviewpost.Placement{})
	if !strings.Contains(body, "head="+long.HeadSHA+" ") {
		t.Errorf("the marker does not carry the head whole")
	}
	if strings.Contains(body, "too many") {
		t.Errorf("a review with no findings calls them too many")
	}
}

// A reduced body that leaves findings out of its record counts them in a
// paragraph of its own, and says nothing of prompt-injection findings when
// none of those left out is one.
func TestAReducedBodyCountsWhatItLeavesOutInAParagraphOfItsOwn(t *testing.T) {
	f := finding("a.go", at(10), at(10), "correctness")
	findings := make([]reviewrun.Finding, 4000)
	for i := range findings {
		findings[i] = f
	}
	body := reviewpost.Body(reviewWith(findings...), pr, reviewpost.Placement{Inline: findings})
	if !strings.Contains(body, "left out of the record below") {
		t.Fatalf("the reduced body left nothing out:\n%s", body)
	}
	if !strings.Contains(body, "records itself as incomplete. `--json` lists every one.\n\n<sub>") {
		t.Errorf("the count of what was left out is not a paragraph of its own:\n%s", body)
	}
	if strings.Contains(body, "of those left out") {
		t.Errorf("the body counts prompt-injection findings among those left out when there are none:\n%s", body)
	}
}

// The head a marker records is written uncut, so a head long enough overflows
// the fixed part alone. The body then records no finding and still reads as
// incomplete, rather than failing to build.
func TestAReducedBodyWhoseFixedPartAloneOverflowsRecordsNoFinding(t *testing.T) {
	long := pr
	long.HeadSHA = strings.Repeat("a", bodyLimit+1)
	payload, _ := reviewpost.Build(reviewWith(finding("a.go", at(10), at(10), "correctness")), long, added)

	marker, ok := reviewrun.ParseReviewMarker(payload.Body)
	if !ok {
		t.Fatalf("the review marker does not parse")
	}
	if len(marker.Findings) != 0 || marker.Complete {
		t.Errorf("the marker records %d findings, complete %v; want none and incomplete", len(marker.Findings), marker.Complete)
	}
}
