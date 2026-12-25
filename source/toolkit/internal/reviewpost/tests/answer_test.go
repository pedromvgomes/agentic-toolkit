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

// flaky fails the first read of each account and then answers as access does, or
// with a 404 for an account access does not name.
type flaky struct {
	access
	reads map[string]int
}

func (f flaky) ReadPermission(ctx context.Context, login string) (githubapp.Permission, error) {
	login = strings.ToLower(login)
	f.reads[login]++
	if f.reads[login] == 1 {
		return githubapp.Permission{}, errors.New("GitHub is down")
	}
	if _, ok := f.access[login]; !ok {
		return githubapp.Permission{}, fmt.Errorf("%w: %s", githubapp.ErrNotFound, login)
	}
	return f.access.ReadPermission(ctx, login)
}

// An answer about an account is kept, a 404 included, and a failed read is not one.
func TestAnAccountsPermissionIsReadUntilItIsAnswered(t *testing.T) {
	who := flaky{access{"reader": "read"}, map[string]int{}}
	perms := reviewpost.ReadPermissionsOnce(who)
	for _, login := range []string{"reader", "stranger"} {
		var replies []githubapp.ThreadReply
		for range 50 {
			replies = append(replies, githubapp.ThreadReply{Author: login, Body: "agtk: stop"}, githubapp.ThreadReply{Author: strings.ToUpper(login), Body: "agtk: stop"})
		}
		replies = append(replies, githubapp.ThreadReply{Author: login, Body: "agtk: stop"})
		_, refused := reviewpost.ReadAnswer(context.Background(), []string{reviewpost.OptionStop}, replies, "review-app", perms)
		if who.reads[login] != 2 {
			t.Errorf("%s: %d reads, want the failed one and the one that was answered", login, who.reads[login])
		}
		if len(refused) != 101 || refused[0].Unreadable == nil {
			t.Fatalf("%s: refused %d replies, the first with %v", login, len(refused), refused[0].Unreadable)
		}
		for _, r := range refused[1:] {
			if r.Unreadable != nil || !strings.Contains(r.Reason, "cannot push") {
				t.Fatalf("%s: a kept answer reads as %+v", login, r)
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

func TestAQuestionIsNotAskedAfterItself(t *testing.T) {
	first, second := reviewpost.QuestionRef{Pass: 1}, reviewpost.QuestionRef{Pass: 2}
	early, late := githubapp.AnsweredThread{CreatedAt: "2026-01-01T00:00:00Z"}, githubapp.AnsweredThread{CreatedAt: "2026-01-02T00:00:00Z"}
	for name, c := range map[string]struct {
		a, b     reviewpost.QuestionRef
		on, than githubapp.AnsweredThread
		want     bool
	}{
		"itself":                        {first, first, early, early, false},
		"a later pass at the same time": {second, first, early, early, true},
		"a later thread":                {first, second, late, early, true},
		"an earlier thread":             {second, first, early, late, false},
	} {
		if got := reviewpost.AskedAfter(c.a, c.on, c.b, c.than); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}
