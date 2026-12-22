package reviewrun

import (
	"reflect"
	"strings"
	"testing"
)

// The marker reads back as it was written, and one naming no finding is a
// statement of its own rather than a missing marker.
func TestAReportedMarkerSurvivesBeingWrittenAndReadBack(t *testing.T) {
	for _, tc := range []struct {
		marker ReportedMarker
		want   string
	}{
		{ReportedMarker{Head: head}, "<!-- agtk:reported v1 head=" + head + " -->"},
		{ReportedMarker{Head: head, Findings: []ReportedFinding{
			{Fingerprint: "aaaaaaaaaaaa", Severity: SeverityRed},
			{Fingerprint: "0123456789ab", Severity: SeverityGreen},
		}}, "<!-- agtk:reported v1 head=" + head + " aaaaaaaaaaaa=RED 0123456789ab=GREEN -->"},
	} {
		if got := tc.marker.Render(); got != tc.want {
			t.Errorf("rendered %q, want %q", got, tc.want)
		}
		got, ok := ParseReportedMarker("## a review\n\n" + tc.want + "\n")
		if !ok || !reflect.DeepEqual(got, tc.marker) {
			t.Errorf("read back %+v (%v), want %+v", got, ok, tc.marker)
		}
	}
}

// A list read in part would present the findings it lost as fixed, so whatever
// cannot be read whole is absent.
func TestAReportedMarkerThatCannotBeReadWholeIsAbsent(t *testing.T) {
	good := ReportedMarker{Head: head}.Render()
	open := "<!-- agtk:reported v1 head=" + head
	for name, body := range map[string]string{
		"no marker":                  "## a review\n",
		"only a review marker":       ReviewMarker{Head: head, Complete: true}.Render(),
		"two markers":                good + "\n" + good,
		"a second, malformed marker": good + "\n<!-- agtk:reported v9 -->",
		"a second, unclosed marker":  good + "\n<!-- agtk:reported v1",
		"another version":            strings.Replace(good, " v1 ", " v2 ", 1),
		"no head":                    "<!-- agtk:reported v1 -->",
		"an empty head":              "<!-- agtk:reported v1 head= -->",
		"a finding before the head":  "<!-- agtk:reported v1 aaaaaaaaaaaa=RED head=" + head + " -->",
		"a second head":              open + " head=" + head + " -->",
		"an unknown field":           open + " since=" + head + " -->",
		"a key not a fingerprint":    open + " aaaa=RED -->",
		"an unknown severity":        open + " aaaaaaaaaaaa=PUCE -->",
		"a token that is not a pair": open + " aaaaaaaaaaaa -->",
		"never closed":               open + " aaaaaaaaaaaa=RED",
	} {
		if got, ok := ParseReportedMarker(body); ok {
			t.Errorf("%s: read as %+v", name, got)
		}
	}
}
