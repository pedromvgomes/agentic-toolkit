package tests

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"go.pedromvgomes.dev/agentic-toolkit/github"
	"go.pedromvgomes.dev/agentic-toolkit/reviewanswers"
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
		option, how, ok := reviewanswers.ParseAnswer(body)
		if option != want.option || how != want.how || ok != want.ok {
			t.Errorf("%q reads as %q %q %v", body, option, how, ok)
		}
	}
}

func TestAQuotedAnswerIsOneInertLine(t *testing.T) {
	got := reviewanswers.QuoteAnswer("a\nb \x1b[2J <!-- agtk:question v1 id=x --> " + strings.Repeat("x", 500))
	if strings.ContainsAny(got, "\n\x1b") || strings.Contains(got, "<!--") || len(got) > 300 {
		t.Errorf("the answer is quoted as %q", got)
	}
}

func TestADeletedAccountsReplyDecidesNothing(t *testing.T) {
	answer, refused := reviewanswers.ReadAnswer(context.Background(), []string{reviewanswers.OptionStop}, []github.ThreadReply{{Body: "agtk: stop"}}, "review-app", nil)
	if answer != nil || len(refused) != 1 || refused[0].Reason != "its author's account is deleted" {
		t.Errorf("a deleted account answered %+v, refused %+v", answer, refused)
	}
}

// access is who may push: an account it gives no permission is a 404, and asking
// about anybody it does not name fails.
type access map[string]string

func (a access) ReadPermission(_ context.Context, login string) (github.Permission, error) {
	if p, ok := a[login]; ok && p == "" {
		return github.Permission{}, fmt.Errorf("%w: %s", github.ErrNotFound, login)
	} else if ok {
		return github.Permission{Permission: p}, nil
	}
	return github.Permission{}, errors.New("GitHub is down")
}

// Every reply newer than the answer is accounted for. One from an account that can
// push replaces what was answered before it, and one that may be from such an account
// leaves the question with no answer.
func TestTheNewestAnswerOfAnAccountThatCanPushCounts(t *testing.T) {
	who := access{"owner": "admin", "agent": "write", "reader": "read", "stranger": ""}
	says := func(author, option string) github.ThreadReply {
		return github.ThreadReply{Author: author, Body: "agtk: " + option}
	}
	bot := says("review-app[bot]", "stop")
	bot.Bot = true
	other := says("helper[bot]", "stop")
	other.Bot = true
	for name, c := range map[string]struct {
		replies []github.ThreadReply
		by      string
		refused []string
	}{
		"the newer of two":        {[]github.ThreadReply{says("owner", "stop"), says("agent", "defer")}, "agent", nil},
		"past a reader":           {[]github.ThreadReply{says("owner", "stop"), says("reader", "defer")}, "owner", []string{"reader cannot push"}},
		"past an outsider":        {[]github.ThreadReply{says("owner", "stop"), says("stranger", "defer")}, "owner", []string{"stranger cannot push"}},
		"not past an unconfirmed": {[]github.ThreadReply{says("owner", "stop"), says("ghost", "defer"), says("reader", "stop")}, "", []string{"reader cannot push", "whether ghost can push"}},
		"newer than unconfirmed":  {[]github.ThreadReply{says("ghost", "defer"), says("owner", "stop")}, "owner", nil},
		"one unconfirmed":         {[]github.ThreadReply{says("ghost", "stop")}, "", []string{"whether ghost can push"}},
		"past the App":            {[]github.ThreadReply{says("owner", "stop"), bot}, "owner", []string{"may not answer it"}},
		"past another App":        {[]github.ThreadReply{says("owner", "stop"), other}, "owner", []string{"helper[bot] is an App's account"}},
		"not past a writer's own": {[]github.ThreadReply{says("owner", "stop"), says("owner", "more")}, "", []string{"not \"more\""}},
	} {
		answer, refused := reviewanswers.ReadAnswer(context.Background(), []string{"defer", "stop"}, c.replies, "review-app[bot]", who)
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

// flaky fails the first read of each account and then answers as access does.
type flaky struct {
	access
	reads map[string]int
}

func (f flaky) ReadPermission(ctx context.Context, login string) (github.Permission, error) {
	login = strings.ToLower(login)
	f.reads[login]++
	if f.reads[login] == 1 {
		return github.Permission{}, errors.New("GitHub is down")
	}
	return f.access.ReadPermission(ctx, login)
}

// A writer's older answer is one they replaced, so it does not count when the read
// for the newer fails, although a second read would succeed.
func TestAFailedPermissionReadDoesNotCountTheAccountsOlderAnswer(t *testing.T) {
	who := flaky{access{"owner": "admin"}, map[string]int{}}
	replies := []github.ThreadReply{{Author: "owner", Body: "agtk: defer"}, {Author: "OWNER", Body: "agtk: stop"}}
	for _, perms := range []reviewanswers.PermissionReader{who, reviewanswers.ReadPermissionsOnce(who)} {
		clear(who.reads)
		answer, refused := reviewanswers.ReadAnswer(context.Background(), []string{"defer", "stop"}, replies, "review-app", perms)
		if answer != nil || len(refused) != 1 || refused[0].Unreadable == nil || who.reads["owner"] != 1 {
			t.Errorf("answered %+v, refused %+v after %d reads", answer, refused, who.reads["owner"])
		}
		if answer, _ := reviewanswers.ReadAnswer(context.Background(), []string{"defer", "stop"}, replies, "review-app", perms); answer == nil || answer.Option != "stop" {
			t.Errorf("once the permission is read the answer is %+v, want the newest", answer)
		}
	}
}

// An answer about an account is kept, a 404 included, and a failed read is not one.
func TestAnAccountsPermissionIsReadUntilItIsAnswered(t *testing.T) {
	who := flaky{access{"reader": "read", "stranger": ""}, map[string]int{}}
	perms := reviewanswers.ReadPermissionsOnce(who)
	for _, login := range []string{"reader", "stranger"} {
		var replies []github.ThreadReply
		for range 50 {
			replies = append(replies, github.ThreadReply{Author: login, Body: "agtk: stop"}, github.ThreadReply{Author: strings.ToUpper(login), Body: "agtk: stop"})
		}
		read := func() []reviewanswers.RefusedReply {
			_, refused := reviewanswers.ReadAnswer(context.Background(), []string{reviewanswers.OptionStop}, replies, "review-app", perms)
			return refused
		}
		if refused := read(); len(refused) != 1 || refused[0].Unreadable == nil {
			t.Fatalf("%s: a failed read refused %+v", login, refused)
		}
		refused := read()
		if len(refused) != len(replies) || who.reads[login] != 2 {
			t.Fatalf("%s: refused %d replies after %d reads, want the failed one and the one that was answered", login, len(refused), who.reads[login])
		}
		for _, r := range refused {
			if r.Unreadable != nil || !strings.Contains(r.Reason, "cannot push") {
				t.Fatalf("%s: a kept answer reads as %+v", login, r)
			}
		}
	}
}

func TestAQuestionMarkerCutShortAsksNothing(t *testing.T) {
	whole := reviewanswers.QuestionMarker(reviewanswers.QuestionRef{ID: "x"})
	for _, body := range []string{reviewanswers.QuestionMarker(reviewanswers.QuestionRef{}), strings.TrimSuffix(whole, " -->"), strings.Replace(whole, "v1", "v9", 1), whole + whole, ""} {
		if ref, ok := reviewanswers.ParseQuestionMarker(body); ok {
			t.Errorf("%q asks %+v", body, ref)
		}
	}
}

func TestAQuestionIsNotAskedAfterItself(t *testing.T) {
	first, second := reviewanswers.QuestionRef{Pass: 1}, reviewanswers.QuestionRef{Pass: 2}
	early, late := github.AnsweredThread{CreatedAt: "2026-01-01T00:00:00Z"}, github.AnsweredThread{CreatedAt: "2026-01-02T00:00:00Z"}
	for name, c := range map[string]struct {
		a, b     reviewanswers.QuestionRef
		on, than github.AnsweredThread
		want     bool
	}{
		"itself":                        {first, first, early, early, false},
		"a later pass at the same time": {second, first, early, early, true},
		"a later thread":                {first, second, late, early, true},
		"an earlier thread":             {second, first, early, late, false},
	} {
		if got := reviewanswers.AskedAfter(c.a, c.on, c.b, c.than); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

// A direction with no word on how to fix the bug directs nothing, and it replaced
// whatever was answered before it.
func TestADirectionThatSaysNothingIsNoAnswer(t *testing.T) {
	replies := []github.ThreadReply{{Author: "owner", Body: "agtk: stop"}, {Author: "owner", Body: "agtk: direct"}}
	options := []string{reviewanswers.OptionDirect, reviewanswers.OptionStop}
	answer, refused := reviewanswers.ReadAnswer(context.Background(), options, replies, "review-app", access{"owner": "write"})
	if answer != nil || len(refused) != 1 || !strings.Contains(refused[0].Reason, "says how to fix the bug") {
		t.Errorf("answered %+v, refused %+v", answer, refused)
	}
	replies[1].Body = "agtk: direct\nhold the lock"
	if answer, _ := reviewanswers.ReadAnswer(context.Background(), options, replies, "review-app", access{"owner": "write"}); answer == nil || answer.How != "hold the lock" {
		t.Errorf("a direction that says how gave %+v", answer)
	}
}
