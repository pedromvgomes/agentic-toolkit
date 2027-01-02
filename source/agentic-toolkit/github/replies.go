package github

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
)

// ThreadReply is one reply on a comment thread.
//
// Read for approval and never for a review run. A run decides what to post
// from the comment that opened a thread; approval decides what has been
// answered, and an answer is by definition something somebody wrote
// underneath.
type ThreadReply struct {
	// Body is the reply's markdown source.
	Body string
	// AuthorAssociation is what the author is to this repository — OWNER,
	// MEMBER, COLLABORATOR and so on. It is how write access is read, and it
	// is per comment rather than per thread: a thread agtk opened can carry
	// replies from the change's author and from a maintainer, and only one of
	// those clears a finding.
	AuthorAssociation string
	// Author is the login of whoever wrote the reply, and empty when that
	// account has been deleted. GraphQL names an App's account by its bare slug
	// and REST with a [bot] suffix, so two logins are compared with SameLogin.
	Author string
	// Bot reports that Author is an App's account rather than a user's.
	Bot bool
	// ByViewer reports whether this installation wrote the reply.
	ByViewer bool
	// URL is the reply's page, and CreatedAt when it was written, in RFC 3339
	// UTC as GitHub gives it.
	URL, CreatedAt string
}

// botSuffix ends an App's login as REST gives it.
const botSuffix = "[bot]"

// SameLogin reports whether a and b name one account, whichever form each is
// in. A user can hold the bare slug of an App as their login, so a caller that
// tells the two apart reads Bot as well.
func SameLogin(a, b string) bool {
	return a != "" && strings.EqualFold(strings.TrimSuffix(a, botSuffix), strings.TrimSuffix(b, botSuffix))
}

// accountBot is the type both GraphQL and REST give an App's account.
const accountBot = "Bot"

// Associations that mean the author can push to this repository.
//
// Write access rather than anyone who can comment, because the author of a
// change is the party a review does not trust: a finding its own author could
// dismiss is one an injected instruction can dismiss too.
const (
	AssociationOwner        = "OWNER"
	AssociationMember       = "MEMBER"
	AssociationCollaborator = "COLLABORATOR"
)

// CanWrite reports whether this reply's author can push to the repository.
//
// A closed list of the associations that carry write access rather than a list
// of the ones that do not. GitHub can add an association, and an unknown one
// read as write access would let a stranger clear a finding — where an unknown
// one read as no access refuses an approval somebody can still get by other
// means.
func (r ThreadReply) CanWrite() bool {
	switch r.AuthorAssociation {
	case AssociationOwner, AssociationMember, AssociationCollaborator:
		return true
	}
	return false
}

// AnsweredThread is one comment thread together with the replies on it.
//
// A type of its own rather than a field on ReviewThread that one reader leaves
// empty. "No replies were read" and "there are no replies" are opposite
// answers to the question approval asks, and a caller holding this type knows
// which one an empty slice is.
type AnsweredThread struct {
	ReviewThread
	// CreatedAt is when the thread was opened, as GitHub gives it.
	CreatedAt string
	// Replies are the comments under the one that opened the thread, in the
	// order they were written.
	Replies []ThreadReply
	// Truncated reports that the thread carries more replies than were read.
	// A marking beyond the cut would be invisible, and approval refuses on
	// what it cannot see rather than granting on what it did not read.
	Truncated bool
}

// answeredThreadsQuery reads a pull request's comment threads with their
// replies.
//
// Its own query rather than more fields on the one a review run makes. That
// one reads one comment's text per thread, beside the authors' logins without
// their text, and is read under a size cap; a
// pull request argued over for a week carries more comment text than the
// change, and enlarging every run's read to serve a command nobody has typed
// is how a review starts failing on a busy pull request.
var answeredThreadsQuery = fmt.Sprintf(`query($owner:String!,$repo:String!,$number:Int!,$cursor:String){
  repository(owner:$owner,name:$repo){
    pullRequest(number:$number){
      reviewThreads(first:%d,after:$cursor){
        pageInfo{hasNextPage endCursor}
        nodes{
          path
          isResolved
          isOutdated
          comments(first:%d){
            pageInfo{hasNextPage}
            nodes{body viewerDidAuthor authorAssociation url createdAt author{login __typename}}
          }
        }
      }
    }
  }
}`, answeredThreadsPerPage, CommentsPerThread)

// How much of a pull request's conversation one page of this query carries.
//
// Smaller than the review run's page, because each node here brings a whole
// thread rather than one comment. The product is what has to stay under the
// response cap: a root comment agtk wrote is long, and the replies under it
// are usually a sentence.
const (
	answeredThreadsPerPage = 10
	CommentsPerThread      = 20
)

// AnsweredThreadsAsViewer reads every comment thread on a pull request together
// with the replies on it.
//
// The whole list or an error, the way the run's thread read is. A list that is
// silently short is a thread approval does not know is unresolved, and an
// approval granted over an open conversation is the failure reading threads at
// all exists to prevent.
//
// A GraphQL query refused specifically because it was made from inside a
// network that blocks it is read again over the substitute route that
// refusal names, rather than failed: see graphQLBlockedByProxy.
//
// It reports whether the token's account wrote each comment, which is only evidence
// of anything when the token is the App's. login answers the App's login, and is
// asked only where GitHub is read over REST, which does not say who the viewer is.
func AnsweredThreadsAsViewer(ctx context.Context, t *Transport, login func(context.Context) (string, error), number int) ([]AnsweredThread, error) {
	if number < 1 {
		return nil, fmt.Errorf("%d is not a pull request number", number)
	}
	owner, repo, err := t.ownerRepo()
	if err != nil {
		return nil, err
	}

	out, err := t.readAnsweredThreadsGraphQL(ctx, owner, repo, number)
	if graphQLBlockedByProxy(err) {
		return t.readAnsweredThreadsViaProxy(ctx, login, owner, repo, number)
	}
	return out, err
}

func (t *Transport) readAnsweredThreadsGraphQL(ctx context.Context, owner, repo string, number int) ([]AnsweredThread, error) {
	var out []AnsweredThread
	cursor := ""
	for page := 0; ; page++ {
		if page >= maxPages {
			return nil, fmt.Errorf("the comment threads on %s#%d did not end after %d pages of %d",
				t.slug, number, maxPages, answeredThreadsPerPage)
		}
		var answer struct {
			Repository *struct {
				PullRequest *struct {
					ReviewThreads struct {
						PageInfo pageInfo `json:"pageInfo"`
						Nodes    []struct {
							Path       string `json:"path"`
							IsResolved bool   `json:"isResolved"`
							IsOutdated bool   `json:"isOutdated"`
							Comments   struct {
								PageInfo pageInfo `json:"pageInfo"`
								Nodes    []struct {
									Body              string `json:"body"`
									ViewerDidAuthor   bool   `json:"viewerDidAuthor"`
									AuthorAssociation string `json:"authorAssociation"`
									URL               string `json:"url"`
									CreatedAt         string `json:"createdAt"`
									// Author is null when the account has
									// been deleted, and reads as its zero.
									Author struct {
										Login string `json:"login"`
										Type  string `json:"__typename"`
									} `json:"author"`
								} `json:"nodes"`
							} `json:"comments"`
						} `json:"nodes"`
					} `json:"reviewThreads"`
				} `json:"pullRequest"`
			} `json:"repository"`
		}
		vars := map[string]any{"owner": owner, "repo": repo, "number": number}
		if cursor != "" {
			vars["cursor"] = cursor
		}
		if err := t.graphql(ctx, "answered threads", answeredThreadsQuery, vars, &answer); err != nil {
			return nil, err
		}
		if answer.Repository == nil || answer.Repository.PullRequest == nil {
			return nil, fmt.Errorf("GitHub reported no pull request %d on %s", number, t.slug)
		}
		threads := answer.Repository.PullRequest.ReviewThreads
		for _, node := range threads.Nodes {
			thread := AnsweredThread{
				ReviewThread: ReviewThread{Path: node.Path, Resolved: node.IsResolved, Outdated: node.IsOutdated},
				Truncated:    node.Comments.PageInfo.HasNextPage,
			}
			for i, comment := range node.Comments.Nodes {
				// The first comment is the one that opened the thread, and it
				// is the only one identity is read from: a reply is written by
				// whoever replied, so it may assert that a finding is wrong
				// and may never assert which finding it is.
				if i == 0 {
					thread.Body = comment.Body
					thread.ByViewer = comment.ViewerDidAuthor
					thread.RootAuthor, thread.RootBot = comment.Author.Login, comment.Author.Type == accountBot
					thread.CreatedAt = comment.CreatedAt
					continue
				}
				thread.Replies = append(thread.Replies, ThreadReply{
					Body:              comment.Body,
					AuthorAssociation: comment.AuthorAssociation,
					Author:            comment.Author.Login,
					Bot:               comment.Author.Type == accountBot,
					ByViewer:          comment.ViewerDidAuthor,
					URL:               comment.URL,
					CreatedAt:         comment.CreatedAt,
				})
			}
			out = append(out, thread)
		}
		if !threads.PageInfo.HasNextPage || threads.PageInfo.EndCursor == "" {
			return out, nil
		}
		cursor = threads.PageInfo.EndCursor
	}
}

// readAnsweredThreadsViaProxy reads every comment thread, its root comment
// and its replies, over the substitute route a blocked GraphQL query is
// told to use.
//
// Refused, rather than answered short, when the substitute thread list does
// not account for every comment the pull request's own paginated comment
// list reports: see checkThreadNodesComplete. Approval reads threads only
// through this path, so failing here is what keeps a partial answer from
// ever reading as "no thread is open".
func (t *Transport) readAnsweredThreadsViaProxy(ctx context.Context, login func(context.Context) (string, error), owner, repo string, number int) ([]AnsweredThread, error) {
	nodes, err := t.readThreadNodesViaProxy(ctx, owner, repo, number)
	if err != nil {
		return nil, err
	}
	comments, err := t.readAllPRComments(ctx, owner, repo, number)
	if err != nil {
		return nil, err
	}
	if err := checkThreadNodesComplete(nodes, comments); err != nil {
		return nil, err
	}
	viewer, err := login(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]AnsweredThread, 0, len(nodes))
	for _, node := range nodes {
		thread := AnsweredThread{
			ReviewThread: ReviewThread{Path: node.Path, Resolved: node.Resolved, Outdated: node.Outdated},
		}
		for i, id := range node.CommentIDs {
			comment, ok := comments[id]
			if !ok {
				return nil, fmt.Errorf("the thread on %s names comment %d, which is not among %s#%d's comments",
					node.Path, id, t.slug, number)
			}
			// The root is the first comment ever made on the thread; the
			// substitute route reports comment ids in that order. A reply
			// is written by whoever replied, so identity is read from the
			// root or from nowhere — the same rule the GraphQL path follows.
			if i == 0 {
				thread.Body = comment.Body
				thread.ByViewer = viewer != "" && comment.User.Login == viewer
				thread.RootAuthor, thread.RootBot = comment.User.Login, comment.User.Type == accountBot
				thread.CreatedAt = comment.CreatedAt
				continue
			}
			thread.Replies = append(thread.Replies, ThreadReply{
				Body:              comment.Body,
				AuthorAssociation: comment.AuthorAssociation,
				Author:            comment.User.Login,
				Bot:               comment.User.Type == accountBot,
				ByViewer:          viewer != "" && comment.User.Login == viewer,
				URL:               comment.HTMLURL,
				CreatedAt:         comment.CreatedAt,
			})
		}
		out = append(out, thread)
	}
	return out, nil
}

// CommentThread is one comment thread with every comment on it, however many there
// are.
//
// It names accounts and says nothing of the viewer, of resolution or of staleness:
// a caller that acts on it holds the login it expects.
type CommentThread struct {
	// ID is the id of the comment that opened the thread, which ReviewThread.ID is
	// too. A later thread has a higher one.
	ID int64
	// Body is that comment's markdown source and Author the login that wrote it,
	// empty when the account has been deleted. Bot reports that it is an App's.
	Body, Author string
	Bot          bool
	// Replies are the comments under it, oldest first. ByViewer is never set.
	Replies []ThreadReply
}

// ReadCommentThreads reads every comment thread on a pull request whole, the one
// opened first coming first.
//
// It reads over REST, where a thread is the comments that name its first one, so
// no thread's length is bounded and a network that blocks GraphQL reads the same.
func (r *ReadClient) ReadCommentThreads(ctx context.Context, number int) ([]CommentThread, error) {
	if number < 1 {
		return nil, fmt.Errorf("%d is not a pull request number", number)
	}
	owner, repo, err := r.t.ownerRepo()
	if err != nil {
		return nil, err
	}
	comments, err := r.t.readAllPRComments(ctx, owner, repo, number)
	if err != nil {
		return nil, err
	}
	var out []CommentThread
	at := map[int64]int{}
	for _, id := range slices.Sorted(maps.Keys(comments)) {
		comment := comments[id]
		bot := comment.User.Type == accountBot
		if comment.ReplyTo == 0 {
			at[id] = len(out)
			out = append(out, CommentThread{ID: id, Body: comment.Body, Author: comment.User.Login, Bot: bot})
			continue
		}
		// A reply whose first comment was deleted is on no thread anybody can name.
		if n, ok := at[comment.ReplyTo]; ok {
			out[n].Replies = append(out[n].Replies, ThreadReply{Body: comment.Body, AuthorAssociation: comment.AuthorAssociation,
				Author: comment.User.Login, Bot: bot, URL: comment.HTMLURL, CreatedAt: comment.CreatedAt})
		}
	}
	return out, nil
}

// submittedReviewsQuery reads the reviews on a pull request with their bodies.
var submittedReviewsQuery = fmt.Sprintf(`query($owner:String!,$repo:String!,$number:Int!,$cursor:String){
  repository(owner:$owner,name:$repo){
    pullRequest(number:$number){
      reviews(first:%d,after:$cursor){
        pageInfo{hasNextPage endCursor}
        nodes{body commit{oid} viewerDidAuthor state submittedAt author{login __typename}}
      }
    }
  }
}`, reviewsPerPage)

// reviewsPerPage is how many review bodies one page carries. A review body
// states everything the review found that no comment carries, so it is the
// largest single document on a pull request.
const reviewsPerPage = 10

// SubmittedReview is one review on a pull request, as approval reads it.
type SubmittedReview struct {
	// CommitSHA is the head the review was bound to, which is what makes
	// "this commit was reviewed" a fact rather than "this pull request was".
	CommitSHA string
	// Body is the review's markdown source, which is where the review marker
	// lives. An HTML comment is present in the source and absent from anything
	// rendered.
	Body string
	// ByViewer reports whether this installation posted it. A marker is only
	// ever believed from the account that writes it: anyone who can review a
	// pull request can type the characters that open one.
	ByViewer bool
	// Author is the login of whoever wrote the review, in either form
	// ThreadReply.Author describes, and empty when that account has been
	// deleted. Bot reports that it is an App's account rather than a user's.
	Author string
	Bot    bool
	// State is APPROVED, CHANGES_REQUESTED, COMMENTED, DISMISSED or PENDING, as
	// GitHub gives it now: dismissing a review replaces the state it was
	// submitted with.
	State string
	// SubmittedAt is when the review was submitted, in RFC 3339 UTC as GitHub
	// gives it, and empty for a PENDING one.
	SubmittedAt string
}

// SubmittedReviewsAsViewer reads every review on a pull request, in the order they
// were submitted.
//
// Both readers of a posted review come through here: approval, which asks what
// the pull request carries, and a review run deciding whether this head has
// already been reviewed. Both need the body — the marker lives in it — so a
// second query returning the commit alone would be the same request asked
// twice, and the cheaper one could not answer either question.
//
// A GraphQL query refused specifically because it was made from inside a
// network that blocks it is read again over REST, rather than failed: see
// graphQLBlockedByProxy.
//
// It reports whether the token's account wrote each review, which is only evidence
// of anything when the token is the App's. login answers the App's login, and is
// asked only where GitHub is read over REST, which does not say who the viewer is.
func SubmittedReviewsAsViewer(ctx context.Context, t *Transport, login func(context.Context) (string, error), number int) ([]SubmittedReview, error) {
	if number < 1 {
		return nil, fmt.Errorf("%d is not a pull request number", number)
	}
	owner, repo, err := t.ownerRepo()
	if err != nil {
		return nil, err
	}

	out, err := t.readSubmittedReviewsGraphQL(ctx, owner, repo, number)
	if graphQLBlockedByProxy(err) {
		return t.readSubmittedReviewsREST(ctx, login, owner, repo, number)
	}
	return out, err
}

func (t *Transport) readSubmittedReviewsGraphQL(ctx context.Context, owner, repo string, number int) ([]SubmittedReview, error) {
	var out []SubmittedReview
	cursor := ""
	for page := 0; ; page++ {
		if page >= maxPages {
			return nil, fmt.Errorf("the reviews on %s#%d did not end after %d pages of %d",
				t.slug, number, maxPages, reviewsPerPage)
		}
		var answer struct {
			Repository *struct {
				PullRequest *struct {
					Reviews struct {
						PageInfo pageInfo `json:"pageInfo"`
						Nodes    []struct {
							Body   string `json:"body"`
							Commit *struct {
								OID string `json:"oid"`
							} `json:"commit"`
							ViewerDidAuthor bool   `json:"viewerDidAuthor"`
							State           string `json:"state"`
							SubmittedAt     string `json:"submittedAt"`
							Author          struct {
								Login string `json:"login"`
								Type  string `json:"__typename"`
							} `json:"author"`
						} `json:"nodes"`
					} `json:"reviews"`
				} `json:"pullRequest"`
			} `json:"repository"`
		}
		vars := map[string]any{"owner": owner, "repo": repo, "number": number}
		if cursor != "" {
			vars["cursor"] = cursor
		}
		if err := t.graphql(ctx, "submitted reviews", submittedReviewsQuery, vars, &answer); err != nil {
			return nil, err
		}
		if answer.Repository == nil || answer.Repository.PullRequest == nil {
			return nil, fmt.Errorf("GitHub reported no pull request %d on %s", number, t.slug)
		}
		reviews := answer.Repository.PullRequest.Reviews
		for _, node := range reviews.Nodes {
			review := SubmittedReview{
				Body:        node.Body,
				ByViewer:    node.ViewerDidAuthor,
				Author:      node.Author.Login,
				Bot:         node.Author.Type == accountBot,
				State:       node.State,
				SubmittedAt: node.SubmittedAt,
			}
			if node.Commit != nil {
				review.CommitSHA = node.Commit.OID
			}
			out = append(out, review)
		}
		if !reviews.PageInfo.HasNextPage || reviews.PageInfo.EndCursor == "" {
			return out, nil
		}
		cursor = reviews.PageInfo.EndCursor
	}
}

// readSubmittedReviewsREST reads every review on a pull request over REST,
// the substitute for a GraphQL query refused specifically because it was
// made from inside a network that blocks it — unlike a comment thread's
// resolved/outdated state, everything a review carries has always had a
// plain, always-available REST answer, so no non-standard route is needed
// here the way readReviewThreadsViaProxy needs one.
func (t *Transport) readSubmittedReviewsREST(ctx context.Context, login func(context.Context) (string, error), owner, repo string, number int) ([]SubmittedReview, error) {
	viewer, err := login(ctx)
	if err != nil {
		return nil, err
	}
	var out []SubmittedReview
	for page := 1; ; page++ {
		if page > maxPages {
			return nil, fmt.Errorf("the reviews on %s#%d did not end after %d pages of %d",
				t.slug, number, maxPages, reviewsPerPage)
		}
		var batch []struct {
			Body        string `json:"body"`
			CommitID    string `json:"commit_id"`
			State       string `json:"state"`
			SubmittedAt string `json:"submitted_at"`
			User        struct {
				Login string `json:"login"`
				Type  string `json:"type"`
			} `json:"user"`
		}
		path := fmt.Sprintf("/repos/%s/%s/pulls/%d/reviews?per_page=%d&page=%d", owner, repo, number, reviewsPerPage, page)
		if err := t.Call(ctx, http.MethodGet, path, nil, &batch); err != nil {
			return nil, err
		}
		for _, node := range batch {
			out = append(out, SubmittedReview{
				CommitSHA:   node.CommitID,
				Body:        node.Body,
				ByViewer:    viewer != "" && node.User.Login == viewer,
				Author:      node.User.Login,
				Bot:         node.User.Type == accountBot,
				State:       node.State,
				SubmittedAt: node.SubmittedAt,
			})
		}
		if len(batch) < reviewsPerPage {
			return out, nil
		}
	}
}
