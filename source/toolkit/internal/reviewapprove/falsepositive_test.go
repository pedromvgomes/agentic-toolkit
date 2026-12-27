package reviewapprove

import "testing"

func TestOnlyAReplyThatOpensWithTheMarkingClearsAndGivesItsReason(t *testing.T) {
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
		{"any case", "AGTK: False Positive: x", "x"},
		{"a reason of a digit", "agtk: false positive: 1", "1"},
		{"a reason of a non-ASCII letter", "agtk: false positive: é", "é"},
		{"the reason below", "agtk: false positive\nbounded by the caller\nsee a.go:3", "bounded by the caller\nsee a.go:3"},
		{"the reason below a colon and a CRLF", "agtk: false positive:\r\nbounded\r\n", "bounded"},
		{"the reason below a CRLF", "agtk: false positive\r\nbounded\r\n", "bounded"},
		{"more below the reason", "agtk: false positive: x\n\nScenario: y", "x\n\nScenario: y"},
		{"after blank lines", "\n\n  agtk: false positive: x", "x"},
		{"after a quote", "> agtk: false positive: old\n> more\n\nagtk: false positive: x", "x"},

		{"an empty reply", "", ""},
		{"no reason at all", "agtk: false positive", ""},
		{"a separator and no reason", "agtk: false positive:", ""},
		{"a reason of punctuation", "agtk: false positive: ?!", ""},
		{"a question", "agtk: false positive?", ""},
		{"a question of several words", "agtk: false positive or a real bug?", ""},
		{"a longer word", "agtk: false positives need a reason", ""},
		{"a quote alone", "> agtk: false positive: x", ""},
		{"after other text", "I disagree, do not write:\nagtk: false positive: x", ""},
		{"a fenced example", "```\nagtk: false positive: x\n```", ""},
		{"an example in a list", "- ```\n  agtk: false positive: x\n  ```", ""},
	} {
		got, ok := markFalsePositive(c.body)
		if ok != (c.reason != "") || got.Reason != c.reason {
			t.Errorf("%s: markFalsePositive(%q) = %q, %v; want %q", c.name, c.body, got.Reason, ok, c.reason)
		}
	}
}
