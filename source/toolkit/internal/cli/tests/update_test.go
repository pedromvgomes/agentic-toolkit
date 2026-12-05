package tests

import (
	"strings"
	"testing"
)

// A test build carries no release version, so it is a development build:
// `agtk update --check` and `agtk update --yes` refuse with exit 1 and say
// why, making no network call and installing nothing.
func TestUpdateOnADevelopmentBuildRefusesAndSaysWhy(t *testing.T) {
	for _, args := range [][]string{{"update", "--check"}, {"update", "--yes"}} {
		stdout, stderr, err := runCLI(t, t.TempDir(), args...)
		if code := exitCodeOf(t, err); code != 1 {
			t.Errorf("agtk %s on a development build exited %d, want 1: %s", strings.Join(args, " "), code, stderr)
		}
		if err == nil || !strings.Contains(err.Error(), "development build") {
			t.Errorf("agtk %s did not name the development build: %v\nstdout: %s\nstderr: %s", strings.Join(args, " "), err, stdout, stderr)
		}
	}
}
