package triagecheck

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"time"
)

// ghTimeout bounds each gh call, so a hung network read refuses the step
// rather than holding the loop.
const ghTimeout = 60 * time.Second

// git runs git in the repository and returns its output, trimmed. A git that
// fails refuses the command, naming the call and git's own complaint.
func (c *checker) git(args ...string) (string, error) {
	cmd := exec.Command("git", args...) // #nosec G204 -- every call site passes a fixed git subcommand; refs and paths are its arguments, never a program to run
	cmd.Dir = c.Dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return "", refuse("git %s: %v", strings.Join(args, " "), err)
		}
		return "", refuse("git %s: %s", strings.Join(args, " "), strings.TrimSpace(stderr.String())) // [lydite:exclude_from_mutation][callers read the output only when err is nil]
	}
	return strings.TrimSpace(stdout.String()), nil
}

// gitQuiet runs git and returns its output, trimmed, whether or not it
// succeeded.
func (c *checker) gitQuiet(args ...string) string {
	cmd := exec.Command("git", args...) // #nosec G204 -- every call site passes a fixed git subcommand; refs and paths are its arguments, never a program to run
	cmd.Dir = c.Dir
	out, _ := cmd.Output()
	return strings.TrimSpace(string(out))
}

func (c *checker) head() (string, error) {
	return c.git("rev-parse", "HEAD")
}

// worktree returns the tracked changes, as status lines, and the untracked
// files, sorted.
func (c *checker) worktree() ([]string, []string, error) {
	out, err := c.git("status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return nil, nil, err
	}
	changed, untracked := []string{}, []string{}
	for _, line := range splitLines(out) {
		if strings.HasPrefix(line, "??") {
			untracked = append(untracked, line[min(3, len(line)):])
		} else {
			changed = append(changed, line)
		}
	}
	sort.Strings(untracked)
	return changed, untracked, nil
}

func (c *checker) isAncestor(a, b string) bool {
	cmd := exec.Command("git", "merge-base", "--is-ancestor", a, b) // #nosec G204 -- a and b are commits read from git or the ledger, passed as arguments to a fixed subcommand
	cmd.Dir = c.Dir
	return cmd.Run() == nil
}

func (c *checker) commitsBetween(before, after string) ([]string, error) {
	out, err := c.git("rev-list", "--reverse", before+".."+after)
	if err != nil {
		return nil, err
	}
	return strings.Fields(out), nil
}

func (c *checker) touched(commit string) (map[string]bool, error) {
	out, err := c.git("diff-tree", "--no-commit-id", "--name-only", "-r", "--root", commit)
	if err != nil {
		return nil, err
	}
	files := map[string]bool{}
	for _, line := range splitLines(out) {
		files[line] = true
	}
	return files, nil
}

// resolveCommit is the full sha of the commit ref names, or "" when it names
// none.
func (c *checker) resolveCommit(ref string) string {
	return c.gitQuiet("rev-parse", "--verify", "--quiet", ref+"^{commit}")
}

// fileAtHead is what path holds at HEAD, and false when HEAD has no such
// file.
func (c *checker) fileAtHead(path string) ([]byte, bool) {
	cmd := exec.Command("git", "show", "HEAD:"+path) // #nosec G204 -- the HEAD: prefix makes the cited path an object name, so it cannot be read as an option
	cmd.Dir = c.Dir
	out, err := cmd.Output()
	return out, err == nil
}

// countLines is how many lines body holds, a last line with no line break
// included.
func countLines(body []byte) int64 {
	n := int64(bytes.Count(body, []byte("\n")))
	if len(body) > 0 && !bytes.HasSuffix(body, []byte("\n")) {
		n++
	}
	return n
}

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
	if lines := splitLines(text); len(lines) > 0 {
		return lines[0]
	}
	return fmt.Sprintf("gh exited %d", code)
}
