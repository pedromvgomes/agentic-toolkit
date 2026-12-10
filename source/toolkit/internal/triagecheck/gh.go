package triagecheck

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewgit"
)

// ghTimeout bounds each gh call, so a hung network read refuses the step
// rather than holding the loop.
const ghTimeout = 60 * time.Second

// ghResult is what one gh call printed and the status it exited with.
type ghResult struct {
	stdout, stderr string
	code           int
}

// gh runs gh in the repository. It returns what gh printed and its exit
// status, or an error when gh could not be run or did not answer in time.
func (c *checker) gh(args ...string) (ghResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), ghTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", args...) // #nosec G204 -- every call site passes a fixed gh api endpoint built from a parsed owner/repo and issue number
	cmd.Dir = c.Dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return ghResult{}, fmt.Errorf("gh %s timed out after %s", strings.Join(args, " "), ghTimeout)
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return ghResult{}, err
	}
	return ghResult{stdout: stdout.String(), stderr: stderr.String(), code: cmd.ProcessState.ExitCode()}, nil
}

// complaint is the first line of gh's complaint: its stderr, or its stdout
// when stderr is empty, or its exit status when it said nothing.
func (r ghResult) complaint() string {
	return firstLine(r.stdout, r.stderr, r.code)
}

// firstLine is the first line of gh's complaint: its stderr, or its stdout
// when stderr is empty, or its exit status when it said nothing.
func firstLine(stdout, stderr string, code int) string {
	text := strings.TrimSpace(stderr)
	if text == "" {
		text = strings.TrimSpace(stdout)
	}
	if lines := reviewgit.SplitLines(text); len(lines) > 0 {
		return lines[0]
	}
	return fmt.Sprintf("gh exited %d", code)
}
