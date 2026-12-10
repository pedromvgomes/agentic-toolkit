package reviewgit

import (
	"strings"
	"testing"
)

func TestSplitLinesBreaksAtEveryLineBreak(t *testing.T) {
	if got := SplitLines("a\r\nb\rc\n"); strings.Join(got, "|") != "a|b|c" {
		t.Errorf("SplitLines = %q", got)
	}
	if SplitLines("") != nil {
		t.Error("SplitLines of nothing is not nil")
	}
}
