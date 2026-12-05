package reviewpost

import "testing"

// clip keeps a string whole when it fits or n is negative, and cuts it
// otherwise, marking the cut; zero cuts to nothing.
func TestClipCutsToTheLengthAndKeepsWhatFits(t *testing.T) {
	for _, tc := range []struct {
		name string
		s    string
		n    int
		want string
	}{
		{"negative keeps whole", "abc", -1, "abc"},
		{"zero cuts to nothing", "abc", 0, "…"},
		{"zero of empty", "", 0, ""},
		{"cut", "abc", 1, "a…"},
		{"exact length", "abc", 3, "abc"},
		{"longer than needed", "abc", 4, "abc"},
	} {
		if got := clip(tc.s, tc.n); got != tc.want {
			t.Errorf("%s: clip(%q, %d) = %q, want %q", tc.name, tc.s, tc.n, got, tc.want)
		}
	}
}
