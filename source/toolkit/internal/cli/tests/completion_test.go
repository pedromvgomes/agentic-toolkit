package tests

import "testing"

// Each shell's completion script is printed on stdout, which is what a user
// evaluates or redirects into a file.
func TestCompletionPrintsAScriptForEachShell(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish"} {
		res := runBinary(t, "completion", shell)
		if res.Code != 0 {
			t.Errorf("completion %s exited %d: %s", shell, res.Code, res.Stderr)
		}
		if len(res.Stdout) == 0 {
			t.Errorf("completion %s printed no script", shell)
		}
	}
}
