package tests

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"go.pedromvgomes.dev/agentic-toolkit/github"
)

// errNetwork is a request that got no answer.
var errNetwork = errors.New("the network is down")

// doer answers request n, counted from 1, as the function says.
type doer func(n int, req *http.Request) (*http.Response, error)

type counted struct {
	answer doer
	n      int
}

func (c *counted) Do(req *http.Request) (*http.Response, error) {
	c.n++
	return c.answer(c.n, req)
}

func answered(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}

// over is a transport for slug, and the count of requests made through it.
func over(slug string, answer doer) (*github.Transport, *counted) {
	net := &counted{answer: answer}
	return github.NewTransport(slug, github.StaticToken("ghp_scripted"), github.WithHTTP(net), github.WithBaseURL("https://api.test")), net
}

// pullRequestReads is every read made of one pull request, each through both clients'
// shared transport or a ReadClient's own.
func pullRequestReads(slug string, answer doer) (map[string]func(number int) error, *counted) {
	t, net := over(slug, answer)
	app := viewerReader{t}
	token := github.NewReadClient(slug, github.StaticToken("ghp_scripted"), github.WithHTTP(net), github.WithBaseURL("https://api.test"))
	ctx := context.Background()
	return map[string]func(int) error{
		"review threads":    func(n int) error { _, err := app.ReadReviewThreads(ctx, n); return err },
		"answered threads":  func(n int) error { _, err := app.ReadAnsweredThreads(ctx, n); return err },
		"submitted reviews": func(n int) error { _, err := app.ReadSubmittedReviews(ctx, n); return err },
		"thread comments":   func(n int) error { _, err := token.ReadThreadComments(ctx, n); return err },
		"comment threads":   func(n int) error { _, err := token.ReadCommentThreads(ctx, n); return err },
	}, net
}

func unreachable(int, *http.Request) (*http.Response, error) { return nil, errNetwork }

// What cannot name a pull request is refused before a request is made of it.
func TestAReadThatNamesNoPullRequestSendsNothing(t *testing.T) {
	reads, net := pullRequestReads("acme/widgets", unreachable)
	for name, read := range reads {
		if err := read(0); err == nil || !strings.Contains(err.Error(), "0 is not a pull request number") {
			t.Errorf("%s of pull request 0 gave %v", name, err)
		}
	}
	for _, slug := range []string{"widgets", "/widgets", "acme/"} {
		reads, other := pullRequestReads(slug, unreachable)
		for name, read := range reads {
			if err := read(7); err == nil || !strings.Contains(err.Error(), "is not an owner/repository pair") {
				t.Errorf("%s on %q gave %v", name, slug, err)
			}
		}
		if other.n != 0 {
			t.Errorf("%d requests were made for %q", other.n, slug)
		}
	}
	c := github.NewReadClient("widgets", github.StaticToken("ghp_scripted"), github.WithHTTP(net))
	if _, err := c.ReadIssueTrust(context.Background(), 12); err == nil || !strings.Contains(err.Error(), "is not an owner/repository pair") {
		t.Errorf("an issue on no repository gave %v", err)
	}
	if _, err := c.ReadStack(context.Background(), 0); err == nil || !strings.Contains(err.Error(), "0 is not a stack number") {
		t.Errorf("stack 0 gave %v", err)
	}
	if net.n != 0 {
		t.Errorf("%d requests were made", net.n)
	}
}

// A request that fails part-way through a read fails the read. Returned short, the
// list would say that a thread or a review is not there.
func TestAReadFailsWithTheRequestThatFailsInIt(t *testing.T) {
	blocked := blockedByProxy()
	for name, requests := range map[string]int{"review threads": 3, "answered threads": 3, "submitted reviews": 2, "thread comments": 3, "comment threads": 1} {
		for failing := 1; failing <= requests; failing++ {
			reads, net := pullRequestReads("acme/widgets", func(n int, req *http.Request) (*http.Response, error) {
				switch {
				case n == failing:
					return nil, errNetwork
				case req.URL.Path == graphqlPath:
					return answered(blocked.status, blocked.body), nil
				default:
					return answered(200, `[]`), nil
				}
			})
			if err := reads[name](7); !errors.Is(err, errNetwork) || net.n != failing {
				t.Errorf("%s with request %d failing gave %v after %d requests", name, failing, err, net.n)
			}
		}
	}
	c, _ := readClient(t, exchange{method: http.MethodGet, path: stackPath, err: errNetwork})
	if _, err := c.ReadStack(context.Background(), 3); !errors.Is(err, errNetwork) {
		t.Errorf("a stack nobody could read gave %v", err)
	}
}

// A pull request GitHub does not report has no threads to be read as none.
func TestAPullRequestGitHubDoesNotReportIsAnError(t *testing.T) {
	for _, body := range []string{`{"data":{"repository":null}}`, `{"data":{"repository":{"pullRequest":null}}}`} {
		reads, _ := pullRequestReads("acme/widgets", func(int, *http.Request) (*http.Response, error) { return answered(200, body), nil })
		for _, name := range []string{"review threads", "answered threads", "submitted reviews", "thread comments"} {
			if err := reads[name](7); err == nil || !strings.Contains(err.Error(), "no pull request 7") {
				t.Errorf("%s of %s gave %v", name, body, err)
			}
		}
	}
}

// A thread that names a comment the pull request does not list cannot be filled in.
func TestAThreadNamingAnUnlistedCommentIsRefused(t *testing.T) {
	blocked := blockedByProxy()
	for _, ids := range []string{"[9,1]", "[1,9]"} {
		reads, _ := pullRequestReads("acme/widgets", func(_ int, req *http.Request) (*http.Response, error) {
			switch req.URL.Path {
			case graphqlPath:
				return answered(blocked.status, blocked.body), nil
			case ccrThreadsPath:
				return answered(200, `[{"path":"a.go","comment_ids":`+ids+`}]`), nil
			default:
				return answered(200, prComments(prComment(1, "x", "alice", ""))), nil
			}
		})
		for _, name := range []string{"review threads", "answered threads"} {
			if err := reads[name](7); err == nil || !strings.Contains(err.Error(), "names comment 9") {
				t.Errorf("%s over the comments %s gave %v", name, ids, err)
			}
		}
	}
}

// Every list is read to its end or refused: a server that never ends one is stopped at
// a bound, and a list cut there is never returned as whole.
func TestAListThatNeverEndsIsNeverReturnedCut(t *testing.T) {
	const endless = 1 << 20
	ctx := context.Background()
	graphQL := func(connection, node string) doer {
		return func(int, *http.Request) (*http.Response, error) {
			return answered(200, `{"data":{"repository":{"pullRequest":{"`+connection+`":{"pageInfo":{"hasNextPage":true,"endCursor":"SAME"},"nodes":[`+node+`]}}}}}`), nil
		}
	}
	statuses := strings.TrimSuffix(strings.Repeat(`{"context":"ci","state":"success"},`, 100), ",")
	for name, c := range map[string]struct {
		answer doer
		read   func(c *github.ReadClient, app viewerReader) (int, error)
	}{
		"answered threads": {graphQL("reviewThreads", repliedThreadNode("a.go", false, commentNode("x", false, "NONE"), false)),
			func(_ *github.ReadClient, app viewerReader) (int, error) {
				out, err := app.ReadAnsweredThreads(ctx, 7)
				return len(out), err
			}},
		"submitted reviews": {graphQL("reviews", `{"body":"x"}`),
			func(_ *github.ReadClient, app viewerReader) (int, error) {
				out, err := app.ReadSubmittedReviews(ctx, 7)
				return len(out), err
			}},
		"submitted reviews over REST": {func(_ int, req *http.Request) (*http.Response, error) {
			if blocked := blockedByProxy(); req.URL.Path == graphqlPath {
				return answered(blocked.status, blocked.body), nil
			}
			return answered(200, reviewsPage("abc", "someone", reviewsPerPageForTest)), nil
		}, func(_ *github.ReadClient, app viewerReader) (int, error) {
			out, err := app.ReadSubmittedReviews(ctx, 7)
			return len(out), err
		}},
		"check runs": {func(n int, _ *http.Request) (*http.Response, error) {
			return answered(200, checkRunsJSON(endless, n*checksPageLength, checksPageLength)), nil
		}, func(c *github.ReadClient, _ viewerReader) (int, error) {
			out, err := c.ReadCheckRuns(ctx, headSHA)
			return len(out), err
		}},
		"workflow runs": {func(n int, _ *http.Request) (*http.Response, error) {
			return answered(200, workflowRunsJSON(endless, n*workflowPageLength, workflowPageLength)), nil
		}, func(c *github.ReadClient, _ viewerReader) (int, error) {
			out, err := c.ReadWorkflowRuns(ctx, headSHA)
			return len(out), err
		}},
		"commit statuses": {func(int, *http.Request) (*http.Response, error) {
			return answered(200, `{"state":"success","total_count":1000000,"statuses":[`+statuses+`]}`), nil
		}, func(c *github.ReadClient, _ viewerReader) (int, error) {
			out, err := c.ReadCommitStatuses(ctx, headSHA)
			return len(out.Statuses), err
		}},
		"issue comments": {func(n int, _ *http.Request) (*http.Response, error) {
			return answered(200, commentsJSON(n*commentPageLength, commentPageLength)), nil
		}, func(c *github.ReadClient, _ viewerReader) (int, error) {
			out, err := c.ReadIssueComments(ctx, 7)
			return len(out), err
		}},
	} {
		transport, net := over("acme/widgets", c.answer)
		token := github.NewReadClient("acme/widgets", github.StaticToken("ghp_scripted"), github.WithHTTP(net), github.WithBaseURL("https://api.test"))
		got, err := c.read(token, viewerReader{transport})
		if err == nil || !strings.Contains(err.Error(), "did not end after") || got != 0 {
			t.Errorf("%s: read %d, %v; want none and a refusal", name, got, err)
		}
		if net.n < 2 || net.n > 45 {
			t.Errorf("%s: %d requests were made before the read stopped", name, net.n)
		}
	}
}

// A status that does not say what it is or how it stands cannot be judged, and is no
// reason to read the commit as having one fewer.
func TestACommitStatusThatNamesNothingIsRefused(t *testing.T) {
	for _, status := range []string{`{"state":"success"}`, `{"context":"ci"}`} {
		c, net := readClient(t, get(statusPath, 200, `{"state":"success","total_count":1,"statuses":[`+status+`]}`))
		if _, err := c.ReadCommitStatuses(context.Background(), headSHA); err == nil || !strings.Contains(err.Error(), "no context or state") {
			t.Errorf("the status %s gave %v", status, err)
		}
		net.done()
	}
}

// An answer that is no answer to the query is an error that names the query.
func TestAGraphQLAnswerOfTheWrongShapeIsRefused(t *testing.T) {
	c, net := client(t, query(`{"data":{"repository":"acme"}}`))
	if _, err := c.ReadReviewThreads(context.Background(), 7); err == nil || !strings.Contains(err.Error(), "answer to the review threads query") {
		t.Errorf("a repository that is a string gave %v", err)
	}
	net.done()
	if got := (&github.GraphQLError{Operation: "labels"}).Error(); got != "GitHub refused the labels query" {
		t.Errorf("a refusal with no message reads %q", got)
	}
}

// An issue that stops having an edit time while it is read has changed, as one whose
// edit time moves has.
func TestAnIssueWhoseLastEditVanishesWhileItIsReadIsRefused(t *testing.T) {
	start := mustTime(t, "2026-03-01T10:00:00Z")
	edits := editsRun(start, trustPageLength)
	later := trustAnswer(t, defaultTrustState, trustConnection(trustPageLength+1, editsRun(start, 1), false, ""), trustConnection(0, nil, false, ""))
	later.body = strings.Replace(later.body, `"lastEditedAt":"`+defaultTrustState.lastEditedAt+`"`, `"lastEditedAt":null`, 1)
	c, net := readClient(t,
		trustAnswer(t, defaultTrustState, trustConnection(trustPageLength+1, edits, true, "next"), trustConnection(0, []map[string]any{}, false, "")),
		later)
	if _, err := c.ReadIssueTrust(context.Background(), 12); err == nil || !strings.Contains(err.Error(), "changed while") {
		t.Errorf("an issue whose last edit vanished gave %v", err)
	}
	net.done()
}

// A request that cannot be built or an answer that cannot be read whole is an error
// that names the request.
func TestARequestThatCannotBeMadeOrReadNamesItself(t *testing.T) {
	ctx := context.Background()
	tr, net := over("acme/widgets", func(int, *http.Request) (*http.Response, error) {
		res := answered(200, "")
		res.Body = io.NopCloser(iotest.ErrReader(errNetwork))
		return res, nil
	})
	if err := tr.Call(ctx, http.MethodGet, "/user", nil, &struct{}{}); !errors.Is(err, errNetwork) || !strings.Contains(err.Error(), "GET /user") {
		t.Errorf("an answer cut short gave %v", err)
	}
	sent := net.n
	for name, err := range map[string]error{
		"a body JSON cannot hold": tr.Call(ctx, http.MethodPost, "/user", func() {}, nil),
		"a method HTTP has not":   tr.Call(ctx, "GET IT", "/user", nil, nil),
	} {
		if err == nil || !strings.Contains(err.Error(), "build the") {
			t.Errorf("%s gave %v", name, err)
		}
	}
	if net.n != sent {
		t.Error("a request that could not be built was sent")
	}
}

// An exhausted limit that does not say when it resets is no wait anybody can make.
func TestALimitWithNoReadableResetNamesNoWait(t *testing.T) {
	for _, header := range []http.Header{
		{"X-Ratelimit-Remaining": {"0"}, "X-Ratelimit-Reset": {"soon"}},
		{"Retry-After": {"soon"}},
	} {
		c, net := readClient(t, exchange{method: http.MethodGet, path: stackPath, status: 403, body: `{"message":"limit"}`, header: header})
		_, err := c.ReadStack(context.Background(), 3)
		var refusal *github.Error
		if !errors.As(err, &refusal) || refusal.RateLimited() || refusal.RetryAfter != (time.Time{}) {
			t.Errorf("with %v the refusal is %v", header, err)
		}
		net.done()
	}
}
