package githubapp

import "testing"

// The thread's line is its root comment's, and a comment on no thread refuses
// the whole list.
func TestJoinThreadComments(t *testing.T) {
	nodes := []ccrThreadNode{{Path: "a.go", CommentIDs: []int64{1, 2}}}
	comments := map[int64]prComment{1: {ID: 1, Line: 4}, 2: {ID: 2, Line: 9}}

	threads, err := joinThreadComments(nodes, comments)
	if err != nil || len(threads) != 1 || threads[0].Line != 4 || len(threads[0].Comments) != 2 {
		t.Fatalf("joined %+v, %v", threads, err)
	}
	comments[3] = prComment{ID: 3}
	if threads, err := joinThreadComments(nodes, comments); err == nil || threads != nil {
		t.Errorf("a comment on no thread gave %+v, %v", threads, err)
	}
}
