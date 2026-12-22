package tests

import (
	"context"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
)

func TestAReplyCarriesWhoWroteItWhenAndWhere(t *testing.T) {
	page := threadsPage(repliedThreadNode("a.go", true,
		`{"body":"q","viewerDidAuthor":true,"authorAssociation":"NONE","author":{"login":"agtk-code-review","__typename":"Bot"}},`+
			`{"body":"agtk: defer","viewerDidAuthor":true,"authorAssociation":"OWNER","url":"https://x/1","createdAt":"2026-01-02T03:04:05Z","author":{"login":"owner","__typename":"User"}},`+
			`{"body":"gone","viewerDidAuthor":false,"authorAssociation":"NONE","author":null}`, false), false, "")
	c, net := readClient(t, query(page))
	threads, err := c.ReadAnsweredThreads(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	net.done()
	got := threads[0]
	want := githubapp.ThreadReply{Body: "agtk: defer", AuthorAssociation: "OWNER", Author: "owner", URL: "https://x/1", CreatedAt: "2026-01-02T03:04:05Z"}
	if got.ByViewer || got.RootAuthor != "agtk-code-review" || !got.RootBot || len(got.Replies) != 2 || got.Replies[0] != want || got.Replies[1].Author != "" {
		t.Errorf("read %+v", got)
	}
}

func TestOnlyWriteAccessIsWriteAccess(t *testing.T) {
	for p, want := range map[githubapp.Permission]bool{
		{Permission: "admin"}: true, {Permission: "write", RoleName: "maintain"}: true, {Permission: "write", RoleName: "triage"}: false,
		{Permission: "read"}: false, {Permission: "none"}: false, {}: false,
	} {
		if p.CanWrite() != want {
			t.Errorf("%+v can write: %v", p, !want)
		}
	}
}
