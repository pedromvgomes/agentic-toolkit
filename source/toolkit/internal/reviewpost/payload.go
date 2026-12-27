// Package reviewpost turns a finished review into the one API call that posts
// it, and makes that call.
//
// Separate from internal/reviewrun because producing a review and transmitting
// it are separate acts: a panel costs real money, and a transport failure must
// be retryable without re-running it. --dry-run costing nothing to build is
// the same separation read from the other side — ADR 0006.
package reviewpost

import (
	"fmt"
	"strings"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewrun"
)

// FingerprintMarkerPrefix opens the HTML comment a posted inline comment
// carries its fingerprint in.
//
// Named here and defined beside the reader of it. Writing the fingerprint
// marker and reading it back are one format, and a second definition of where
// the version sits would drift silently: a fingerprint marker that does not
// parse suppresses nothing, which looks exactly like a pull request carrying
// nothing to suppress.
const FingerprintMarkerPrefix = reviewrun.FingerprintMarkerPrefix

// FingerprintMarker renders the fingerprint marker for one fingerprint.
func FingerprintMarker(fingerprint string) string {
	return reviewrun.FingerprintMarker(fingerprint)
}

// Placement is what became of each surviving finding when the review was laid
// out for GitHub.
//
// The grouping is by what a reader can do about a finding, not by why it is
// not inline. A finding blocks approval only where agtk can give somebody a
// thread to answer on, so the one distinction that matters downstream is
// whether the finding got a comment at all.
type Placement struct {
	// Inline are the findings that became inline comments, in the order they
	// were posted. They ride inside the review's one request.
	Inline []reviewrun.Finding
	// FileLevel are the findings that hang off a whole file: one that carries
	// no line, and one whose line the diff does not add. GitHub will not
	// accept either as an inline comment and will accept both against the
	// path, so each becomes a comment of its own — a separate request after
	// the review, because subject_type is not a field a review's draft
	// comments carry.
	FileLevel []reviewrun.Finding
	// Unattachable are the findings agtk can give nobody a thread to answer
	// on: one naming no path, and one naming a path the change does not
	// touch, which GitHub refuses. They are stated in the review body and
	// gate nothing — a gate with no remedy is a deadlock rather than a
	// control. A prompt-injection finding here is the one exception, and the
	// deadlock is the point.
	Unattachable []reviewrun.Finding
}

// Total is how many findings were laid out.
func (p Placement) Total() int {
	return len(p.Inline) + len(p.FileLevel) + len(p.Unattachable)
}

// Deadlocked lists the prompt-injection findings agtk could not attach.
//
// The material under review addresses the reviewer, agtk can offer nobody a
// thread to answer on, and the remedy is to change the code. ADR 0007.
func (p Placement) Deadlocked() []reviewrun.Finding {
	var out []reviewrun.Finding
	for _, f := range p.Unattachable {
		if f.Injected() {
			out = append(out, f)
		}
	}
	return out
}

// AddedLines is which lines of each file a change adds, keyed by path.
type AddedLines map[string]map[int]bool

// holds reports whether a comment on path at line would land on the diff.
func (a AddedLines) holds(path string, line int) bool {
	lines, ok := a[path]
	return ok && lines[line]
}

// touches reports whether the change names this path at all, which is what
// decides whether GitHub will accept a comment against the whole file.
//
// An empty path is not a path: a finding that names no file has nowhere to
// hang even when the diff is enormous.
func (a AddedLines) touches(path string) bool {
	if path == "" {
		return false
	}
	_, ok := a[path]
	return ok
}

// Build lays a finished review out as the payload that posts it, and the
// file-level comments that follow it.
//
// Every finding reaches the pull request. Where it reaches — an inline
// comment, a comment against the file, or the review body — is decided here,
// by whether GitHub will accept a comment where the finding points.
func Build(r *reviewrun.Review, pr githubapp.PullRequest, added AddedLines) (githubapp.ReviewPayload, Placement) {
	var place Placement
	comments := []githubapp.ReviewComment{}

	for _, f := range r.Findings {
		switch {
		case !added.touches(f.Path):
			place.Unattachable = append(place.Unattachable, f)
		case !f.HasLine() || !positionable(f, added):
			place.FileLevel = append(place.FileLevel, f)
		default:
			comments = append(comments, comment(f, added))
			place.Inline = append(place.Inline, f)
		}
	}

	return githubapp.ReviewPayload{
		CommitID: pr.HeadSHA,
		Body:     Body(r, pr, place),
		Event:    githubapp.EventComment,
		Comments: comments,
	}, place
}

// FileComments renders the comments that are posted against a whole file,
// after the review itself.
func FileComments(pr githubapp.PullRequest, place Placement) []githubapp.FileComment {
	out := make([]githubapp.FileComment, 0, len(place.FileLevel))
	for _, f := range place.FileLevel {
		out = append(out, githubapp.FileComment{
			CommitID: pr.HeadSHA,
			Path:     f.Path,
			Body:     CommentBody(f),
		})
	}
	return out
}

// positionable reports whether a finding names a line a comment can land on.
//
// The end of the region rather than its start, because that is the line an
// inline comment is anchored at and therefore the one GitHub validates. A
// finding whose region ends outside the diff is refused even when it begins
// inside it.
func positionable(f reviewrun.Finding, added AddedLines) bool {
	return added.holds(f.Path, anchorLine(f))
}

// AnchorLine is the line an inline comment is attached to, and therefore the
// line GitHub validates against the diff.
//
// Exported because a run that could not position a finding has to say which
// line it could not position it on, and that is this one rather than the
// finding's start: a region beginning on the diff and ending off it is refused
// for its end.
func AnchorLine(f reviewrun.Finding) int { return anchorLine(f) }

// anchorLine is the line an inline comment is attached to.
func anchorLine(f reviewrun.Finding) int {
	if f.EndLine != nil && *f.EndLine >= *f.StartLine {
		return *f.EndLine
	}
	return *f.StartLine
}

// comment renders one finding as an inline comment.
//
// A multi-line comment is asked for only when every line between the two ends
// is also on the diff. GitHub validates the whole span, so a region reaching
// back across unchanged code is refused — and one refusal costs the batch. Such a
// comment is on the region's last line, and its body says which lines it covers.
func comment(f reviewrun.Finding, added AddedLines) githubapp.ReviewComment {
	line := anchorLine(f)
	out := githubapp.ReviewComment{
		Path: f.Path,
		Line: line,
		Side: githubapp.SideRight,
	}
	region := ""
	if start := *f.StartLine; start < line {
		if spanIsAdded(f.Path, start, line, added) {
			side := githubapp.SideRight
			out.StartLine = &start
			out.StartSide = &side
		} else {
			region = fmt.Sprintf("Covers lines %d-%d.", start, line)
		}
	}
	out.Body = commentBody(f, region)
	return out
}

// spanIsAdded reports whether every line from start to end is on the diff.
func spanIsAdded(path string, start, end int, added AddedLines) bool {
	for line := start; line <= end; line++ {
		if !added.holds(path, line) {
			return false
		}
	}
	return true
}

// CommentBody renders one finding as the markdown of an inline comment.
//
// The failure scenario is stated beside the claim, because it is what a reply
// dismissing the finding has to answer: a finding is not disproved by
// assertion.
func CommentBody(f reviewrun.Finding) string { return commentBody(f, "") }

// commentBody is CommentBody with region, when it is not empty, below the claim.
func commentBody(f reviewrun.Finding, region string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\n%s\n", findingHeading(f), prose(f.Issue))
	if region != "" {
		fmt.Fprintf(&b, "\n%s\n", region)
	}
	writeDetail(&b, f, -1)
	writeCarried(&b, f, carriedField)
	fmt.Fprintf(&b, "\n%s\n", attribution(f))
	// Last, and on its own line: a marker inside a paragraph is still
	// invisible, but a reader diffing raw bodies should find it in one place.
	if f.Carried != nil {
		fmt.Fprintf(&b, "\n%s", CarriedMarker(*f.Carried))
	}
	fmt.Fprintf(&b, "\n%s\n", FingerprintMarker(f.Fingerprint()))
	return b.String()
}

// findingHeading renders a finding's severity and category. An unverified finding is
// marked and names the severity it was filed at: it counts one step lower, and
// a reader weighing it needs both. A pre-existing finding is marked as one,
// and an introduced one is not.
//
// Every tag follows the bold severity-and-category span, which a reader of the
// posted comment parses as the heading's start.
func findingHeading(f reviewrun.Finding) string {
	h := fmt.Sprintf("**%s — %s**", f.Severity, label(f.Category))
	if f.Unverified() {
		h += " · _unverified"
		if f.FiledSeverity != "" {
			h += fmt.Sprintf(", filed at %s", f.FiledSeverity)
		}
		h += "_"
	}
	if f.Origin == reviewrun.OriginPreexisting {
		h += " · _pre-existing_"
	}
	return h
}

// writeDetail renders what follows a finding's claim: the failure scenario,
// the suggestion and the validator's verdict. Every one of them is a model's
// own words and passes through prose, and each is clipped to n characters, or
// kept whole when n is negative.
func writeDetail(b *strings.Builder, f reviewrun.Finding, n int) {
	if s := clip(prose(f.FailureScenario), n); s != "" {
		fmt.Fprintf(b, "\n**Fails when:** %s\n", s)
	}
	if s := clip(prose(f.Suggestion), n); s != "" {
		fmt.Fprintf(b, "\n%s\n", s)
	}
	if v := clip(verdict(f), n); v != "" {
		fmt.Fprintf(b, "\n**Validator:** %s\n", v)
	}
}

// verdict says what a validator made of a finding, with its reason, and is
// empty when no validator was asked.
func verdict(f reviewrun.Finding) string {
	switch {
	case f.Verdict != nil && f.Verdict.Verdict != "":
		if r := prose(f.Verdict.Reason); r != "" {
			return f.Verdict.Verdict + " — " + r
		}
		return f.Verdict.Verdict
	case f.NotValidated:
		return "did not answer, so nothing checked this finding"
	}
	return ""
}

// prose renders a finding's own words, with nothing in them able to open an
// HTML comment.
//
// A body carries exactly one fingerprint marker, and a later run reads
// identity back off the pull request from it. The words around it are written
// by a model that read a diff somebody else wrote, so text arriving as an
// issue or a suggestion can carry a marker of its own choosing — and a reader
// that found two would have no way to tell which one this review meant.
// Breaking the opening delimiter is enough: what is left renders as the four
// characters a person sees, and matches nothing.
func prose(s string) string {
	return strings.ReplaceAll(strings.TrimSpace(s), "<!--", "&lt;!--")
}

// label renders a short model-supplied field — a category or a path — for a
// heading or a code span: on one line, through prose, and with no backtick
// that could close the span it sits in. A category and a path are as much a
// model's words as an issue is, and either can carry a marker of its own.
func label(s string) string {
	return prose(strings.ReplaceAll(strings.Join(strings.Fields(s), " "), "`", "'"))
}

// attribution says who reported a finding and how many reached it, so a reader
// can weigh a claim one reviewer made alone against one three reached
// independently.
func attribution(f reviewrun.Finding) string {
	parts := []string{"reported by " + f.Reviewer}
	if f.Corroboration > 1 {
		parts = append(parts, fmt.Sprintf("%d instances agreed", f.Corroboration))
	}
	return "<sub>" + strings.Join(parts, " · ") + "</sub>"
}
