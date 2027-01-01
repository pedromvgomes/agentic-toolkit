package tests

import (
	"reflect"
	"testing"

	"go.pedromvgomes.dev/agentic-toolkit/reviewanswers"
)

// The marker carries what approval reads, and reads back whole.
func TestAQuestionMarkerReadsBackAsItWasWritten(t *testing.T) {
	bug := reviewanswers.QuestionRef{ID: "0123456789ab", Finding: "0123456789ab", Pass: 3,
		Options: []string{reviewanswers.OptionDefer, reviewanswers.OptionDirect, reviewanswers.OptionStop}}
	step := reviewanswers.QuestionRef{ID: "x", Pass: 2, Options: []string{reviewanswers.OptionMore, reviewanswers.OptionStop}}
	for _, want := range []reviewanswers.QuestionRef{bug, step} {
		got, ok := reviewanswers.ParseQuestionMarker("text\n\n" + reviewanswers.QuestionMarker(want) + "\n")
		if !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("read back %+v, %v; want %+v", got, ok, want)
		}
	}
}

// A question's thread is known by how it opens, so one that quotes it, or opens with
// a longer id, is another.
func TestAThreadAsksOnlyTheQuestionItOpensWith(t *testing.T) {
	marker := reviewanswers.QuestionMarker(reviewanswers.QuestionRef{ID: "abc"})
	for body, want := range map[string]bool{marker + " why": true, "> " + marker: false, "abc": false} {
		if got := reviewanswers.Asks(body, "abc"); got != want {
			t.Errorf("%q: %v, want %v", body, got, want)
		}
	}
	if reviewanswers.Asks(marker, "ab") {
		t.Error("the start of an id is taken for it")
	}
}
