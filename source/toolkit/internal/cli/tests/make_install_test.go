package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The Relay workflow installs agtk from a fresh clone on a runner that has only Go and make. The
// stubs stand in for the tools, so nothing is built: go records its calls and fails the install.
func TestMakeInstallNeedsNoWorkspaceFileOrToleo(t *testing.T) {
	checkout, stubs, tmp := t.TempDir(), t.TempDir(), t.TempDir()
	makefile, err := os.ReadFile(filepath.Join(repoRoot(t), "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(checkout, "Makefile"), makefile, 0o644); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(stubs, "log")
	for name, script := range map[string]string{
		"go":    "echo \"$GOWORK go $*\" >>\"$STUB_LOG\"\ncase \"$*\" in *\" install \"*) exit 3 ;; esac\n: >\"$GOWORK\"\n",
		"toleo": "echo \"toleo $*\" >>\"$STUB_LOG\"\n",
	} {
		if err := os.WriteFile(filepath.Join(stubs, name), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	install := exec.Command("make", "install")
	install.Dir = checkout
	install.Env = append(os.Environ(), "STUB_LOG="+log, "TMPDIR="+tmp,
		"PATH="+stubs+string(os.PathListSeparator)+os.Getenv("PATH"))
	if out, err := install.CombinedOutput(); err == nil {
		t.Errorf("make install hid the failure of go install\n%s", out)
	}

	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(calls)), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], " go work init ") || !strings.Contains(lines[1], " install ") {
		t.Fatalf("make install ran:\n%s", calls)
	}
	for _, dir := range []string{"source/toolkit", "source/agentic-toolkit"} {
		if !strings.Contains(lines[0], filepath.Join(checkout, dir)) {
			t.Errorf("the workspace does not name %s by absolute path: %s", dir, lines[0])
		}
	}
	for _, line := range lines {
		if !strings.HasPrefix(line, tmp+string(filepath.Separator)) {
			t.Errorf("go ran without the temporary workspace: %s", line)
		}
	}
	for dir, want := range map[string]int{checkout: 1, tmp: 0} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != want {
			t.Errorf("make install left files in %s: %v", dir, entries)
		}
	}
}
