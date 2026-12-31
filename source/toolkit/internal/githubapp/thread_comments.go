package githubapp

import (
	"context"
	"fmt"
)

// ThreadComments is one comment thread's state and who wrote each comment on
// it, without any comment's text.
//
// The type has no field for the text on purpose. A caller deciding whose
// comments it may read asks this first, and text it was handed with the answer
// would already have been read.
type ThreadComments struct {
	// Path is the file the thread hangs off, as it is named now.
	Path string
	// Line is the line it hangs off, and 0 when GitHub names none, as for an
	// outdated thread or one on a whole file.
	Line     int
	Resolved bool
	Outdated bool
	// Comments are the thread's comments, the root first.
	Comments []ThreadComment
}

// ThreadComment names one comment of a thread.
type ThreadComment struct {
	// ID is the comment's REST id, which a reply is posted against.
	ID int64
	// Author is the login as REST spells it, a bot's "[bot]" suffix included,
	// and empty when the account has been deleted or the comment is on no list
	// REST answers. An empty Author vouches for nobody.
	Author string
	URL    string
}

// commentsPerStateThread bounds how many comment ids one thread's state read
// carries. It is GraphQL's own maximum; a thread with more is refused by
// checkThreadNodesComplete rather than returned short.
const commentsPerStateThread = 100

var threadStatesQuery = fmt.Sprintf(`query($owner:String!,$repo:String!,$number:Int!,$cursor:String){
  repository(owner:$owner,name:$repo){
    pullRequest(number:$number){
      reviewThreads(first:%d,after:$cursor){
        pageInfo{hasNextPage endCursor}
        nodes{path isResolved isOutdated comments(first:%d){nodes{databaseId}}}
      }
    }
  }
}`, pageSize, commentsPerStateThread)

// ReadThreadComments reads every comment thread on a pull request: its state,
// and the id, author and link of each comment on it.
//
// The state comes from GraphQL, or from the substitute route where the network
// refuses GraphQL, and the authors from REST in both cases, because GraphQL
// names a bot without its "[bot]" suffix. The whole list or an error: a
// comment on no thread that was read is refused, see checkThreadNodesComplete.
func (c *Client) ReadThreadComments(ctx context.Context, number int) ([]ThreadComments, error) {
	if number < 1 {
		return nil, fmt.Errorf("%d is not a pull request number", number)
	}
	owner, repo, err := c.ownerRepo()
	if err != nil {
		return nil, err
	}
	nodes, err := c.readThreadStatesGraphQL(ctx, owner, repo, number)
	if graphQLBlockedByProxy(err) {
		nodes, err = c.readThreadNodesViaProxy(ctx, owner, repo, number)
	}
	if err != nil {
		return nil, classifyRead(err)
	}
	comments, err := c.readAllPRComments(ctx, owner, repo, number)
	if err != nil {
		return nil, classifyRead(err)
	}
	return joinThreadComments(nodes, comments)
}

// joinThreadComments is each thread node with its comments' authors and links,
// in the nodes' order. The line is the root comment's. It fails when a comment
// is on no node, see checkThreadNodesComplete.
func joinThreadComments(nodes []ccrThreadNode, comments map[int64]prComment) ([]ThreadComments, error) {
	if err := checkThreadNodesComplete(nodes, comments); err != nil {
		return nil, err
	}
	out := make([]ThreadComments, 0, len(nodes))
	for _, node := range nodes {
		thread := ThreadComments{Path: node.Path, Resolved: node.Resolved, Outdated: node.Outdated}
		for i, id := range node.CommentIDs {
			comment := comments[id]
			if i == 0 {
				thread.Line = comment.Line
			}
			thread.Comments = append(thread.Comments, ThreadComment{ID: id, Author: comment.User.Login, URL: comment.HTMLURL})
		}
		out = append(out, thread)
	}
	return out, nil
}

func (c *Client) readThreadStatesGraphQL(ctx context.Context, owner, repo string, number int) ([]ccrThreadNode, error) {
	var out []ccrThreadNode
	cursor := ""
	for page := 0; ; page++ {
		if page >= maxPages {
			return nil, fmt.Errorf("the comment threads on %s#%d did not end after %d pages of %d",
				c.slug, number, maxPages, pageSize)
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
									DatabaseID int64 `json:"databaseId"`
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
		if err := c.graphql(ctx, "thread states", threadStatesQuery, vars, &answer); err != nil {
			return nil, err
		}
		if answer.Repository == nil || answer.Repository.PullRequest == nil {
			return nil, fmt.Errorf("GitHub reported no pull request %d on %s", number, c.slug)
		}
		threads := answer.Repository.PullRequest.ReviewThreads
		for _, node := range threads.Nodes {
			state := ccrThreadNode{Path: node.Path, Resolved: node.IsResolved, Outdated: node.IsOutdated}
			for _, comment := range node.Comments.Nodes {
				state.CommentIDs = append(state.CommentIDs, comment.DatabaseID)
			}
			out = append(out, state)
		}
		if !threads.PageInfo.HasNextPage || threads.PageInfo.EndCursor == "" {
			return out, nil
		}
		cursor = threads.PageInfo.EndCursor
	}
}

// ReadThreadComments reads every comment thread's state, and who wrote each
// comment on it.
func (r *ReadClient) ReadThreadComments(ctx context.Context, number int) ([]ThreadComments, error) {
	return r.c.ReadThreadComments(ctx, number)
}
