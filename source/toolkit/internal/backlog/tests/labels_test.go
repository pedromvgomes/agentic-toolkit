package tests

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/backlog"
)

var hexColour = regexp.MustCompile(`^[0-9a-f]{6}$`)

func TestTheLabelSetIsTheElevenCanonicalLabelsInOrder(t *testing.T) {
	var names []string
	for _, label := range backlog.Labels() {
		names = append(names, label.Name)
	}
	want := []string{
		backlog.LabelStub, backlog.LabelBlocked, backlog.LabelQueued, backlog.LabelInProgress,
		backlog.LabelInReview, backlog.LabelFailed, backlog.LabelNeedsHuman, backlog.LabelNeedsInfo,
		backlog.LabelInitiative, backlog.LabelFeature, backlog.LabelBacklogItem,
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

func TestChangingTheReturnedLabelsChangesNoLaterRead(t *testing.T) {
	first := backlog.Labels()
	first[0].Name = "agtk:tampered"
	if backlog.Labels()[0].Name != backlog.LabelStub {
		t.Error("a change to one caller's labels reached the next caller")
	}
}
