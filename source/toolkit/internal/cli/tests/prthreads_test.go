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

func TestPRThreadsTextNamesEachThreadsStateAndLine(t *testing.T) {
	withToken(t)
	useGitHub(t, func(r *http.Request) (int, string) {
		switch r.URL.Path {
		case "/graphql":
			return 403, `{"message":"GitHub GraphQL is not available from Claude Code sessions"}`
		case "/repos/o/r/pulls/7/ccr/review_threads":
			return 200, `[{"path":"a.go","comment_ids":[11]},{"resolved":true,"outdated":true,"path":"b.go","comment_ids":[12]}]`
		}
		return 200, `[{"id":11,"line":3,"html_url":"https://x/11","user":{"login":"alice"}},{"id":12,"html_url":"https://x/12","user":null}]`
	})
	code, stdout, stderr := runBacklog(t, "pr", "threads", "o/r#7")
	want := `"a.go" line 3: unresolved
  11 by "alice" "https://x/11"
"b.go" line 0: resolved, outdated
  12 by "" "https://x/12"
`
	if code != 0 || stdout != want {
		t.Errorf("exit %d, stderr %q, stdout:\n%s\nwant:\n%s", code, stderr, stdout, want)
	}
}

func TestPRThreadsRefusesAReferenceThatNamesNoPullRequest(t *testing.T) {
	withToken(t)
	fake := useGitHub(t, threadsBehindProxy)
	if code, stdout, stderr := runBacklog(t, "pr", "threads", "o/r"); code == 0 || stdout != "" || !strings.Contains(stderr, "o/r") {
		t.Errorf("exit %d, stdout %q, stderr:\n%s", code, stdout, stderr)
	}
	if len(fake.requests) != 0 {
		t.Errorf("a reference naming no pull request still reached GitHub: %v", fake.requests)
	}
}

func TestPRThreadsWithoutATokenNamesEverySource(t *testing.T) {
	isolatedConfig(t)
	useGitHub(t, threadsBehindProxy)
	code, _, stderr := runBacklog(t, "pr", "threads", "o/r#7")
	if code == 0 {
		t.Fatal("pr threads ran without a token")
	}
	for _, want := range []string{"GH_TOKEN", "GITHUB_TOKEN", "gh auth login"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("the refusal does not name %q:\n%s", want, stderr)
		}
	}
}
