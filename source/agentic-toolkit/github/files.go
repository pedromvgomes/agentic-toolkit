package github

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// fileAnswer asks for a file's bytes as they are: inside JSON, GitHub leaves out the
// content of a file above 1 MB. The limit is the largest file GitHub serves.
var fileAnswer = answer{media: "application/vnd.github.raw+json", limit: 100 << 20}

// ReadFile reads the file at path, slash-separated from the repository's root, as
// branch has it. A 404 is an ErrNotFound, for a missing branch as for a missing file.
//
// It is the one use of an endpoint that can also write a file, and only
// ReadClient has it.
func (r *ReadClient) ReadFile(ctx context.Context, branch, path string) ([]byte, error) {
	segments := strings.Split(path, "/")
	for i := range segments {
		segments[i] = url.PathEscape(segments[i])
	}
	at := fmt.Sprintf("/repos/%s/contents/%s?%s", r.t.slug, strings.Join(segments, "/"), url.Values{"ref": {branch}}.Encode())
	data, err := r.t.send(ctx, http.MethodGet, at, fileAnswer, nil)
	return data, classifyRead(err)
}
