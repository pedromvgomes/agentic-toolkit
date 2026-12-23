package tests

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewpost"
)

// A question is open until an answer it offers comes from an account that can push,
// as it is for `ask` and `answers`.
func TestAQuestionIsOpenUntilAnAnswerCounts(t *testing.T) {
	body := reviewpost.QuestionMarker(reviewpost.QuestionRef{ID: "0123456789ab.3", About: reviewpost.AskBug, Finding: "0123456789ab", Pass: 3,
		Options: []string{"defer", "stop"}})
	read := errors.New("no")
	for name, c := range map[string]struct {
		body, who, reply string
		resolved         bool
		fail             error
		want             bool
	}{
		"nobody replied":               {body: body, who: "review-app", want: true},
		"an answer":                    {body: body, who: "owner", reply: "agtk: stop"},
		"a stranger's answer":          {body: body, who: "reader", reply: "agtk: stop", want: true},
		"a reply that answers nothing": {body: body, who: "owner", reply: "I would stop", want: true},
		"an option it does not offer":  {body: body, who: "owner", reply: "agtk: cleared", want: true},
		"replies that cannot be read":  {body: body, who: "owner", reply: "agtk: stop", fail: read, want: true},
		"resolved":                     {body: body, who: "review-app", resolved: true},
		"a thread that asks nothing":   {body: "a finding", who: "review-app"},
	} {
		thread := githubapp.ReviewThread{Body: c.body, RootAuthor: "review-app", LastAuthor: c.who, Resolved: c.resolved}
		replies := func() ([]githubapp.AnsweredThread, error) {
			other := githubapp.AnsweredThread{ReviewThread: githubapp.ReviewThread{Body: "another", RootAuthor: "review-app"},
				Replies: []githubapp.ThreadReply{{Author: "owner", Body: "agtk: stop"}}}
			return []githubapp.AnsweredThread{other, {ReviewThread: thread, Replies: []githubapp.ThreadReply{{Author: c.who, Body: c.reply}}}}, c.fail
		}
		if got := reviewpost.OpenQuestion(context.Background(), thread, replies, ownerWrites{}); got != c.want {
			t.Errorf("%s: open is %v, want %v", name, got, c.want)
		}
	}
}

// ownerWrites is a repository only its owner can push to.
type ownerWrites struct{}

func (ownerWrites) ReadPermission(_ context.Context, login string) (githubapp.Permission, error) {
	return githubapp.Permission{Permission: map[bool]string{true: "admin", false: "read"}[login == "owner"]}, nil
}

// A long history is there to open, and does not push the options out of sight.
func TestAQuestionFoldsALongHistory(t *testing.T) {
	for tried, folded := range map[int]bool{1: false, 3: false, 4: true} {
		body := reviewpost.QuestionBody(reviewpost.Question{QuestionRef: reviewpost.QuestionRef{ID: "0123456789ab.3", About: reviewpost.AskBug,
			Finding: "0123456789ab", Options: []string{"defer"}}, Tried: make([]reviewpost.Attempt, tried)})
		end, options := strings.Index(body, "</details>"), strings.Index(body, "To decide, reply")
		if !strings.Contains(body, "What was tried:") || strings.Contains(body, "<details>") != folded || (end >= 0) != folded || end > options {
			t.Errorf("%d attempts, folded %v:\n%s", tried, folded, body)
		}
	}
}
