package cli

import (
	"context"
	"errors"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewpost"
)

// repliesOf is a pull request's threads, in a repository only "owner" can push to.
type repliesOf struct {
	threads []githubapp.AnsweredThread
	fail    error
	reads   int
}

func (r *repliesOf) ReadAnsweredThreads(context.Context, int) ([]githubapp.AnsweredThread, error) {
	r.reads++
	return r.threads, r.fail
}

func (r *repliesOf) ReadPermission(_ context.Context, login string) (githubapp.Permission, error) {
	if login == "unreadable" {
		return githubapp.Permission{}, errors.New("bad gateway")
	}
	return githubapp.Permission{Permission: map[bool]string{true: "admin", false: "read"}[login == "owner"]}, nil
}

func openOf(r *repliesOf) (map[int]bool, error) {
	var threads []githubapp.ReviewThread
	for _, t := range r.threads {
		threads = append(threads, t.ReviewThread)
	}
	return openQuestions(context.Background(), r, 7, threads)
}

// `agtk pr wait` goes by the answers `ask` and `answers` do.
func TestAQuestionIsOpenUntilAnAnswerCounts(t *testing.T) {
	question := func(root string, bot bool, replies ...githubapp.ThreadReply) githubapp.AnsweredThread {
		return githubapp.AnsweredThread{RootBot: bot, Replies: replies, ReviewThread: githubapp.ReviewThread{RootAuthor: root,
			Body: reviewpost.QuestionMarker(reviewpost.QuestionRef{ID: "0123456789ab.3", About: reviewpost.AskBug, Finding: "0123456789ab", Pass: 3,
				Options: []string{"defer", "stop"}})}}
	}
	says := func(who, body string) githubapp.ThreadReply { return githubapp.ThreadReply{Author: who, Body: body} }
	cut, resolved := question(appLogin, true, says("owner", "agtk: defer")), question(appLogin, true)
	cut.Truncated, resolved.Resolved = true, true
	for name, c := range map[string]struct {
		thread githubapp.AnsweredThread
		open   bool
	}{
		"nobody replied":                  {question(appLogin, true), true},
		"an answer":                       {question(appLogin, true, says("owner", "agtk: stop")), false},
		"an answer, then a comment":       {question(appLogin, true, says("owner", "agtk: stop"), says("reader", "why?")), false},
		"a stranger's answer":             {question(appLogin, true, says("reader", "agtk: stop")), true},
		"a reply that answers nothing":    {question(appLogin, true, says("owner", "I would stop")), true},
		"an option it does not offer":     {question(appLogin, true, says("owner", "agtk: cleared")), true},
		"an answer on a thread cut short": {cut, true},
		"resolved":                        {resolved, false},
		"a marker a person wrote":         {question("reader", false), false},
	} {
		other := githubapp.AnsweredThread{ReviewThread: githubapp.ReviewThread{Body: "why?", RootAuthor: "alice"}}
		got, err := openOf(&repliesOf{threads: []githubapp.AnsweredThread{other, c.thread}})
		if err != nil || got[0] || got[1] != c.open {
			t.Errorf("%s: open are %v, %v, want %v", name, got, err, c.open)
		}
	}

	both := &repliesOf{threads: []githubapp.AnsweredThread{question(appLogin, true, says("owner", "agtk: stop")), question(appLogin, true)}}
	if _, err := openOf(both); err != nil || both.reads != 1 {
		t.Errorf("two questions read the replies %d times: %v", both.reads, err)
	}
	if none := (&repliesOf{threads: []githubapp.AnsweredThread{resolved}}); true {
		if got, err := openOf(none); err != nil || len(got) != 0 || none.reads != 0 {
			t.Errorf("with no open question %v are open after %d reads: %v", got, none.reads, err)
		}
	}
	if _, err := openOf(&repliesOf{threads: []githubapp.AnsweredThread{question(appLogin, true, says("unreadable", "agtk: stop"))}}); err == nil {
		t.Error("a permission that cannot be read passes for judged")
	}
	if _, err := openOf(&repliesOf{threads: []githubapp.AnsweredThread{question(appLogin, true)}, fail: errors.New("bad gateway")}); err == nil {
		t.Error("replies that cannot be read pass for judged")
	}
}
