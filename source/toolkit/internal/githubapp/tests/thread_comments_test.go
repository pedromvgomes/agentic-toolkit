package tests

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
)

// threadStates renders one GraphQL page of thread states.
func threadStates(nodes, next string) exchange {
	return query(threadsPage(nodes, next != "", next))
}

var threadCommentsPage = exchange{method: http.MethodGet, path: prCommentsPath, status: 200, body: `[` +
	`{"id":1,"body":"secret one","line":12,"html_url":"https://x/1","user":{"login":"agtk-review[bot]"}},` +
	`{"id":2,"body":"secret two","line":null,"html_url":"https://x/2","user":null},` +
	`{"id":3,"body":"secret three","line":14,"html_url":"https://x/3","user":{"login":"alice"}}]`}

var wantThreadComments = []githubapp.ThreadComments{
	{Path: "a.go", Line: 12, Comments: []githubapp.ThreadComment{
		{ID: 1, Author: "agtk-review[bot]", URL: "https://x/1"}, {ID: 3, Author: "alice", URL: "https://x/3"}}},
	{Path: "b.go", Resolved: true, Outdated: true, Comments: []githubapp.ThreadComment{{ID: 2, URL: "https://x/2"}}},
}

func TestThreadCommentsAreTheSameWhetherOrNotGraphQLAnswers(t *testing.T) {
	const a = `{"path":"a.go","isResolved":false,"isOutdated":false,"comments":{"nodes":[{"databaseId":1},{"databaseId":3}]}}`
	const b = `{"path":"b.go","isResolved":true,"isOutdated":true,"comments":{"nodes":[{"databaseId":2}]}}`
	for name, exchanges := range map[string][]exchange{
		"graphql, over two pages": {threadStates(a, "next"), threadStates(b, ""), threadCommentsPage},
		"graphql refused": {blockedByProxy(), {method: http.MethodGet, path: ccrThreadsPath, status: 200, body: `[` +
			`{"resolved":false,"outdated":false,"path":"a.go","comment_ids":[1,3]},` +
			`{"resolved":true,"outdated":true,"path":"b.go","comment_ids":[2]}]`}, threadCommentsPage},
	} {
		t.Run(name, func(t *testing.T) {
			c, net := readClient(t, exchanges...)
			got, err := c.ReadThreadComments(context.Background(), 7)
			if err != nil {
				t.Fatal(err)
			}
			net.done()
			if !reflect.DeepEqual(got, wantThreadComments) {
				t.Errorf("read %+v, want %+v", got, wantThreadComments)
			}
		})
	}
}

// A comment on no thread that was read is one whose thread may be unresolved.
func TestThreadCommentsThatDoNotAccountForEveryCommentAreRefused(t *testing.T) {
	c, net := readClient(t, threadStates(`{"path":"a.go","comments":{"nodes":[{"databaseId":1}]}}`, ""), threadCommentsPage)
	got, err := c.ReadThreadComments(context.Background(), 7)
	net.done()
	if err == nil || !strings.Contains(err.Error(), "is on no thread") || got != nil {
		t.Errorf("read %+v, err = %v, want a refusal", got, err)
	}
}

// A comment REST does not list has an author nobody read.
func TestAThreadCommentRESTDoesNotListHasNoAuthor(t *testing.T) {
	c, _ := readClient(t, threadStates(`{"path":"a.go","comments":{"nodes":[{"databaseId":9}]}}`, ""),
		exchange{method: http.MethodGet, path: prCommentsPath, status: 200, body: `[]`})
	got, err := c.ReadThreadComments(context.Background(), 7)
	if err != nil || len(got) != 1 || got[0].Comments[0] != (githubapp.ThreadComment{ID: 9}) {
		t.Errorf("read %+v, err = %v", got, err)
	}
}

func TestAnOrdinaryGraphQLRefusalOfThreadStatesIsAnError(t *testing.T) {
	c, net := readClient(t, query(`{"data":null,"errors":[{"type":"FORBIDDEN","message":"Resource not accessible"}]}`))
	_, err := c.ReadThreadComments(context.Background(), 7)
	net.done()
	if err == nil || errors.Is(err, githubapp.ErrGraphQLUnavailable) || !strings.Contains(err.Error(), "Resource not accessible") {
		t.Errorf("err = %v", err)
	}
}

// Pull request numbers start at 1, so 1 is read and 0 never reaches GitHub.
func TestThreadCommentsAreReadFromTheFirstPullRequestOn(t *testing.T) {
	c, net := readClient(t, threadStates("", ""), get("/repos/acme/widgets/pulls/1/comments", 200, `[]`))
	if got, err := c.ReadThreadComments(context.Background(), 1); err != nil || len(got) != 0 {
		t.Errorf("pull request 1: %+v, err = %v", got, err)
	}
	net.done()
	if _, err := c.ReadThreadComments(context.Background(), 0); err == nil || !strings.Contains(err.Error(), "not a pull request number") {
		t.Errorf("pull request 0: err = %v", err)
	}
}

// Threads that never end are refused after exactly the page bound.
func TestThreadStatesThatNeverEndAreRefused(t *testing.T) {
	var pages []exchange
	for range 40 {
		pages = append(pages, threadStates("", "more"))
	}
	c, net := readClient(t, pages...)
	_, err := c.ReadThreadComments(context.Background(), 7)
	net.done()
	if err == nil || !strings.Contains(err.Error(), "did not end after 40 pages") {
		t.Errorf("err = %v", err)
	}
}

// The second page is asked for by the first one's cursor, and a page that
// promises more but names no cursor ends the read.
func TestThreadStatesFollowTheCursor(t *testing.T) {
	c, net := readClient(t, threadStates("", "next"), query(threadsPage("", true, "")), get(prCommentsPath, 200, `[]`))
	if _, err := c.ReadThreadComments(context.Background(), 7); err != nil {
		t.Fatal(err)
	}
	net.done()
	if strings.Contains(net.bodies[0], `"cursor":`) || !strings.Contains(net.bodies[1], `"cursor":"next"`) {
		t.Errorf("the pages were asked for with %q", net.bodies)
	}
}

func TestThreadCommentsOfAPullRequestGitHubDoesNotReportAreAnError(t *testing.T) {
	for _, body := range []string{`{"data":{"repository":null}}`, `{"data":{"repository":{"pullRequest":null}}}`} {
		c, _ := readClient(t, query(body))
		if _, err := c.ReadThreadComments(context.Background(), 7); err == nil || !strings.Contains(err.Error(), "no pull request 7") {
			t.Errorf("%s: err = %v", body, err)
		}
	}
}

// Without the comments' own list nobody's authorship is known.
func TestThreadCommentsWhoseAuthorsCannotBeReadAreAnError(t *testing.T) {
	c, net := readClient(t, threadStates("", ""), get(prCommentsPath, 502, `{"message":"Bad Gateway"}`))
	got, err := c.ReadThreadComments(context.Background(), 7)
	net.done()
	if err == nil || !strings.Contains(err.Error(), "502") || got != nil {
		t.Errorf("read %+v, err = %v", got, err)
	}
}
