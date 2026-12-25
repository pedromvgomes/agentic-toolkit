package tests

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
)

const loopFilePath = "/repos/acme/widgets/contents/loops/feat/a b#1?%/corre\u00e7\u00e3o/pr.json"

func readLoopFile(c *githubapp.ReadClient) ([]byte, error) {
	return c.ReadFile(context.Background(), "state/\u00e7&x", "loops/feat/a b#1?%/corre\u00e7\u00e3o/pr.json")
}

// The file is larger than any JSON answer that is read, and arrives whole.
func TestAFileIsReadWholeFromTheNamedBranch(t *testing.T) {
	content := strings.Repeat("0123456789abcdef", 1<<17)
	c, net := readClient(t, get(loopFilePath, 200, content))
	data, err := readLoopFile(c)
	if err != nil {
		t.Fatal(err)
	}
	net.done()
	if string(data) != content {
		t.Errorf("read %d bytes, want %d", len(data), len(content))
	}
	sent := net.seen[0]
	const want = "/repos/acme/widgets/contents/loops/feat/a%20b%231%3F%25/corre%C3%A7%C3%A3o/pr.json?ref=state%2F%C3%A7%26x"
	if got := sent.URL.RequestURI(); got != want {
		t.Errorf("asked for %s, want %s", got, want)
	}
	if got := sent.Header.Get("Accept"); got != "application/vnd.github.raw+json" {
		t.Errorf("asked for %q, not the file's own bytes", got)
	}
	if got := sent.Header.Get("Authorization"); got != "Bearer ghp_scripted" {
		t.Errorf("read with %q, not the caller's token", got)
	}
}

func TestOnlyAMissingFileReadsAsNotFound(t *testing.T) {
	for status, missing := range map[int]bool{404: true, 403: false, 500: false} {
		c, _ := readClient(t, get(loopFilePath, status, `{"message":"no"}`))
		data, err := readLoopFile(c)
		if err == nil || data != nil || errors.Is(err, githubapp.ErrNotFound) != missing {
			t.Errorf("a %d gave %q, %v", status, data, err)
		}
	}
}
