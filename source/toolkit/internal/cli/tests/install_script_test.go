package tests

import (
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"go.vipengele.org/update/installscript"

	"github.com/pedromvgomes/agentic-toolkit/internal/selfupdate"
)

// updateInstallScript rewrites the committed install.sh with the rendering, as
// `go -C source/toolkit test ./internal/cli/tests -run InstallScript -update-install-script`.
var updateInstallScript = flag.Bool("update-install-script", false, "rewrite install.sh with what installscript renders")

func installScriptPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(repoRoot(t), "install.sh")
}

// renderedInstallScript is the script installscript renders from the Config `agtk update` runs
// on, so the installer and the updater trust the same key and name the same asset.
func renderedInstallScript(t *testing.T) string {
	t.Helper()
	out, err := installscript.Render(selfupdate.Config("v0.0.0"))
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestInstallScriptIsWhatInstallscriptRenders(t *testing.T) {
	want := renderedInstallScript(t)
	path := installScriptPath(t)
	if *updateInstallScript {
		if err := os.WriteFile(path, []byte(want), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Error("install.sh differs from what installscript renders; regenerate it with " +
			"`go -C source/toolkit test ./internal/cli/tests -run InstallScript -update-install-script`")
	}
}

func TestInstallScriptIsExecutable(t *testing.T) {
	info, err := os.Stat(installScriptPath(t))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Errorf("install.sh has mode %v, not executable", info.Mode().Perm())
	}
}

// The script must work against releases that predate the `version` command, so it never runs
// the installed binary with it.
func TestInstallScriptNeverRunsTheBinaryVersion(t *testing.T) {
	got, err := os.ReadFile(installScriptPath(t))
	if err != nil {
		t.Fatal(err)
	}
	runsVersion := regexp.MustCompile(`"\s+version\b`)
	for i, line := range strings.Split(string(got), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		if runsVersion.MatchString(line) {
			t.Errorf("install.sh:%d runs the binary's version command: %s", i+1, line)
		}
	}
}
