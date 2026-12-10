package triagecheck

import "testing"

func TestFirstLineIsGhsComplaint(t *testing.T) {
	for _, c := range []struct {
		stdout, stderr string
		code           int
		want           string
	}{
		{"out", "err\nmore", 1, "err"},
		{"out\nmore", " ", 1, "out"},
		{"", "", 4, "gh exited 4"},
	} {
		if got := firstLine(c.stdout, c.stderr, c.code); got != c.want {
			t.Errorf("firstLine(%q, %q, %d) = %q, want %q", c.stdout, c.stderr, c.code, got, c.want)
		}
	}
}
