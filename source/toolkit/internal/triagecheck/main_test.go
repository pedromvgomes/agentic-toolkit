package triagecheck

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/gitenv"
)

// TestMain has git's own directory lead PATH: macOS's /usr/bin/git is a launcher
// that costs more than most of the calls made here.
func TestMain(m *testing.M) {
	gitenv.Unset()
	execPath, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		panic(err)
	}
	if err := os.Setenv("PATH", strings.TrimSpace(string(execPath))+string(os.PathListSeparator)+os.Getenv("PATH")); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}
