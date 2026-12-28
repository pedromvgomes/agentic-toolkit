package cli

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/gitenv"
)

// TestMain has git's own directory lead PATH: macOS's /usr/bin/git is a launcher
// that costs more than most of the calls made here. It also unsets the ids of
// a session the tests run inside, so no command here registers its model runs
// with a collector of the machine's own.
func TestMain(m *testing.M) {
	for _, name := range []string{"AGTK_SESSION_ID", "CLAUDE_CODE_SESSION_ID"} {
		if err := os.Unsetenv(name); err != nil {
			panic(err)
		}
	}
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
