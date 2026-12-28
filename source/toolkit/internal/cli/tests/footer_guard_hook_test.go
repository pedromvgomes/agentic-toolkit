package tests

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A hook's environment need not have the installer's default directory on its
// PATH, and an agtk the hook cannot find allows every command.
func TestTheFooterGuardHookFindsAnAgtkInTheDefaultInstallDirectory(t *testing.T) {
	var settings struct {
		Hooks map[string][]struct {
			Hooks []struct{ Command string } `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(readRendered(t, renderDefaultStack(t), ".claude/settings.json")), &settings); err != nil {
		t.Fatal(err)
	}
	var command string
	for _, entry := range settings.Hooks["PreToolUse"] {
		for _, h := range entry.Hooks {
			if strings.Contains(h.Command, "agtk guard footers") {
				command = h.Command
			}
		}
	}

	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	home, onPath := t.TempDir(), t.TempDir()
	run := func() int {
		cmd := exec.Command(sh, "-c", command)
		cmd.Env = []string{"HOME=" + home, "PATH=" + onPath}
		var exit *exec.ExitError
		if err := cmd.Run(); err != nil && !errors.As(err, &exit) {
			t.Fatal(err)
		}
		return cmd.ProcessState.ExitCode()
	}

	if code := run(); code != 0 {
		t.Errorf("without an agtk the hook exits %d, want 0", code)
	}
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	// Answers --help, and denies the command itself as `guard footers` does.
	stub := "#!" + sh + "\n[ \"$3\" = --help ] || exit 2\n"
	if err := os.WriteFile(filepath.Join(bin, "agtk"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	if code := run(); code != 2 {
		t.Errorf("with an agtk in %s the hook exits %d, want its 2", bin, code)
	}

	allows := "#!" + sh + "\nexit 0\n"
	if err := os.WriteFile(filepath.Join(onPath, "agtk"), []byte(allows), 0o755); err != nil {
		t.Fatal(err)
	}
	if code := run(); code != 0 {
		t.Errorf("with an agtk on the PATH as well the hook exits %d, want that one's 0", code)
	}
}
