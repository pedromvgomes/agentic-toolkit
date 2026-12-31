package tests

import (
	"context"
	"net/http"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
)

func TestAReplyCarriesWhoWroteItWhenAndWhere(t *testing.T) {
	page := threadsPage(repliedThreadNode("a.go", true,
		`{"body":"q","viewerDidAuthor":true,"authorAssociation":"NONE","author":{"login":"agtk-code-review","__typename":"Bot"}},`+
			`{"body":"agtk: defer","viewerDidAuthor":true,"authorAssociation":"OWNER","url":"https://x/1","createdAt":"2026-01-02T03:04:05Z","author":{"login":"owner","__typename":"User"}},`+
			`{"body":"gone","viewerDidAuthor":false,"authorAssociation":"NONE","author":null}`, false), false, "")
	c, net := client(t, append(auth(far()), query(page))...)
	threads, err := c.ReadAnsweredThreads(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	net.done()
	got := threads[0]
	want := githubapp.ThreadReply{Body: "agtk: defer", AuthorAssociation: "OWNER", Author: "owner", URL: "https://x/1", ByViewer: true, CreatedAt: "2026-01-02T03:04:05Z"}
	if !got.ByViewer || got.RootAuthor != "agtk-code-review" || !got.RootBot || len(got.Replies) != 2 || got.Replies[0] != want || got.Replies[1].Author != "" {
		t.Errorf("read %+v", got)
	}
}

func TestOnlyWriteAccessIsWriteAccess(t *testing.T) {
	for p, want := range map[githubapp.Permission]bool{
		{Permission: "admin"}: true, {Permission: "write", RoleName: "maintain"}: true, {Permission: "write", RoleName: "triage"}: false,
		{Permission: "write", RoleName: "none"}: false, {Permission: "read", RoleName: "admin"}: false,
		{Permission: "admin", RoleName: "read"}: false, {Permission: "read"}: false, {Permission: "none"}: false, {}: false,
	} {
		if p.CanWrite() != want {
			t.Errorf("%+v can write: %v", p, !want)
		}
	}
}

// A fork's branch is named by its author, and a fork since deleted names no
// repository at all.
func TestAPullRequestSaysWhetherItsBranchIsAForks(t *testing.T) {
	for head, want := range map[string]bool{`{"full_name":"acme/widgets"}`: false, `{"full_name":"mallory/widgets"}`: true, `null`: true} {
		c, net := readClient(t, exchange{method: http.MethodGet, path: "/repos/acme/widgets/pulls/7", status: 200,
			body: `{"number":7,"state":"open","base":{"sha":"b","ref":"main","repo":{"full_name":"acme/widgets"}},"head":{"sha":"h","ref":"feature/x","repo":` + head + `}}`})
		pr, err := c.ReadPullRequest(context.Background(), 7)
		if err != nil {
			t.Fatal(err)
		}
		net.done()
		if pr.Fork != want {
			t.Errorf("a head repository of %s reads as a fork: %v", head, pr.Fork)
		}
	}
}
