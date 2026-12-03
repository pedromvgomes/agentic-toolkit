package githubapp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// Label is one of a repository's labels as GitHub's REST API reports it.
type Label struct {
	Name string
	// Color is six hex digits with no leading '#', the form GitHub both
	// reports and accepts.
	Color       string
	Description string
}

// labelPayload is the part of a REST label that Label carries.
type labelPayload struct {
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description"`
}

// labelsPerPage bounds one page of the label read. A label is a name, a
// colour and a description of at most 100 characters, so a page of the
// largest size GitHub serves stays far under maxBody.
const labelsPerPage = 100

// ReadLabels reads every label the repository defines.
//
// The whole list or an error. A page shorter than labelsPerPage is the last,
// and a list still going after maxPages is refused rather than returned short:
// a label missing from the list reads as one to create, and creating it
// collides with the one that exists.
func (c *Client) ReadLabels(ctx context.Context) ([]Label, error) {
	path := fmt.Sprintf("/repos/%s/labels", c.slug)
	query := url.Values{}
	var out []Label
	for page := 1; ; page++ {
		if page > maxPages {
			return nil, fmt.Errorf("the labels on %s did not end after %d pages of %d", c.slug, maxPages, labelsPerPage)
		}
		query.Set("per_page", fmt.Sprint(labelsPerPage))
		query.Set("page", fmt.Sprint(page))
		var batch []labelPayload
		if err := c.call(ctx, http.MethodGet, path+"?"+query.Encode(), nil, &batch); err != nil {
			return nil, classifyRead(err)
		}
		for _, payload := range batch {
			out = append(out, Label(payload))
		}
		if len(batch) < labelsPerPage {
			return out, nil
		}
	}
}

// ReadLabels reads every label the repository defines.
func (r *ReadClient) ReadLabels(ctx context.Context) ([]Label, error) {
	return r.c.ReadLabels(ctx)
}

// LabelClient creates and updates one repository's labels with a token the
// caller supplies, and does nothing else.
//
// It is the one client built from a token that writes, and what it writes is
// a label: it has no method that reads, comments, reviews or approves, and the
// Client inside it is unexported, so reviewapprove.GitHub and a run's
// CreateReview and CreateFileComment all fail to compile against it. A label
// carries no author that the ByViewer reads consult, so writing one under the
// caller's identity leaves which head was reviewed, which thread is a
// finding's and what approval may count exactly as they were.
type LabelClient struct {
	c *Client
}

// NewLabelClient builds a client that writes slug's labels with token.
func NewLabelClient(token, slug string, opts ...Option) (*LabelClient, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("no GitHub token to write labels with")
	}
	c := NewClient(nil, slug, opts...)
	c.static = token
	return &LabelClient{c: c}, nil
}

// CreateLabel creates label on the repository.
//
// A refusal is returned as the *Error GitHub's answer makes: a label whose
// name is already taken is a 422 whose Message says already_exists.
func (l *LabelClient) CreateLabel(ctx context.Context, label Label) error {
	if strings.TrimSpace(label.Name) == "" {
		return errors.New("no name to create a label with")
	}
	path := fmt.Sprintf("/repos/%s/labels", l.c.slug)
	return l.c.call(ctx, http.MethodPost, path, labelPayload(label), nil)
}

// UpdateLabel rewrites the label named currentName to label. Name, colour and
// description are all sent, so an empty Description clears the one the label
// carries rather than keeping it.
func (l *LabelClient) UpdateLabel(ctx context.Context, currentName string, label Label) error {
	if strings.TrimSpace(currentName) == "" {
		return errors.New("no label named to update")
	}
	if strings.TrimSpace(label.Name) == "" {
		return fmt.Errorf("no name to give the label %q", currentName)
	}
	body := struct {
		NewName     string `json:"new_name"`
		Color       string `json:"color"`
		Description string `json:"description"`
	}{label.Name, label.Color, label.Description}
	path := fmt.Sprintf("/repos/%s/labels/%s", l.c.slug, url.PathEscape(currentName))
	return l.c.call(ctx, http.MethodPatch, path, body, nil)
}
