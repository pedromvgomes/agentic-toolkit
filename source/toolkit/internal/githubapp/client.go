package githubapp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"go.pedromvgomes.dev/agentic-toolkit/github"
)

// Client makes authenticated calls as the App's installation on one
// repository.
//
// The installation token it mints is held in memory for the life of the
// process and never written anywhere. It reaches every repository the App is
// installed on, so the shortest life it can have is the right one.
type Client struct {
	cred *Credential
	now  func() time.Time

	// slug is the repository this client was built for, and installation the
	// App's installation on it, resolved once.
	slug         string
	installation int64
	token        string
	tokenExpiry  time.Time

	// app carries the JWT that proves this process holds the App's key, and
	// t the installation token minted with it.
	app, t *github.Transport
	// read makes the reads that say nothing of the viewer.
	read *github.ReadClient

	// appLogin is this App's own bot login, resolved once and cached. Read
	// only by viewerLogin.
	appLogin string
}

// NewClient builds a client that acts as the App's installation on slug.
func NewClient(cred *Credential, slug string, opts ...github.Option) *Client {
	c := &Client{cred: cred, now: time.Now, slug: slug}
	c.app = github.NewTransport(slug, func(context.Context) (string, error) { return c.cred.appJWT(c.now()) }, opts...)
	c.t = github.NewTransport(slug, c.bearer, opts...)
	c.read = github.NewReadClient(slug, c.bearer, opts...)
	return c
}

// ReadPullRequest fetches one pull request's commits and refs.
func (c *Client) ReadPullRequest(ctx context.Context, number int) (github.PullRequest, error) {
	return c.read.ReadPullRequest(ctx, number)
}

// ReadCommentThreads reads every comment thread on a pull request whole. No comment
// in it is the viewer's, whatever the credential.
func (c *Client) ReadCommentThreads(ctx context.Context, number int) ([]github.CommentThread, error) {
	return c.read.ReadCommentThreads(ctx, number)
}

// ReadPermission fetches login's collaborator permission on the repository.
func (c *Client) ReadPermission(ctx context.Context, login string) (github.Permission, error) {
	return c.read.ReadPermission(ctx, login)
}

// ReadLatestBaseChange reads when the pull request's base branch was last
// replaced or rewritten, and the zero time when it never was.
func (c *Client) ReadLatestBaseChange(ctx context.Context, number int) (time.Time, error) {
	return c.read.ReadLatestBaseChange(ctx, number)
}

// ReadReviewThreads reads every comment thread on a pull request, ByViewer set
// on each the App opened.
func (c *Client) ReadReviewThreads(ctx context.Context, number int) ([]github.ReviewThread, error) {
	return github.ReviewThreadsAsViewer(ctx, c.t, c.viewerLogin, number)
}

// ReadAnsweredThreads reads every comment thread on a pull request together with
// the replies on it, ByViewer set on each comment the App wrote.
func (c *Client) ReadAnsweredThreads(ctx context.Context, number int) ([]github.AnsweredThread, error) {
	return github.AnsweredThreadsAsViewer(ctx, c.t, c.viewerLogin, number)
}

// ReadSubmittedReviews reads every review on a pull request, in the order they
// were submitted, ByViewer set on each the App posted.
func (c *Client) ReadSubmittedReviews(ctx context.Context, number int) ([]github.SubmittedReview, error) {
	return github.SubmittedReviewsAsViewer(ctx, c.t, c.viewerLogin, number)
}

// bearer returns an installation token, minting one when none is held or the
// one held is close enough to expiry to be a hazard.
func (c *Client) bearer(ctx context.Context) (string, error) {
	// Refreshed before the token actually expires, because the check and the
	// request that uses it are not the same instant and a review post is the
	// one call that must not be retried.
	if c.token != "" && c.now().Add(tokenMargin).Before(c.tokenExpiry) {
		return c.token, nil
	}
	if c.installation == 0 {
		var found struct {
			ID int64 `json:"id"`
		}
		if err := c.app.Call(ctx, http.MethodGet, "/repos/"+c.slug+"/installation", nil, &found); err != nil {
			return "", installationError(c.slug, err)
		}
		c.installation = found.ID
	}
	var minted struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	path := fmt.Sprintf("/app/installations/%d/access_tokens", c.installation)
	if err := c.app.Call(ctx, http.MethodPost, path, nil, &minted); err != nil {
		return "", err
	}
	if minted.Token == "" {
		return "", fmt.Errorf("GitHub issued an empty installation token for %s", c.slug)
	}
	c.token, c.tokenExpiry = minted.Token, minted.ExpiresAt
	return c.token, nil
}

// tokenMargin is how much life a held token must have left to be reused.
const tokenMargin = time.Minute

// viewerLogin is the login ByViewer is compared against, on a read path that
// cannot ask GraphQL for viewerDidAuthor directly.
func (c *Client) viewerLogin(ctx context.Context) (string, error) {
	if c.appLogin != "" {
		return c.appLogin, nil
	}
	var app struct {
		Slug string `json:"slug"`
	}
	if err := c.app.Call(ctx, http.MethodGet, "/app", nil, &app); err != nil {
		return "", err
	}
	if app.Slug == "" {
		return "", errors.New("GitHub reported no slug for this App")
	}
	// GitHub's own convention for an App's bot account: the App's slug with
	// "[bot]" appended, exactly as it authors a comment or a review.
	c.appLogin = app.Slug + "[bot]"
	return c.appLogin, nil
}

// installationError turns "the App is not installed here" into the sentence
// that fixes it, and leaves every other refusal alone.
func installationError(slug string, err error) error {
	var apiErr *github.Error
	if errors.As(err, &apiErr) {
		switch apiErr.StatusCode {
		case http.StatusNotFound:
			return fmt.Errorf("the GitHub App is not installed on %s: install it on that repository, then run this again", slug)
		case http.StatusUnauthorized:
			return fmt.Errorf("GitHub refused this machine's App key: %w", err)
		}
	}
	return err
}
