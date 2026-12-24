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
	hasNext := "false"
	if next != "" {
		hasNext = "true"
	}
	return query(`{"data":{"repository":{"pullRequest":{"reviewThreads":{"pageInfo":{"hasNextPage":` + hasNext +
		`,"endCursor":"` + next + `"},"nodes":[` + nodes + `]}}}}}`)
}

var threadCommentsPage = exchange{method: http.MethodGet, path: prCommentsPath, status: 200, body: `[` +
	`{"id":1,"body":"secret one","line":12,"html_url":"https://x/1","user":{"login":"agtk-review[bot]"}},` +
	`{"id":2,"body":"secret two","line":null,"html_url":"https://x/2","user":null},` +
	`{"id":3,"body":"secret three","line":12,"html_url":"https://x/3","user":{"login":"alice"}}]`}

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
