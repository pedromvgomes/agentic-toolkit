package tests

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.pedromvgomes.dev/agentic-toolkit/github"
	"go.pedromvgomes.dev/agentic-toolkit/prwait"
)

// threadsFromGitHub answers the threads through the real client and the rest from the fake.
type threadsFromGitHub struct {
	*fakeReader
	client *github.ReadClient
}

func (r threadsFromGitHub) ReadReviewThreads(ctx context.Context, n int) ([]github.ReviewThread, error) {
	return r.client.ReadReviewThreads(ctx, n)
}

func TestAPersonsReplyBetweenTwoLyditeCommentsKeepsTheThreadUnresolved(t *testing.T) {
	const bot, person = `{"author":{"login":"lydite","__typename":"Bot"}}`, `{"author":{"login":"alice","__typename":"User"}}`
	for _, tc := range []struct {
		authors []string
		want    []string
	}{
		{[]string{bot, person, bot}, []string{"calc.go"}},
		{[]string{bot, bot, bot}, []string{}},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data":{"repository":{"pullRequest":{"reviewThreads":{"pageInfo":{"hasNextPage":false},"nodes":[{"path":"calc.go","isResolved":false,"isOutdated":false,` +
				`"comments":{"nodes":[{"fullDatabaseId":"1","body":"finding","viewerDidAuthor":false,` + tc.authors[0][1:] + `]},` +
				`"latest":{"nodes":[` + tc.authors[len(tc.authors)-1] + `]},` +
				`"authors":{"pageInfo":{"hasNextPage":false},"nodes":[` + strings.Join(tc.authors, ",") + `]}}]}}}}}`))
		}))
		defer srv.Close()
		reader := threadsFromGitHub{
			fakeReader: &fakeReader{states: []state{{pr: open(headA), runs: []github.CheckRun{run("build", "completed", "success"), run("lydite", "completed", "success")}}}},
			client:     github.NewReadClient("o/r", github.StaticToken("t"), github.WithBaseURL(srv.URL)),
		}
		got, err := prwait.ReadHead(context.Background(), reader, 7, "")
		if err != nil {
			t.Fatal(err)
		}
		expect(t, "unresolved", paths(got.UnresolvedThreads), tc.want)
	}
}
