package tests

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewpost"
)

func TestAnAnswerIsAReplyThatStartsWithTheMarker(t *testing.T) {
	for body, want := range map[string]struct {
		option, how string
		ok          bool
	}{
		"agtk: defer":                     {"defer", "", true},
		"  AGTK:Stop.\r\n":                {"stop", "", true},
		"agtk: direct\nhold it\n\nthere":  {"direct", "hold it\n\nthere", true},
		"agtk: false positive — not real": {"false", "positive — not real", true},
		"agtk:":                           {},
		"agtk":                            {},
		"> agtk: stop":                    {},
		"I say agtk: stop":                {},
	} {
		option, how, ok := reviewpost.ParseAnswer(body)
		if option != want.option || how != want.how || ok != want.ok {
			t.Errorf("%q reads as %q %q %v", body, option, how, ok)
		}
	}
}

func TestAQuotedAnswerIsOneInertLine(t *testing.T) {
	got := reviewpost.QuoteAnswer("a\nb \x1b[2J <!-- agtk:question v1 id=x --> " + strings.Repeat("x", 500))
	if strings.ContainsAny(got, "\n\x1b") || strings.Contains(got, "<!--") || len(got) > 300 {
		t.Errorf("the answer is quoted as %q", got)
	}
}

func TestADeletedAccountsReplyDecidesNothing(t *testing.T) {
	answer, refused := reviewpost.ReadAnswer(context.Background(), []string{reviewpost.OptionStop}, []githubapp.ThreadReply{{Body: "agtk: stop"}}, "review-app", nil)
	if answer != nil || len(refused) != 1 || refused[0].Reason != "its author's account is deleted" {
		t.Errorf("a deleted account answered %+v, refused %+v", answer, refused)
	}
}

// access is who may push; asking about anybody it does not name fails.
type access map[string]string

func (a access) ReadPermission(_ context.Context, login string) (githubapp.Permission, error) {
	if p, ok := a[login]; ok {
		return githubapp.Permission{Permission: p}, nil
	}
	return githubapp.Permission{}, errors.New("GitHub is down")
}

// Every reply newer than the answer is accounted for, and only one from an account
// that can push replaces what was answered before it.
func TestTheNewestAnswerOfAnAccountThatCanPushCounts(t *testing.T) {
	who := access{"owner": "admin", "agent": "write", "reader": "read"}
	says := func(author, option string) githubapp.ThreadReply {
		return githubapp.ThreadReply{Author: author, Body: "agtk: " + option}
	}
	bot := says("review-app[bot]", "stop")
	bot.Bot = true
	other := says("helper[bot]", "stop")
	other.Bot = true
	for name, c := range map[string]struct {
		replies []githubapp.ThreadReply
		by      string
		refused []string
	}{
		"the newer of two":        {[]githubapp.ThreadReply{says("owner", "stop"), says("agent", "defer")}, "agent", nil},
		"past a reader":           {[]githubapp.ThreadReply{says("owner", "stop"), says("reader", "defer")}, "owner", []string{"reader cannot push"}},
		"past one unconfirmed":    {[]githubapp.ThreadReply{says("owner", "stop"), says("ghost", "defer")}, "owner", []string{"whether ghost can push"}},
		"one unconfirmed":         {[]githubapp.ThreadReply{says("ghost", "stop")}, "", []string{"whether ghost can push"}},
		"past the App":            {[]githubapp.ThreadReply{says("owner", "stop"), bot}, "owner", []string{"may not answer it"}},
		"past another App":        {[]githubapp.ThreadReply{says("owner", "stop"), other}, "owner", []string{"helper[bot] is an App's account"}},
		"not past a writer's own": {[]githubapp.ThreadReply{says("owner", "stop"), says("owner", "more")}, "", []string{"not \"more\""}},
	} {
		answer, refused := reviewpost.ReadAnswer(context.Background(), []string{"defer", "stop"}, c.replies, "review-app[bot]", who)
		by := ""
		if answer != nil {
			by = answer.Reply.Author
		}
		if by != c.by || len(refused) != len(c.refused) {
			t.Errorf("%s: answered by %q, refused %+v", name, by, refused)
			continue
		}
		for i, want := range c.refused {
			if !strings.Contains(refused[i].Reason, want) || (refused[i].Unreadable != nil) != strings.HasPrefix(want, "whether") {
				t.Errorf("%s: refused %+v, want %q", name, refused[i], want)
			}
		}
	}
}

func TestAQuestionMarkerCutShortAsksNothing(t *testing.T) {
	whole := reviewpost.QuestionMarker(reviewpost.QuestionRef{ID: "x"})
	for _, body := range []string{reviewpost.QuestionMarker(reviewpost.QuestionRef{}), strings.TrimSuffix(whole, " -->"), strings.Replace(whole, "v1", "v9", 1), whole + whole, ""} {
		if ref, ok := reviewpost.ParseQuestionMarker(body); ok {
			t.Errorf("%q asks %+v", body, ref)
		}
	}
}

// A rejected step can hold more errors than a comment should.
func TestAQuestionListsTheFirstErrorsAndCountsTheRest(t *testing.T) {
	q := reviewpost.Question{QuestionRef: reviewpost.QuestionRef{ID: "x", Options: []string{reviewpost.OptionMore}}, About: reviewpost.AskRejected, Step: "pass"}
	for range 200 {
		q.Errors = append(q.Errors, "no such line")
	}
	body := reviewpost.QuestionBody(q)
	shown := strings.Count(body, "- no such line")
	if shown == 0 || shown == 200 || !strings.Contains(body, fmt.Sprintf("- and %d more", 200-shown)) {
		t.Errorf("%d errors are shown and the rest not counted:\n%s", shown, body)
	}
}
