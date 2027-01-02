package github

import (
	"context"
	"fmt"
)

// ReviewThread is one comment thread on a pull request, as GitHub reports it.
//
// Read over GraphQL rather than REST because two of its fields have no
// REST answer: the comments endpoint reports `position: null` for a comment
// whose code has moved and says nothing at all about resolution, so it cannot
// tell an outdated thread from a resolved one — and those two states oblige
// opposite things.
type ReviewThread struct {
	// ID is the id of the comment that opened the thread, the same over GraphQL and
	// REST. Set by ReadReviewThreads, and zero in an AnsweredThread.
	ID int64
	// Path is the file the thread hangs off, as it is named now.
	Path string
	// Resolved reports that somebody read this thread and closed it.
	Resolved bool
	// Outdated reports that the code the thread hangs off has moved, which is
	// what makes GitHub collapse it out of sight.
	Outdated bool
	// Body is the thread's first comment — the one that opened it. A reply is
	// written by whoever replied, so identity is read from the root or from
	// nowhere.
	//
	// The comment's markdown source, which is what GitHub stores and what it
	// answers `body` with. A fingerprint marker is an HTML comment, so it is
	// present in the source and absent from anything rendered: reading
	// `bodyHTML` instead would return a document the marker had been rendered
	// out of, and every finding would look new.
	Body string
	// ByViewer reports whether this installation wrote that first comment.
	// A fingerprint marker in a comment somebody else wrote is a claim about
	// identity from an author who does not hold it.
	ByViewer bool
	// RootAuthor is the login of whoever wrote that first comment, and empty
	// when that account has been deleted. It names an account and is never
	// evidence of ByViewer: ByViewer is what GitHub says about the viewer,
	// and a reader under a credential other than the App's clears it whatever
	// RootAuthor says.
	RootAuthor string
	// RootBot reports that RootAuthor is an App's account rather than a user's.
	RootBot bool
	// LastAuthor is the login of whoever wrote the thread's latest comment —
	// the root when nobody has replied — and empty when that account has been
	// deleted. It says who spoke last, which is what tells a thread somebody
	// has answered from one still waiting on an answer. It is never evidence
	// of ByViewer: any account can be the last to comment on a thread.
	//
	// Set by ReadReviewThreads; AnsweredThread leaves it empty and carries
	// its replies instead.
	LastAuthor string
	// LastBot reports that LastAuthor is an App's account rather than a user's.
	// Set and left empty as LastAuthor is.
	LastBot bool
	// SoleAuthor reports that every comment of the thread is by the root comment's
	// author, compared by login and account type. It is false when that cannot be
	// established: a deleted account wrote one, or the thread has more comments than
	// were read. Set by ReadReviewThreads, and false in an AnsweredThread.
	SoleAuthor bool
}

// reviewThreadsQuery reads one page of a pull request's comment threads.
//
// One comment body per thread: the root is what agtk posted and therefore the
// only comment that carries a fingerprint marker agtk wrote. Asking for
// replies would fetch text no decision is made from, and enlarge a response
// that is read under a size cap. The root is also read for its author's login and type,
// and the latest comment for its author's login and type alone, under the alias latest.
// The alias authors reads who wrote each comment, without its text, for SoleAuthor.
var reviewThreadsQuery = fmt.Sprintf(`query($owner:String!,$repo:String!,$number:Int!,$cursor:String){
  repository(owner:$owner,name:$repo){
    pullRequest(number:$number){
      reviewThreads(first:%d,after:$cursor){
        pageInfo{hasNextPage endCursor}
        nodes{
          path
          isResolved
          isOutdated
          comments(first:1){nodes{fullDatabaseId body viewerDidAuthor author{login __typename}}}
          latest:comments(last:1){nodes{author{login __typename}}}
          authors:comments(first:%d){pageInfo{hasNextPage} nodes{author{login __typename}}}
        }
      }
    }
  }
}`, pageSize, CommentsPerThread)

// ReviewThreadsAsViewer reads every comment thread on a pull request.
//
// The whole list or an error. A thread list that is silently short is a
// finding whose thread was not seen and is therefore posted a second time,
// which is the failure reading threads at all exists to prevent.
//
// A GraphQL query refused specifically because it was made from inside a
// network that blocks it is read again over the substitute route that
// refusal names, rather than failed: see graphQLBlockedByProxy.
//
// It reports whether the token's account wrote each thread, which is only evidence
// of anything when the token is the App's. login answers the App's login, and is
// asked only where GitHub is read over REST, which does not say who the viewer is.
func ReviewThreadsAsViewer(ctx context.Context, t *Transport, login func(context.Context) (string, error), number int) ([]ReviewThread, error) {
	if number < 1 {
		return nil, fmt.Errorf("%d is not a pull request number", number)
	}
	owner, repo, err := t.ownerRepo()
	if err != nil {
		return nil, err
	}

	out, err := t.readReviewThreadsGraphQL(ctx, owner, repo, number)
	if graphQLBlockedByProxy(err) {
		return t.readReviewThreadsViaProxy(ctx, login, owner, repo, number)
	}
	return out, err
}

func (t *Transport) readReviewThreadsGraphQL(ctx context.Context, owner, repo string, number int) ([]ReviewThread, error) {
	var out []ReviewThread
	cursor := ""
	for page := 0; ; page++ {
		if page >= maxPages {
			return nil, fmt.Errorf("the comment threads on %s#%d did not end after %d pages of %d",
				t.slug, number, maxPages, pageSize)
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
								Nodes []struct {
									ID              int64  `json:"fullDatabaseId,string"`
									Body            string `json:"body"`
									ViewerDidAuthor bool   `json:"viewerDidAuthor"`
									// Author is null when the account has
									// been deleted.
									Author *struct {
										Login string `json:"login"`
										Type  string `json:"__typename"`
									} `json:"author"`
								} `json:"nodes"`
							} `json:"comments"`
							Latest struct {
								Nodes []struct {
									// Author is null when the account has
									// been deleted.
									Author *struct {
										Login string `json:"login"`
										Type  string `json:"__typename"`
									} `json:"author"`
								} `json:"nodes"`
							} `json:"latest"`
							Authors struct {
								PageInfo pageInfo `json:"pageInfo"`
								Nodes    []struct {
									// Author is null when the account has
									// been deleted.
									Author *struct {
										Login string `json:"login"`
										Type  string `json:"__typename"`
									} `json:"author"`
								} `json:"nodes"`
							} `json:"authors"`
						} `json:"nodes"`
					} `json:"reviewThreads"`
				} `json:"pullRequest"`
			} `json:"repository"`
		}
		vars := map[string]any{"owner": owner, "repo": repo, "number": number}
		if cursor != "" {
			vars["cursor"] = cursor
		}
		if err := t.graphql(ctx, "review threads", reviewThreadsQuery, vars, &answer); err != nil {
			return nil, err
		}
		if answer.Repository == nil || answer.Repository.PullRequest == nil {
			return nil, fmt.Errorf("GitHub reported no pull request %d on %s", number, t.slug)
		}
		threads := answer.Repository.PullRequest.ReviewThreads
		for _, node := range threads.Nodes {
			thread := ReviewThread{Path: node.Path, Resolved: node.IsResolved, Outdated: node.IsOutdated}
			if len(node.Comments.Nodes) > 0 {
				thread.ID, thread.Body = node.Comments.Nodes[0].ID, node.Comments.Nodes[0].Body
				thread.ByViewer = node.Comments.Nodes[0].ViewerDidAuthor
				if node.Comments.Nodes[0].Author != nil {
					thread.RootAuthor = node.Comments.Nodes[0].Author.Login
					thread.RootBot = node.Comments.Nodes[0].Author.Type == accountBot
				}
			}
			if len(node.Latest.Nodes) > 0 && node.Latest.Nodes[0].Author != nil {
				thread.LastAuthor = node.Latest.Nodes[0].Author.Login
				thread.LastBot = node.Latest.Nodes[0].Author.Type == accountBot
			}
			thread.SoleAuthor = thread.RootAuthor != "" && len(node.Authors.Nodes) > 0 && !node.Authors.PageInfo.HasNextPage
			for _, comment := range node.Authors.Nodes {
				if comment.Author == nil || comment.Author.Login != thread.RootAuthor || (comment.Author.Type == accountBot) != thread.RootBot {
					thread.SoleAuthor = false
				}
			}
			out = append(out, thread)
		}
		if !threads.PageInfo.HasNextPage || threads.PageInfo.EndCursor == "" {
			return out, nil
		}
		cursor = threads.PageInfo.EndCursor
	}
}

// readReviewThreadsViaProxy reads every comment thread's resolved/outdated
// state, its root comment's body and author, its latest comment's author and
// whether one account wrote it all, over the substitute route a blocked GraphQL
// query is told to use.
//
// Refused, rather than answered short, when the substitute thread list does
// not account for every comment the pull request's own paginated comment
// list reports: see checkThreadNodesComplete.
func (t *Transport) readReviewThreadsViaProxy(ctx context.Context, login func(context.Context) (string, error), owner, repo string, number int) ([]ReviewThread, error) {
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
	out := make([]ReviewThread, 0, len(nodes))
	for _, node := range nodes {
		thread := ReviewThread{Path: node.Path, Resolved: node.Resolved, Outdated: node.Outdated}
		if len(node.CommentIDs) > 0 {
			// The root is the first comment ever made on the thread; the
			// substitute route reports comment ids in that order.
			root, ok := comments[node.CommentIDs[0]]
			if !ok {
				return nil, fmt.Errorf("the thread on %s names comment %d, which is not among %s#%d's comments",
					node.Path, node.CommentIDs[0], t.slug, number)
			}
			thread.ID, thread.Body = root.ID, root.Body
			thread.ByViewer = viewer != "" && root.User.Login == viewer
			thread.RootAuthor, thread.RootBot = root.User.Login, root.User.Type == accountBot
			lastID := node.CommentIDs[len(node.CommentIDs)-1]
			last, ok := comments[lastID]
			if !ok {
				return nil, fmt.Errorf("the thread on %s names comment %d, which is not among %s#%d's comments",
					node.Path, lastID, t.slug, number)
			}
			thread.LastAuthor, thread.LastBot = last.User.Login, last.User.Type == accountBot
			thread.SoleAuthor = thread.RootAuthor != ""
			for _, id := range node.CommentIDs {
				// An id on no comment leaves an empty login, which is nobody's.
				author := comments[id].User
				if author.Login != thread.RootAuthor || (author.Type == accountBot) != thread.RootBot {
					thread.SoleAuthor = false
				}
			}
		}
		out = append(out, thread)
	}
	return out, nil
}
