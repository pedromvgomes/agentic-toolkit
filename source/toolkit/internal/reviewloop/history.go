package reviewloop

import (
	"fmt"

	"github.com/pedromvgomes/agentic-toolkit/internal/loopstate"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewgit"
)

// gitHistory answers the library's History from git, for a phase that stands at the
// commit head names.
type gitHistory struct {
	git  reviewgit.Repo
	head func() (string, error)
}

func (h gitHistory) Head() (string, error) { return h.head() }

func (h gitHistory) IsAncestor(a, b string) (bool, error) { return h.git.InHistory(a, b) }

func (h gitHistory) CommitsBetween(before, after string) ([]string, error) {
	return h.git.CommitsBetween(before, after)
}

func (h gitHistory) ResolveCommit(ref string) (string, error) { return h.git.CommitOf(ref) }

func (h gitHistory) PullRequestHead(number int) (string, error) {
	return h.git.RemoteRef(loopstate.Remote, fmt.Sprintf("refs/pull/%d/head", number))
}
