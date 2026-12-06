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

func TestVisibleEscapesExactlyTheControlRanges(t *testing.T) {
	for in, want := range map[string]string{
		"\x00":     "\\x00",
		"\x1f":     "\\x1f",
		" ":        " ",
		"~":        "~",
		"\x7f":     "\\x7f",
		"\u0080":   "\\u0080",
		"\u009f":   "\\u009f",
		" ":        " ",
		"é":        "é",
		"\t\n":     "\t\n",
		"\x0b\x0d": "\\x0b\\x0d",
	} {
		if got := termsafe.Visible(in); got != want {
			t.Errorf("Visible(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestJSONControlsEscapesExactlyDELAndC1(t *testing.T) {
	for in, want := range map[string]string{
		"~":      "~",
		"\x7f":   "\\u007f",
		"\u0080": "\\u0080",
		"\u009f": "\\u009f",
		" ":      " ",
		"é":      "é",
		" ":      " ",
		"\t":     "\t",
	} {
		if got := termsafe.JSONControls(in); got != want {
			t.Errorf("JSONControls(%q) = %q, want %q", in, got, want)
		}
	}
}
