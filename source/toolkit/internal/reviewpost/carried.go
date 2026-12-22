package reviewpost

import (
	"fmt"
	"strings"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewrun"
)

// CarriedMarkerPrefix opens the HTML comment that says a finding was carried
// from the review of the branch before its pull request. It is a marker of its
// own, so neither the fingerprint marker's reader nor the review marker's
// matches it.
const CarriedMarkerPrefix = "<!-- agtk:carried"

// carriedMarkerVersion is the version of the marker's fields.
const carriedMarkerVersion = "v1"

// CarriedMarker renders the marker: how the finding ended there and, when a
// redesign was run for its chain, the chain's name.
func CarriedMarker(c reviewrun.Carried) string {
	fields := []string{CarriedMarkerPrefix, carriedMarkerVersion, "outcome=" + c.Outcome}
	if c.Redesigned != "" {
		fields = append(fields, "redesigned="+c.Redesigned)
	}
	return strings.Join(append(fields, "-->"), " ")
}

// carriedOutcomes says how a carried finding ended before the pull request.
var carriedOutcomes = map[string]string{
	"carried":   "a redesign of its fix did not close it",
	"unfixed":   "its fix landed no commit",
	"left":      "it was left for a person",
	"undecided": "no decision on it was confirmed",
}

// carriedField bounds each field of a finding's history. A chain has at most one
// finding per pass and line, but each quotes a model at whatever length it wrote.
const carriedField = 600

// writeCarried renders a carried finding's history, and nothing for one that is
// not carried. Everything quoted from a finding, or from the run that tried to
// fix it, passes through prose and is on one line, so it neither opens a marker
// nor leaves its bullet.
func writeCarried(b *strings.Builder, f reviewrun.Finding, field int) {
	c := f.Carried
	if c == nil {
		return
	}
	fmt.Fprintf(b, "\n**Carried from the review before this pull request:** %s.", carriedOutcomes[c.Outcome])
	if reason := oneLine(c.Reason, field); reason != "" {
		fmt.Fprintf(b, " %s", reason)
	}
	b.WriteString("\n")
	if c.Redesigned != "" {
		fmt.Fprintf(b, "\nIts chain of fixes, `%s`, was redesigned once. It gets one more redesign here, together "+
			"with every other finding carried from that chain, and then its owner is asked.\n", c.Redesigned)
	}
	if len(c.Tried) > 0 {
		b.WriteString("\nThe rest of the chain:\n\n")
	}
	for _, t := range c.Tried {
		how := t.Outcome
		if t.WasRedesigned {
			how += " by a redesign"
			if t.Commit == "" {
				how = "redesign failed"
			}
		}
		if t.Commit != "" {
			how += fmt.Sprintf(" in `%s`", t.Commit)
		}
		fmt.Fprintf(b, "- pass %d, `%s:%d`, %s: %s\n", t.Pass, clip(label(t.Path), nameCap), t.Line, how, oneLine(t.Issue, field))
	}
}

func oneLine(s string, n int) string {
	return clip(prose(strings.Join(strings.Fields(s), " ")), n)
}
