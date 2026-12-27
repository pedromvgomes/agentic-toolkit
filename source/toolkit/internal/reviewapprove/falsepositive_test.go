package reviewapprove

import "testing"

func TestOnlyALineThatIsTheMarkingClearsAndGivesItsReason(t *testing.T) {
	const fenced = "```"
	for _, c := range []struct {
		name, body string
		reason     string // empty when the reply marks nothing
	}{
		{"a colon", "agtk: false positive: guarded upstream", "guarded upstream"},
		{"a dash", "agtk: false positive — guarded", "guarded"},
		{"an en dash", "agtk: false positive – guarded", "guarded"},
		{"a hyphen", "agtk: false positive-guarded", "guarded"},
		{"a full stop", "agtk: false positive. Guarded", "Guarded"},
		{"a comma", "agtk: false positive, guarded", "guarded"},
		{"a space", "agtk: false positive guarded", "guarded"},
		{"a tab", "agtk: false positive\tguarded", "guarded"},
		{"any case", "AGTK: False Positive: x", "x"},
		{"three spaces of indentation", "   agtk: false positive: x", "x"},
		{"a reason of a digit", "agtk: false positive: 1", "1"},
		{"a reason of a non-ASCII letter", "agtk: false positive: é", "é"},
		{"the reason below", "agtk: false positive\nbounded by the caller\nsee a.go:3", "bounded by the caller\nsee a.go:3"},
		{"the reason below a CRLF line", "agtk: false positive\r\nbounded\r\n", "bounded"},
		{"a CRLF line", "agtk: false positive: bounded\r\n", "bounded"},

		{"a question", "agtk: false positive?", ""},
		{"a question with a reason below", "agtk: false positive?\nwhy", ""},
		{"a longer word", "agtk: false positives need a reason", ""},
		{"no reason at all", "agtk: false positive", ""},
		{"a reason of punctuation", "agtk: false positive: ?!", ""},
		{"a reason below of punctuation", "agtk: false positive\n...\n", ""},
		{"a backtick fence", "Do not write:\n" + fenced + "\nagtk: false positive: x\n" + fenced, ""},
		{"a tilde fence", "~~~text\nagtk: false positive: x\n~~~", ""},
		{"an indented fence", "   " + fenced + "\nagtk: false positive: x\n   " + fenced, ""},
		{"an unclosed fence", fenced + "\nagtk: false positive: x\n", ""},
		{"a fence a shorter run does not close", "````\n" + fenced + "\nagtk: false positive: x\n````", ""},
		{"a fence another character does not close", fenced + "\n~~~\nagtk: false positive: x", ""},
		{"a fence a run with text does not close", fenced + "\n" + fenced + "go\nagtk: false positive: x", ""},
		{"a fence an indented run does not close", fenced + "\n    " + fenced + "\nagtk: false positive: x", ""},
		{"four spaces of indentation", "    agtk: false positive: x", ""},
		{"a tab of indentation", "\tagtk: false positive: x", ""},
		{"a tab after spaces", "  \tagtk: false positive: x", ""},

		{"after a closed fence", fenced + "\nx := 1\n" + fenced + "\nagtk: false positive: y", "y"},
		{"after a fence closed by a longer run and spaces", fenced + "\nx\n`````  \r\nagtk: false positive: y", "y"},
		{"after two backticks", "``\nagtk: false positive: y", "y"},
		{"after a line of inline code", fenced + "x" + fenced + " is wrong\nagtk: false positive: y", "y"},
		{"after a tilde fence whose info holds a backtick", "~~~ `a`\nz\n~~~\nagtk: false positive: y", "y"},
		{"after a line that is no marking", "agtk: false positive?\nagtk: false positive: y", "y"},
		{"after a marking with no reason", "agtk: false positive: ?\nagtk: false positive: y", "y"},
	} {
		got, ok := markFalsePositive(c.body)
		if ok != (c.reason != "") || got.Reason != c.reason {
			t.Errorf("%s: markFalsePositive(%q) = %q, %v; want %q", c.name, c.body, got.Reason, ok, c.reason)
		}
	}
}
