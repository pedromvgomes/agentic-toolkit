package tests

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"go.pedromvgomes.dev/agentic-toolkit/github"
)

const graphqlPath = "/graphql"

// query answers one GraphQL call with a 200 carrying data.
func query(body string) exchange {
	return exchange{method: http.MethodPost, path: graphqlPath, status: 200, body: body}
}

// threadsPage renders one page of the reviewThreads connection.
func threadsPage(nodes string, hasNext bool, cursor string) string {
	return `{"data":{"repository":{"pullRequest":{"reviewThreads":{` +
		`"pageInfo":{"hasNextPage":` + boolText(hasNext) + `,"endCursor":"` + cursor + `"},` +
		`"nodes":[` + nodes + `]}}}}}`
}

func boolText(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// threadNode renders one thread as GraphQL reports it, with no latest
// comment read.
func threadNode(path string, resolved, outdated, byViewer bool, body string) string {
	return threadNodeLatest(path, resolved, outdated, byViewer, body, "")
}

// threadNodeLatest renders one thread whose latest comment's author is
// latestAuthor: raw JSON, `{"login":"x"}` or `null`, and no latest comment
// at all when empty. The root carries no author field.
func threadNodeLatest(path string, resolved, outdated, byViewer bool, body, latestAuthor string) string {
	return threadNodeAuthors(path, resolved, outdated, byViewer, body, "", latestAuthor)
}

// threadNodeAuthors renders one thread whose root comment's author is
// rootAuthor and whose latest comment's author is latestAuthor, each raw
// JSON, `{"login":"x"}` or `null`. An empty rootAuthor leaves the root's
// author field out; an empty latestAuthor reads no latest comment.
func threadNodeAuthors(path string, resolved, outdated, byViewer bool, body, rootAuthor, latestAuthor string) string {
	encoded, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	root := ""
	if rootAuthor != "" {
		root = `,"author":` + rootAuthor
	}
	latest := `[]`
	if latestAuthor != "" {
		latest = `[{"author":` + latestAuthor + `}]`
	}
	return `{"path":"` + path + `","isResolved":` + boolText(resolved) +
		`,"isOutdated":` + boolText(outdated) +
		`,"comments":{"nodes":[{"fullDatabaseId":"4932852754","body":` + string(encoded) + `,"viewerDidAuthor":` + boolText(byViewer) + root + `}]}` +
		`,"latest":{"nodes":` + latest + `}}`
}

// Resolution and staleness are the two states REST cannot report — the
// comments endpoint answers `position: null` for a comment whose code moved
// and says nothing at all about resolution — and they oblige opposite things.
func TestAThreadCarriesItsResolutionAndItsStaleness(t *testing.T) {
	c, net := client(t, query(threadsPage(
		threadNodeLatest("a.go", false, false, true, "open by the app", `{"login":"agtk-code-review[bot]"}`)+","+
			threadNodeLatest("b.go", true, false, false, "resolved by a person", `{"login":"someone"}`)+","+
			threadNodeLatest("c.go", false, true, true, "outdated", `{"login":"agtk-code-review[bot]"}`),
		false, "")))

	threads, err := c.ReadReviewThreads(context.Background(), 7)
	if err != nil {
		t.Fatalf("read the threads: %v", err)
	}
	net.done()

	want := []github.ReviewThread{
		{ID: 4932852754, Path: "a.go", Body: "open by the app", ByViewer: true, LastAuthor: "agtk-code-review[bot]"},
		{ID: 4932852754, Path: "b.go", Resolved: true, Body: "resolved by a person", LastAuthor: "someone"},
		{ID: 4932852754, Path: "c.go", Outdated: true, Body: "outdated", ByViewer: true, LastAuthor: "agtk-code-review[bot]"},
	}
	if len(threads) != len(want) {
		t.Fatalf("read %d threads, want %d: %+v", len(threads), len(want), threads)
	}
	for i, w := range want {
		if threads[i] != w {
			t.Errorf("thread %d is %+v, want %+v", i, threads[i], w)
		}
	}
}

// The latest comment's author is who spoke last on the thread: a reply's
// author once somebody has replied, and nobody when that account is deleted.
// It is read apart from the root, whose author ByViewer stays about.
func TestAThreadCarriesItsLatestCommentsAuthor(t *testing.T) {
	c, net := client(t, query(threadsPage(
		threadNodeLatest("a.go", false, false, true, "opened by the app", `{"login":"author"}`)+","+
			threadNodeLatest("b.go", false, false, false, "opened by somebody", `null`)+","+
			threadNode("c.go", false, false, false, "no latest comment read"),
		false, "")))

	threads, err := c.ReadReviewThreads(context.Background(), 7)
	if err != nil {
		t.Fatalf("read the threads: %v", err)
	}
	net.done()
	if len(threads) != 3 {
		t.Fatalf("read %d threads, want 3: %+v", len(threads), threads)
	}
	if threads[0].LastAuthor != "author" || !threads[0].ByViewer {
		t.Errorf("a reply by another account changed the root's authorship or went unread: %+v", threads[0])
	}
	if threads[1].LastAuthor != "" || threads[2].LastAuthor != "" {
		t.Errorf("a deleted or missing latest author read as a login: %q, %q", threads[1].LastAuthor, threads[2].LastAuthor)
	}
	sent := net.bodies[len(net.bodies)-1]
	if !regexp.MustCompile(`latest:\s*comments\(last:1\)\{nodes\{author\{login __typename\}\}\}`).MatchString(sent) {
		t.Errorf("the query does not ask for the latest comment's author: %s", sent)
	}
}

// The root comment's author is who opened the thread, read apart from who
// spoke last, and nobody when that account is deleted.
func TestAThreadCarriesItsRootCommentsAuthor(t *testing.T) {
	c, net := client(t, query(threadsPage(
		threadNodeAuthors("a.go", false, false, false, "a surviving mutant", `{"login":"lydite[bot]","__typename":"Bot"}`, `{"login":"alice","__typename":"User"}`)+","+
			threadNodeAuthors("b.go", false, false, false, "opened by a deleted account", `null`, `{"login":"lydite","__typename":"Bot"}`),
		false, "")))

	threads, err := c.ReadReviewThreads(context.Background(), 7)
	if err != nil {
		t.Fatalf("read the threads: %v", err)
	}
	net.done()
	if len(threads) != 2 {
		t.Fatalf("read %d threads, want 2: %+v", len(threads), threads)
	}
	if threads[0].ID != 4932852754 {
		t.Errorf("the thread's id read back as %d", threads[0].ID)
	}
	if threads[0].RootAuthor != "lydite[bot]" || threads[0].LastAuthor != "alice" {
		t.Errorf("the root and latest authors were not read apart: %+v", threads[0])
	}
	if !threads[0].RootBot || threads[1].RootBot {
		t.Errorf("the App's account is not told from any other: %+v", threads)
	}
	if threads[0].LastBot || !threads[1].LastBot {
		t.Errorf("the latest author's account type went unread: %+v", threads)
	}
	if threads[1].RootAuthor != "" {
		t.Errorf("a deleted root author read as a login: %q", threads[1].RootAuthor)
	}
	sent := net.bodies[len(net.bodies)-1]
	if !regexp.MustCompile(`comments\(first:1\)\{nodes\{fullDatabaseId body viewerDidAuthor author\{login __typename\}\}\}`).MatchString(sent) {
		t.Errorf("the query does not ask for the root comment's author: %s", sent)
	}
}

// A thread is one account's only when every comment was read and each names
// the root's author, login and account type both.
func TestAThreadIsOneAuthorsOnlyWhenEveryCommentIsReadAsTheirs(t *testing.T) {
	const bot, user, alice = `{"login":"lydite","__typename":"Bot"}`, `{"login":"lydite","__typename":"User"}`, `{"login":"alice","__typename":"User"}`
	for name, tc := range map[string]struct {
		root    string
		authors []string
		more    bool
		want    bool
	}{
		"only the root":               {root: bot, authors: []string{bot}, want: true},
		"every comment the root's":    {root: alice, authors: []string{alice, alice}, want: true},
		"another account between":     {root: bot, authors: []string{bot, alice, bot}},
		"a user holding the App slug": {root: bot, authors: []string{bot, user, bot}},
		"a deleted account between":   {root: bot, authors: []string{bot, `null`, bot}},
		"a deleted root":              {root: `null`, authors: []string{`null`}},
		"more comments than read":     {root: bot, authors: []string{bot, bot}, more: true},
		"no authors read":             {root: bot},
	} {
		t.Run(name, func(t *testing.T) {
			var nodes []string
			for _, author := range tc.authors {
				nodes = append(nodes, `{"author":`+author+`}`)
			}
			node := strings.TrimSuffix(threadNodeAuthors("a.go", false, false, false, "x", tc.root, tc.root), "}") +
				`,"authors":{"pageInfo":{"hasNextPage":` + boolText(tc.more) + `},"nodes":[` + strings.Join(nodes, ",") + `]}}`
			c, net := client(t, query(threadsPage(node, false, "")))
			threads, err := c.ReadReviewThreads(context.Background(), 7)
			if err != nil {
				t.Fatal(err)
			}
			net.done()
			if len(threads) != 1 || threads[0].SoleAuthor != tc.want {
				t.Errorf("read %+v, want SoleAuthor %v", threads, tc.want)
			}
			sent := net.bodies[len(net.bodies)-1]
			if !regexp.MustCompile(`authors:\s*comments\(first:\d+\)\{pageInfo\{hasNextPage\} nodes\{author\{login __typename\}\}\}`).MatchString(sent) {
				t.Errorf("the query does not ask who wrote every comment: %s", sent)
			}
		})
	}
}

// A GraphQL refusal arrives inside a 200. Read by status alone it is a
// successful query that found nothing — which for the read that decides what a
// review withholds is the difference between "already on the pull request" and
// "post it again".
func TestAGraphQLRefusalInsideA200IsAFailure(t *testing.T) {
	c, net := client(t, query(
		`{"data":null,"errors":[{"type":"FORBIDDEN","message":"Resource not accessible by integration"}]}`))

	threads, err := c.ReadReviewThreads(context.Background(), 7)
	net.done()
	if err == nil {
		t.Fatalf("a 200 carrying errors was read as an answer: %+v", threads)
	}
	var gqlErr *github.GraphQLError
	if !errors.As(err, &gqlErr) {
		t.Fatalf("the refusal is not a GraphQLError: %T %v", err, err)
	}
	if !strings.Contains(err.Error(), "FORBIDDEN") || !strings.Contains(err.Error(), "review threads") {
		t.Errorf("the refusal does not say what was refused: %v", err)
	}
}

// Partial data beside an errors array is still a refusal. Taking the data
// would return a thread list that is short by however much the error cost,
// and a short thread list is a finding posted a second time.
func TestPartialDataBesideAnErrorIsStillARefusal(t *testing.T) {
	c, net := client(t, query(
		`{"data":{"repository":{"pullRequest":{"reviewThreads":{"pageInfo":{"hasNextPage":false,"endCursor":""},"nodes":[]}}}},`+
			`"errors":[{"message":"Something went wrong"}]}`))

	if _, err := c.ReadReviewThreads(context.Background(), 7); err == nil {
		t.Error("an errors array beside data was read as an answer")
	}
	net.done()
}

// A 200 whose data is null carries no answer, and an empty thread list read
// out of it would report a pull request as carrying nothing.
func TestAnAnswerWithNoDataIsARefusal(t *testing.T) {
	c, net := client(t, query(`{"data":null}`))

	_, err := c.ReadReviewThreads(context.Background(), 7)
	net.done()
	// A GraphQLError specifically: `null` decodes into the answer struct
	// without complaint and leaves every field zero, so a reader that did not
	// check would fall through to "GitHub reported no pull request 7" and
	// blame the pull request for a malformed answer.
	var gqlErr *github.GraphQLError
	if !errors.As(err, &gqlErr) {
		t.Fatalf("an answer with no data was not read as a refused query: %T %v", err, err)
	}
}

// GraphQL is served over the same transport as everything else, so an HTTP
// refusal reaches the caller as the typed refusal every other call makes.
func TestATransportRefusalMidQueryIsReported(t *testing.T) {
	c, net := client(t,
		exchange{method: http.MethodPost, path: graphqlPath, status: 502, body: `{"message": "Bad gateway"}`})

	_, err := c.ReadReviewThreads(context.Background(), 7)
	net.done()
	var apiErr *github.Error
	if !errors.As(err, &apiErr) {
		t.Fatalf("a 502 is not a github.Error: %T %v", err, err)
	}
	if apiErr.StatusCode != 502 {
		t.Errorf("the refusal reports status %d", apiErr.StatusCode)
	}
}

// A pull request that has been argued over carries more threads than one page
// holds, and a list that silently stopped at the first page is a finding
// posted again.
func TestEveryPageOfThreadsIsRead(t *testing.T) {
	c, net := client(t,
		query(threadsPage(threadNode("a.go", false, false, true, "first"), true, "CURSOR1")),
		query(threadsPage(threadNode("b.go", false, false, true, "second"), false, "")))

	threads, err := c.ReadReviewThreads(context.Background(), 7)
	if err != nil {
		t.Fatalf("read the threads: %v", err)
	}
	net.done()
	if len(threads) != 2 || threads[0].Body != "first" || threads[1].Body != "second" {
		t.Fatalf("the pages were not joined: %+v", threads)
	}
	// The second call has to carry the first page's cursor, or two identical
	// requests would return the same page twice and still look like paging.
	if !strings.Contains(net.bodies[len(net.bodies)-1], "CURSOR1") {
		t.Errorf("the second page was asked for without the first page's cursor: %s", net.bodies[len(net.bodies)-1])
	}
}

// A server that keeps answering "there is more" is a loop, and a loop against
// a rate-limited API is worse than a refusal.
func TestAThreadListThatNeverEndsIsRefusedRatherThanLoopedOn(t *testing.T) {
	var exchanges []exchange
	// One more page than the bound allows, so reaching the bound is what stops
	// it rather than running out of script.
	for i := 0; i <= 40; i++ {
		exchanges = append(exchanges, query(threadsPage(threadNode("a.go", false, false, true, "x"), true, "SAME")))
	}
	c, net := client(t, exchanges...)

	_, err := c.ReadReviewThreads(context.Background(), 7)
	if err == nil {
		t.Fatal("an endless thread list was read as an answer")
	}
	if !strings.Contains(err.Error(), "did not end") {
		t.Errorf("the refusal does not say the list never ended: %v", err)
	}
	if len(net.seen) > 42 {
		t.Errorf("the read made %d calls, so the bound did not stop it", len(net.seen))
	}
}

// A pull request number below one addresses nothing, and interpolating it
// would ask GitHub about a resource nobody named.
func TestReadingThreadsRefusesANumberThatIsNotOne(t *testing.T) {
	c, _ := client(t)
	if _, err := c.ReadReviewThreads(context.Background(), 0); err == nil {
		t.Error("thread 0 was accepted as a pull request number")
	}
}

// The page size is one number. A constant that only reached the error messages
// would let the reported page size drift from the size actually asked for.
func TestTheQueriesAskForThePageSizeTheyReport(t *testing.T) {
	c, net := client(t, query(threadsPage("", false, "")))
	if _, err := c.ReadReviewThreads(context.Background(), 7); err != nil {
		t.Fatal(err)
	}
	sent := net.bodies[len(net.bodies)-1]

	// The size the query asks for, read out of what was actually sent.
	asked := regexp.MustCompile(`reviewThreads\(first:(\d+)`).FindStringSubmatch(sent)
	if asked == nil {
		t.Fatalf("the query does not name a page size: %s", sent)
	}
	// And the size the refusal reports, from the same constant.
	c2, net2 := client(t, buildEndlessThreadPages()...)
	_, err := c2.ReadReviewThreads(context.Background(), 7)
	_ = net2
	if err == nil {
		t.Fatal("an endless thread list was read as an answer")
	}
	if !strings.Contains(err.Error(), "pages of "+asked[1]) {
		t.Errorf("the query asks for %s per page and the refusal reports a different size: %v", asked[1], err)
	}
}

// buildEndlessThreadPages scripts a server that never stops paging.
func buildEndlessThreadPages() []exchange {
	var exchanges []exchange
	for i := 0; i <= 40; i++ {
		exchanges = append(exchanges, query(threadsPage(
			threadNode("a.go", false, false, true, "x"), true, "SAME")))
	}
	return exchanges
}
