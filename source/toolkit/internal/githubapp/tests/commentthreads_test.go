package tests

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
)

// threadComment is one comment as the REST API lists it, on the thread that
// comment on opened, or opening one when on is 0.
func threadComment(id, on int64, login, body string) string {
	reply := "null"
	if on != 0 {
		reply = fmt.Sprint(on)
	}
	return strings.Replace(prComment(id, body, login, "NONE"), "{", fmt.Sprintf(`{"in_reply_to_id":%s,"html_url":"https://x/%d",`, reply, id), 1)
}

func commentsPage(comments ...string) exchange {
	return exchange{method: http.MethodGet, path: prCommentsPath, status: 200, body: prComments(comments...)}
}

// A thread is read whole however many comments it holds and wherever they fall, and
// the thread opened first comes first.
func TestACommentThreadIsReadWholeAcrossPages(t *testing.T) {
	first := []string{threadComment(9, 0, "alice", "another thread"), threadComment(1, 0, "agtk-code-review[bot]", "a question")}
	for id := int64(10); len(first) < commentsPerPageForTest; id++ {
		first = append(first, threadComment(id, 1, "someone", "noted"))
	}
	c, net := readClient(t, commentsPage(first...), commentsPage(threadComment(500, 1, "owner", "agtk: defer"), threadComment(501, 77, "x", "on a deleted thread")))
	threads, err := c.ReadCommentThreads(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	net.done()
	if len(threads) != 2 || threads[1].ID != 9 || threads[1].Bot || len(threads[1].Replies) != 0 {
		t.Fatalf("read %+v", threads)
	}
	got := threads[0]
	if got.ID != 1 || got.Body != "a question" || got.Author != "agtk-code-review[bot]" || !got.Bot || len(got.Replies) != commentsPerPageForTest-1 {
		t.Errorf("the first thread is %d of %s with %d replies", got.ID, got.Author, len(got.Replies))
	}
	want := githubapp.ThreadReply{Body: "agtk: defer", AuthorAssociation: "NONE", Author: "owner", URL: "https://x/500", CreatedAt: "2026-01-02T03:500:00Z"}
	if last := got.Replies[len(got.Replies)-1]; !reflect.DeepEqual(last, want) {
		t.Errorf("the last reply is %+v, want %+v", last, want)
	}
}

// No comment is the viewer's, as the App or with a token, so nobody can take one
// for the App's by it.
func TestACommentThreadNamesNoViewer(t *testing.T) {
	page := commentsPage(threadComment(1, 0, "agtk-code-review[bot]", "q"), threadComment(2, 1, "agtk-code-review[bot]", "agtk: stop"))
	app, net := client(t, append(auth(far()), page)...)
	threads, err := app.ReadCommentThreads(context.Background(), 7)
	net.done()
	if err != nil || len(threads) != 1 || len(threads[0].Replies) != 1 || threads[0].Replies[0].ByViewer || !threads[0].Replies[0].Bot {
		t.Errorf("read %+v, %v", threads, err)
	}
}

func TestCommentThreadsNobodyCanReadAreAnError(t *testing.T) {
	c, net := readClient(t, exchange{method: http.MethodGet, path: prCommentsPath, status: 403, body: `{"message":"no"}`})
	if threads, err := c.ReadCommentThreads(context.Background(), 7); err == nil {
		t.Errorf("a refused read gave %+v", threads)
	}
	if threads, err := c.ReadCommentThreads(context.Background(), 0); err == nil {
		t.Errorf("pull request 0 gave %+v", threads)
	}
	net.done()
}

// 1 is the lowest pull request number there is.
func TestPullRequestOneHasCommentThreads(t *testing.T) {
	c, net := readClient(t, exchange{method: http.MethodGet, path: "/repos/acme/widgets/pulls/1/comments", status: 200,
		body: prComments(threadComment(1, 0, "alice", "q"))})
	if threads, err := c.ReadCommentThreads(context.Background(), 1); err != nil || len(threads) != 1 {
		t.Errorf("read %+v, %v", threads, err)
	}
	net.done()
}
