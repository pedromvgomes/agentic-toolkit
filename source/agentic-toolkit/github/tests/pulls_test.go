package tests

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"go.pedromvgomes.dev/agentic-toolkit/github"
)

const (
	pullsPath       = "/repos/acme/widgets/pulls"
	pullsPageLength = 25
)

// pullsJSON renders a page of count pull requests numbered from first, each at sha.
func pullsJSON(first, count int, sha string) string {
	items := make([]string, count)
	for i := range items {
		items[i] = fmt.Sprintf(`{"number":%d,"state":"closed","head":{"sha":"%s","repo":null}}`, first+i, sha)
	}
	return "[" + strings.Join(items, ",") + "]"
}

func TestAPullRequestIsReadWithTheRepositoryOfItsHead(t *testing.T) {
	for repo, want := range map[string][2]string{
		`{"full_name":"fork/widgets","owner":{"login":"fork"}}`: {"fork/widgets", "fork"},
		`null`: {"", ""},
	} {
		c, _ := readClient(t, get(pullPath, 200, strings.Replace(pullBody, `"ref": "feature/x"`, `"ref": "feature/x", "repo": `+repo, 1)))
		pr, err := c.ReadPullRequest(context.Background(), 7)
		if err != nil || [2]string{pr.HeadRepo, pr.HeadOwner} != want {
			t.Errorf("head repository %s read as %q of %q, %v", repo, pr.HeadRepo, pr.HeadOwner, err)
		}
	}
}

func TestPullRequestsAtAHeadAreReadInEveryStateAcrossPages(t *testing.T) {
	c, net := readClient(t,
		get(pullsPath, 200, pullsJSON(1, pullsPageLength, strings.Repeat("9", 40))),
		get(pullsPath, 200, pullsJSON(pullsPageLength+1, 2, headSHA)))
	got, err := c.ReadPullRequestsAtHead(context.Background(), "fork", "feat", headSHA)
	if err != nil || !slices.Equal(got, []int{pullsPageLength + 1, pullsPageLength + 2}) {
		t.Errorf("read %v, %v; want the two at the head", got, err)
	}
	net.done()
	for i, req := range net.seen {
		want := fmt.Sprintf("direction=asc&head=fork%%3Afeat&page=%d&per_page=%d&sort=created&state=all", i+1, pullsPageLength)
		if req.URL.RawQuery != want {
			t.Errorf("call %d asked %s, want %s", i+1, req.URL.RawQuery, want)
		}
	}
}

func TestAPullRequestListThatIsNotWholeIsAnError(t *testing.T) {
	var endless []exchange
	for page := range 40 {
		endless = append(endless, get(pullsPath, 200, pullsJSON(page*pullsPageLength+1, pullsPageLength, headSHA)))
	}
	for name, exchanges := range map[string][]exchange{
		"a page fails": {
			get(pullsPath, 200, pullsJSON(1, pullsPageLength, headSHA)),
			get(pullsPath, 502, `{"message":"Bad Gateway"}`),
		},
		"never ends":     endless,
		"no number":      {get(pullsPath, 200, pullsJSON(0, 1, headSHA))},
		"no head commit": {get(pullsPath, 200, pullsJSON(1, 1, ""))},
	} {
		t.Run(name, func(t *testing.T) {
			c, net := readClient(t, exchanges...)
			if got, err := c.ReadPullRequestsAtHead(context.Background(), "fork", "feat", headSHA); err == nil {
				t.Errorf("read %v, want an error", got)
			}
			net.done()
		})
	}
	c, _ := readClient(t, get(pullsPath, 403, `{"message":"Resource not accessible"}`))
	if _, err := c.ReadPullRequestsAtHead(context.Background(), "fork", "feat", headSHA); !errors.Is(err, github.ErrForbidden) {
		t.Errorf("a 403 read as %v", err)
	}
}

func TestPullRequestsAreNotListedForAnIncompleteHead(t *testing.T) {
	for _, head := range [][3]string{{"", "feat", headSHA}, {"fork", "", headSHA}, {"fork", "feat", "main"}} {
		c, net := readClient(t)
		if got, err := c.ReadPullRequestsAtHead(context.Background(), head[0], head[1], head[2]); err == nil {
			t.Errorf("%q read %v, want an error", head, got)
		}
		net.done()
	}
}
