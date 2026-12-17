package tests

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMakeBuildStampsTheVersionAgtkReports(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := filepath.Join(t.TempDir(), "agtk")
	build := exec.Command("make", "build", "VERSION=v0.0.1", "BIN="+bin)
	build.Dir = repoRoot(t)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("make build: %v\n%s", err, out)
	}

	out, err := exec.Command(bin, "version").CombinedOutput()
	if err != nil {
		t.Fatalf("agtk version: %v\n%s", err, out)
	}
	got := string(out)
	if !strings.Contains(got, "v0.0.1") || strings.Contains(got, "dev") {
		t.Errorf("agtk version did not report the stamped version: %q", got)
	}
}

func TestVersionIsACommandNotAFlag(t *testing.T) {
	if res := runBinary(t, "--version"); res.Code != usageErrorExit {
		t.Errorf("agtk --version exit = %d, want %d\nstderr: %s", res.Code, usageErrorExit, res.Stderr)
	}
}
