package github

import "context"

// ReadClient reads one repository's pull requests, issues, labels, files, and the
// checks and statuses on its commits with a token the caller supplies.
//
// It reads and does nothing else. It has no method that writes, and the Transport
// inside it is unexported, so it cannot reach a call site that posts. That is a
// property of the type rather than a check at the call, because a review posted
// under any identity but the App's is invisible to the ByViewer reads that decide
// which head was reviewed, which thread is a finding's, and what approval may
// count. Labels, the one thing such a token writes, are written only by LabelClient.
//
// Nothing it returns is by the viewer. ByViewer means the App's installation wrote
// a comment or a review, and the viewer here is whoever owns the token: a token
// belonging to the change's author would otherwise make the author's own comments
// read as the App's.
type ReadClient struct {
	t *Transport
}

// NewReadClient builds a client that reads the repository slug, "owner/repo".
func NewReadClient(slug string, token TokenSource, opts ...Option) *ReadClient {
	return &ReadClient{t: NewTransport(slug, token, opts...)}
}

// noViewer stands for the App's login on a read whose ByViewer is cleared.
func noViewer(context.Context) (string, error) { return "", nil }

// ReadReviewThreads reads every comment thread on a pull request, none of them
// by the viewer.
//
// LastAuthor is a login rather than a claim about the App, so it is returned
// as GitHub reports it, and ByViewer is never read off it.
func (r *ReadClient) ReadReviewThreads(ctx context.Context, number int) ([]ReviewThread, error) {
	threads, err := ReviewThreadsAsViewer(ctx, r.t, noViewer, number)
	if err != nil {
		return nil, err
	}
	for i := range threads {
		threads[i].ByViewer = false
	}
	return threads, nil
}

// ReadSubmittedReviews reads every review on a pull request, none of them by
// the viewer.
//
// Every review therefore reads as somebody else's, which costs a re-review of
// work the App already did and never suppresses one it did not.
func (r *ReadClient) ReadSubmittedReviews(ctx context.Context, number int) ([]SubmittedReview, error) {
	reviews, err := SubmittedReviewsAsViewer(ctx, r.t, noViewer, number)
	if err != nil {
		return nil, err
	}
	for i := range reviews {
		reviews[i].ByViewer = false
	}
	return reviews, nil
}
