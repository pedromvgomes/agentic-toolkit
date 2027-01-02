package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// shaAnswer asks for a commit's id alone. The commit as JSON holds its changes, which
// can exceed maxBody.
var shaAnswer = answer{media: "application/vnd.github.sha", limit: 1 << 10}

// compareAnswer is jsonAnswer for a comparison, whose first page holds up to 300 changed
// files with their patches whatever the page's size.
var compareAnswer = answer{media: jsonAnswer.media, limit: 32 << 20}

// comparedPerPage is how many commits one page of a comparison holds, GitHub's largest
// for a read in pages.
const comparedPerPage = 100

// ReadRef is the commit the ref named in full, such as refs/heads/main, is at. A 404 is
// an ErrNotFound, for a missing ref as for a repository the token cannot read.
func (r *ReadClient) ReadRef(ctx context.Context, ref string) (string, error) {
	segments := strings.Split(strings.TrimPrefix(ref, "refs/"), "/")
	for i := range segments {
		segments[i] = url.PathEscape(segments[i])
	}
	var payload struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	path := fmt.Sprintf("/repos/%s/git/ref/%s", r.t.slug, strings.Join(segments, "/"))
	if err := r.t.Call(ctx, http.MethodGet, path, nil, &payload); err != nil {
		return "", classifyRead(err)
	}
	if !validSHA(payload.Object.SHA) {
		return "", fmt.Errorf("GitHub reported no commit for %s", ref)
	}
	return payload.Object.SHA, nil
}

// ReadCommitID is sha when GitHub holds that commit, on a branch or on none. A commit it
// does not hold is an ErrNotFound, and so is a repository the token cannot read.
func (r *ReadClient) ReadCommitID(ctx context.Context, sha string) (string, error) {
	if !validSHA(sha) {
		return "", fmt.Errorf("%q is not a full commit SHA", sha)
	}
	raw, err := r.t.send(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/commits/%s", r.t.slug, sha), shaAnswer, nil)
	var apiErr *Error
	if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusUnprocessableEntity {
		return "", fmt.Errorf("%w: %w", ErrNotFound, err)
	}
	if err != nil {
		return "", classifyRead(err)
	}
	if got := strings.TrimSpace(string(raw)); got != sha {
		return "", fmt.Errorf("GitHub answered %q for commit %s", got, sha)
	}
	return sha, nil
}

// comparison is one page of what GitHub answers of two commits.
type comparison struct {
	Status       string `json:"status"`
	TotalCommits *int   `json:"total_commits"`
	Commits      []struct {
		SHA string `json:"sha"`
	} `json:"commits"`
}

func (r *ReadClient) compare(ctx context.Context, before, after string, page int) (comparison, error) {
	var out comparison
	for _, sha := range []string{before, after} {
		if !validSHA(sha) {
			return out, fmt.Errorf("%q is not a full commit SHA", sha)
		}
	}
	path := fmt.Sprintf("/repos/%s/compare/%s...%s?per_page=%d&page=%d", r.t.slug, before, after, comparedPerPage, page)
	raw, err := r.t.send(ctx, http.MethodGet, path, compareAnswer, nil)
	if err != nil {
		return out, classifyRead(err)
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, fmt.Errorf("read GitHub's answer to GET %s: %w", path, err)
	}
	return out, nil
}

// ReadIsAncestor reports whether commit a is in the history of commit b, or is b. A
// commit GitHub does not hold is an ErrNotFound, and so is a repository the token cannot
// read.
func (r *ReadClient) ReadIsAncestor(ctx context.Context, a, b string) (bool, error) {
	// Every page names the status, and only the first holds the changed files.
	c, err := r.compare(ctx, a, b, 2)
	var apiErr *Error
	if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound && strings.HasPrefix(apiErr.Message, "No common ancestor") {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	switch c.Status {
	case "ahead", "identical":
		return true, nil
	case "behind", "diverged":
		return false, nil
	}
	return false, fmt.Errorf("GitHub compared %s with %s as %q", a, b, c.Status)
}

// ReadCommitsBetween reads every commit in the history of after and not in that of
// before, oldest first.
//
// The whole list or an error, by the count GitHub reports. Two commits with no common
// ancestor cannot be compared, which is an ErrNotFound.
func (r *ReadClient) ReadCommitsBetween(ctx context.Context, before, after string) ([]string, error) {
	what := fmt.Sprintf("the commits of %s from %s to %s", r.t.slug, before, after)
	out := []string{}
	seen := map[string]bool{}
	for page := 1; page <= maxPages; page++ {
		c, err := r.compare(ctx, before, after, page)
		if err != nil {
			return nil, err
		}
		if c.TotalCommits == nil {
			return nil, fmt.Errorf("GitHub reported %s with no total count", what)
		}
		for _, commit := range c.Commits {
			if !validSHA(commit.SHA) || seen[commit.SHA] {
				return nil, fmt.Errorf("GitHub reported %s with %q twice or as no commit", what, commit.SHA)
			}
			seen[commit.SHA] = true
			out = append(out, commit.SHA)
		}
		if err := countSettled(what, len(out), *c.TotalCommits, len(c.Commits)); err != nil {
			return nil, err
		}
		if len(out) == *c.TotalCommits {
			return out, nil
		}
	}
	return nil, fmt.Errorf("%s did not end after %d pages of %d", what, maxPages, comparedPerPage)
}
