package tests

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/backlog"
)

var hexColour = regexp.MustCompile(`^[0-9a-f]{6}$`)

func TestTheLabelSetIsTheSixteenCanonicalLabelsInOrder(t *testing.T) {
	var names []string
	for _, label := range backlog.Labels() {
		names = append(names, label.Name)
	}
	want := []string{
		backlog.LabelStub, backlog.LabelBlocked, backlog.LabelQueued, backlog.LabelInProgress,
		backlog.LabelBuilt, backlog.LabelInReview, backlog.LabelFailed, backlog.LabelNeedsHuman, backlog.LabelNeedsInfo,
		backlog.LabelInitiative, backlog.LabelFeature, backlog.LabelBacklogItem, backlog.LabelDeferred,
		backlog.LabelSeverityRed, backlog.LabelSeverityAmber, backlog.LabelSeverityGreen,
	}
	if !slices.Equal(names, want) {
		t.Errorf("labels = %v, want %v", names, want)
	}
	for _, name := range want {
		if !strings.HasPrefix(name, "agtk:") {
			t.Errorf("%s is outside the agtk: prefix", name)
		}
	}
}

// Sync writes each colour as GitHub accepts it: six hex digits, no leading '#'.
func TestEveryLabelHasAHexColourAndAOneLineDescription(t *testing.T) {
	for _, label := range backlog.Labels() {
		if !hexColour.MatchString(label.Color) {
			t.Errorf("%s colour %q is not six lower-case hex digits", label.Name, label.Color)
		}
		if strings.TrimSpace(label.Description) == "" || strings.ContainsAny(label.Description, "\r\n") {
			t.Errorf("%s description %q is not one non-empty line", label.Name, label.Description)
		}
		// GitHub refuses a label description longer than 100 characters.
		if len([]rune(label.Description)) > 100 {
			t.Errorf("%s description is %d characters, more than GitHub accepts", label.Name, len([]rune(label.Description)))
		}
	}
}

func TestTheStubAndNeedsInfoLabelsCarryTheirColours(t *testing.T) {
	want := map[string]string{backlog.LabelStub: "57606a", backlog.LabelNeedsInfo: "f9a03f"}
	for _, label := range backlog.Labels() {
		if colour, ok := want[label.Name]; ok && label.Color != colour {
			t.Errorf("%s colour = %q, want %q", label.Name, label.Color, colour)
		}
	}
}

func TestNoTwoLabelsShareAColour(t *testing.T) {
	seen := map[string]string{}
	for _, label := range backlog.Labels() {
		if other, ok := seen[label.Color]; ok {
			t.Errorf("%s and %s share the colour %s", other, label.Name, label.Color)
		}
		seen[label.Color] = label.Name
	}
}

func TestChangingTheReturnedLabelsChangesNoLaterRead(t *testing.T) {
	first := backlog.Labels()
	first[0].Name = "agtk:tampered"
	if backlog.Labels()[0].Name != backlog.LabelStub {
		t.Error("a change to one caller's labels reached the next caller")
	}
}

func TestNoRetiredLabelIsCanonical(t *testing.T) {
	canonical := map[string]bool{}
	for _, label := range backlog.Labels() {
		canonical[label.Name] = true
	}
	for _, r := range backlog.Retired() {
		if canonical[r.Name] {
			t.Errorf("%s is both retired and canonical", r.Name)
		}
	}
}

func TestEveryRetiredReplacementIsCanonicalAndNeverQueued(t *testing.T) {
	canonical := map[string]bool{}
	for _, label := range backlog.Labels() {
		canonical[label.Name] = true
	}
	for _, r := range backlog.Retired() {
		if r.ReplacedBy == nil {
			continue
		}
		if !canonical[*r.ReplacedBy] {
			t.Errorf("%s is replaced by %s, which is not canonical", r.Name, *r.ReplacedBy)
		}
		if *r.ReplacedBy == backlog.LabelQueued {
			t.Errorf("%s is replaced by %s, which would queue its issues", r.Name, backlog.LabelQueued)
		}
	}
}

func TestNoRetiredNameContainsAComma(t *testing.T) {
	for _, r := range backlog.Retired() {
		if strings.Contains(r.Name, ",") {
			t.Errorf("%q contains a comma", r.Name)
		}
	}
}

func TestRetiredReturnsACopy(t *testing.T) {
	first := backlog.Retired()
	*first[0].ReplacedBy = "changed"
	first[0].Name = "changed"
	if got := backlog.Retired()[0]; got.Name == "changed" || *got.ReplacedBy == "changed" {
		t.Errorf("a caller's change reached the retired set: %+v", got)
	}
}

func TestARetiredLabelWithNoReplacementMarshalsNull(t *testing.T) {
	out, err := json.Marshal(backlog.RetiredLabel{Name: "agtk:gone"})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"name":"agtk:gone","replaced_by":null}`; string(out) != want {
		t.Errorf("marshalled = %s, want %s", out, want)
	}
}
