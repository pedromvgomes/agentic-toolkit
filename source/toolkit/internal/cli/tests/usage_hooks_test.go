package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// usageHookInput spans lines and ends without a newline, so a hook that reads
// it by line or rewrites it hands `agtk` something else.
const usageHookInput = "{\"session_id\":\"s\",\n \"prompt_id\":\"p\",\n \"prompt\":\"a  \\\\n $HOME\"}"

// runUsageHook runs command under `sh -c` with usageHookInput on stdin, a
// temporary HOME and a PATH holding only cat. A non-empty stub is installed as
// agtk in $HOME/.local/bin, which the hook has to add to PATH itself. The stub
// runs with $LOG naming the returned directory.
func runUsageHook(t *testing.T, command, stub string) (log, output string, exit int) {
	t.Helper()

	bin, home, log := t.TempDir(), t.TempDir(), t.TempDir()
	cat, err := exec.LookPath("cat")
	if err != nil {
		t.Fatalf("cat not on PATH: %v", err)
	}
	if err := os.Symlink(cat, filepath.Join(bin, "cat")); err != nil {
		t.Fatal(err)
	}
	if stub != "" {
		local := filepath.Join(home, ".local", "bin")
		if err := os.MkdirAll(local, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(local, "agtk"), []byte("#!/bin/sh\n"+stub), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	cmd := exec.Command("sh", "-c", command)
	cmd.Env = []string{"HOME=" + home, "PATH=" + bin, "LOG=" + log}
	cmd.Stdin = strings.NewReader(usageHookInput)
	out, err := cmd.CombinedOutput()
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("run hook: %v", err)
		}
		exit = ee.ExitCode()
	}
	return log, string(out), exit
}

// recordingAgtk logs each call and what it reads on stdin, one file per
// subcommand, and fails `monitor start`.
const recordingAgtk = `printf '%s\n' "$*" >> "$LOG/calls"
cat > "$LOG/$1-$2"
[ "$1" = monitor ] && exit 1
exit 0
`

func TestTheUsageSessionStartHookStartsTheCollectorThenHandsTheInputToSessionInit(t *testing.T) {
	sessionStart, _ := usageHookCommands(t)

	log, _, _ := runUsageHook(t, sessionStart, recordingAgtk)
	if got, want := readFile(t, filepath.Join(log, "calls")), "monitor start\nsession init CLAUDE\n"; got != want {
		t.Errorf("agtk was called with %q, want %q", got, want)
	}
	if got := readFile(t, filepath.Join(log, "monitor-start")); got != "" {
		t.Errorf("monitor start read %q from the hook input", got)
	}
	if got := readFile(t, filepath.Join(log, "session-init")); got != usageHookInput {
		t.Errorf("session init read %q, want %q", got, usageHookInput)
	}
}

func TestTheUsagePromptHookHandsTheInputToSessionPrompt(t *testing.T) {
	_, promptSubmit := usageHookCommands(t)

	log, _, _ := runUsageHook(t, promptSubmit, recordingAgtk)
	if got, want := readFile(t, filepath.Join(log, "calls")), "session prompt\n"; got != want {
		t.Errorf("agtk was called with %q, want %q", got, want)
	}
	if got := readFile(t, filepath.Join(log, "session-prompt")); got != usageHookInput {
		t.Errorf("session prompt read %q, want %q", got, usageHookInput)
	}
}

func TestTheUsageHooksNeverShowAFailureInTheSession(t *testing.T) {
	sessionStart, promptSubmit := usageHookCommands(t)

	for _, tc := range []struct{ name, stub string }{
		{"no agtk", ""},
		{"an agtk that prints", "echo out\necho err >&2\n"},
		{"an agtk that exits 2", "echo out\necho err >&2\nexit 2\n"},
	} {
		for event, command := range map[string]string{"SessionStart": sessionStart, "UserPromptSubmit": promptSubmit} {
			t.Run(tc.name+"/"+event, func(t *testing.T) {
				_, output, exit := runUsageHook(t, command, tc.stub)
				if exit != 0 || output != "" {
					t.Errorf("exit %d, output %q; want exit 0 and no output", exit, output)
				}
			})
		}
	}
}
