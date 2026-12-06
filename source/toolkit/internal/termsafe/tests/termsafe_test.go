package tests

import (
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/termsafe"
)

func TestVisibleEscapesWhatMovesATerminal(t *testing.T) {
	for in, want := range map[string]string{
		"plain\ttext\n":        "plain\ttext\n",
		"\x1b[2K\x1b[1Ahidden": "\\x1b[2K\\x1b[1Ahidden",
		"a\x7fb":               "a\\x7fb",
		"a\u009bb":             "a\\u009bb",
		"a\xffb":               "a\\xffb",
	} {
		if got := termsafe.Visible(in); got != want {
			t.Errorf("Visible(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestJSONControlsEscapesDELAndC1(t *testing.T) {
	in := "{\"a\": \"x\u009b2Ky\u007fz\"}"
	want := "{\"a\": \"x\\u009b2Ky\\u007fz\"}"
	if got := termsafe.JSONControls(in); got != want {
		t.Errorf("JSONControls(%q) = %q, want %q", in, got, want)
	}
}
