package tests

import (
	"strings"
	"testing"
)

// The exit codes hooks and skills branch on, observed through the binary.

// A hook reads 2 as "denied" and 1 as "the guard itself broke".
func TestGuardFootersExitCodesThroughTheBinary(t *testing.T) {
	deny := `{"tool_name":"Bash","tool_input":{"command":"git commit -m \"subject\n\nCo-Authored-By: Someone <s@example.com>\""},"cwd":"/tmp"}`
	allow := `{"tool_name":"Bash","tool_input":{"command":"git commit -m subject"},"cwd":"/tmp"}`

	if res := runBinaryIn(t, t.TempDir(), deny, "guard", "footers"); res.Code != 2 {
		t.Errorf("a footer exited %d, want 2; stderr: %s", res.Code, res.Stderr)
	}
	if res := runBinaryIn(t, t.TempDir(), allow, "guard", "footers"); res.Code != 0 {
		t.Errorf("a clean commit exited %d, want 0; stderr: %s", res.Code, res.Stderr)
	}
}

// A flag or argument-count error is refused with usageErrorExit, 2, and
// nothing on stdout, so a caller reading stdout never takes an error for
// output. 1 is left to a command that ran and failed, such as `pr wait` on a
// malformed pull request reference.
func TestAMalformedCommandLineExitsWithTheUsageErrorCode(t *testing.T) {
	for _, args := range [][]string{
		{"--bogus"},
		{"memory", "stats", "--bogus"},
		{"bogus"},
		{"memory", "bogus"},
	} {
		res := runBinary(t, args...)
		if res.Code != usageErrorExit {
			t.Errorf("agtk %s exited %d, want %d", strings.Join(args, " "), res.Code, usageErrorExit)
		}
		if res.Stdout != "" {
			t.Errorf("agtk %s wrote to stdout: %q", strings.Join(args, " "), res.Stdout)
		}
		if res.Stderr == "" {
			t.Errorf("agtk %s failed without saying why", strings.Join(args, " "))
		}
	}
}

// A bare invocation of the root or of a group prints help and succeeds.
func TestAGroupWithNoSubcommandPrintsHelpAndSucceeds(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "Available Commands:"},
		{[]string{"memory"}, "Available Commands:"},
	} {
		res := runBinary(t, tc.args...)
		if res.Code != 0 {
			t.Errorf("agtk %s exited %d: %s", strings.Join(tc.args, " "), res.Code, res.Stderr)
		}
		if !strings.Contains(res.Stdout, tc.want) {
			t.Errorf("agtk %s did not print help:\n%s", strings.Join(tc.args, " "), res.Stdout)
		}
	}
}

func TestPRWaitRefusesAnArgumentThatIsNotAPullRequest(t *testing.T) {
	res := runBinary(t, "pr", "wait", "notapr")
	if res.Code != 1 {
		t.Errorf("exited %d, want 1", res.Code)
	}
	if res.Stdout != "" {
		t.Errorf("wrote to stdout: %q", res.Stdout)
	}
}
