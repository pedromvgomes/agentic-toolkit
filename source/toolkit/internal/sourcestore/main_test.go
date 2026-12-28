package sourcestore

import (
	"os"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/gitenv"
)

func TestMain(m *testing.M) {
	gitenv.Unset()
	os.Exit(m.Run())
}
