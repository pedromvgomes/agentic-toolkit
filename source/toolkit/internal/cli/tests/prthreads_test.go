package tests

import (
	"net/http"
	"strings"
	"testing"
)

// threadsBehindProxy answers o/r#7's threads on a network that refuses GraphQL.
func threadsBehindProxy(r *http.Request) (int, string) {
	switch r.Method + " " + r.URL.Path {
	case "POST /graphql":
		return 403, `{"message":"GitHub GraphQL is not available from Claude Code sessions"}`
	case "GET /repos/o/r/pulls/7/ccr/review_threads":
		return 200, `[{"resolved":false,"outdated":true,"path":"a.go\nINJECTED","comment_ids":[11]}]`
	case "GET /repos/o/r/pulls/7/comments":
		return 200, `[{"id":11,"body":"the comment's text","line":3,"html_url":"https://github.com/o/r/pull/7#r11","user":{"login":"mallory"}}]`
	}
	return 404, `{"message":"Not Found"}`
}

func TestPRThreadsNamesAuthorsAndNeverPrintsACommentsText(t *testing.T) {
	withToken(t)
	fake := useGitHub(t, threadsBehindProxy)
	for _, args := range [][]string{{"pr", "threads", "o/r#7"}, {"pr", "threads", "o/r#7", "--json"}} {
		code, stdout, stderr := runBacklog(t, args...)
		if code != 0 {
			t.Fatalf("%v: exit %d, stderr:\n%s", args, code, stderr)
		}
		for _, want := range []string{"mallory", "11", "https://github.com/o/r/pull/7#r11"} {
			if !strings.Contains(stdout, want) {
				t.Errorf("%v lacks %q:\n%s", args, want, stdout)
			}
		}
		if strings.Contains(stdout+stderr, "the comment's text") {
			t.Errorf("%v printed a comment's text:\n%s", args, stdout)
		}
		if strings.Contains(stdout, "\nINJECTED") {
			t.Errorf("%v let a path start a line of its own:\n%s", args, stdout)
		}
	}
	for _, request := range fake.requests {
		if !strings.HasPrefix(request, "GET ") && request != "POST /graphql" {
			t.Errorf("pr threads made %s, which is not a read", request)
		}
	}
}

func TestPRThreadsThatCannotBeReadExitsNonZeroWithNothingOnStdout(t *testing.T) {
	withToken(t)
	useGitHub(t, func(*http.Request) (int, string) { return 502, `{"message":"Bad Gateway"}` })
	if code, stdout, stderr := runBacklog(t, "pr", "threads", "o/r#7", "--json"); code != 1 || stdout != "" || !strings.Contains(stderr, "o/r#7") {
		t.Errorf("exit %d, stdout %q, stderr:\n%s", code, stdout, stderr)
	}
}
