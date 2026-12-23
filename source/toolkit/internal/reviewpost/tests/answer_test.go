package tests

import (
	"context"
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

// GraphQL names the App by its slug and REST with a suffix. A user may hold the
// slug as a login, so the account's type decides with it.
func TestTheAppsQuestionIsKnownInBothFormsOfItsLogin(t *testing.T) {
	for _, c := range []struct {
		root string
		bot  bool
		app  string
		want bool
	}{
		{"agtk-code-review", true, "agtk-code-review[bot]", true},
		{"agtk-code-review[bot]", true, "agtk-code-review", true},
		{"agtk-code-review", false, "agtk-code-review[bot]", false},
		{"other", true, "agtk-code-review", false},
		{"", true, "", false},
	} {
		thread := githubapp.AnsweredThread{ReviewThread: githubapp.ReviewThread{RootAuthor: c.root}, RootBot: c.bot}
		if got := reviewpost.AskedByApp(thread, c.app); got != c.want {
			t.Errorf("root %q (bot %v) against %q: %v", c.root, c.bot, c.app, got)
		}
	}
}

func TestADeletedAccountsReplyDecidesNothing(t *testing.T) {
	ref := reviewpost.QuestionRef{Options: []string{reviewpost.OptionStop}}
	thread := githubapp.AnsweredThread{Replies: []githubapp.ThreadReply{{Body: "agtk: stop"}}}
	answer, refused := reviewpost.ReadAnswer(context.Background(), ref, thread, "review-app", nil)
	if answer != nil || len(refused) != 1 || refused[0].Reason != "its author's account is deleted" {
		t.Errorf("a deleted account answered %+v, refused %+v", answer, refused)
	}
}

func TestAQuestionMarkerCutShortAsksNothing(t *testing.T) {
	whole := reviewpost.QuestionMarker(reviewpost.QuestionRef{ID: "x", About: reviewpost.AskBug})
	for _, body := range []string{strings.TrimSuffix(whole, " -->"), strings.Replace(whole, "v1", "v9", 1), whole + whole, ""} {
		if ref, ok := reviewpost.ParseQuestionMarker(body); ok {
			t.Errorf("%q asks %+v", body, ref)
		}
	}
}

// A rejected step can hold more errors than a comment should.
func TestAQuestionListsTheFirstErrorsAndCountsTheRest(t *testing.T) {
	q := reviewpost.Question{QuestionRef: reviewpost.QuestionRef{ID: "x", About: reviewpost.AskRejected, Step: "pass", Options: []string{reviewpost.OptionMore}}}
	for range 200 {
		q.Errors = append(q.Errors, "no such line")
	}
	body := reviewpost.QuestionBody(q)
	shown := strings.Count(body, "- no such line")
	if shown == 0 || shown == 200 || !strings.Contains(body, fmt.Sprintf("- and %d more", 200-shown)) {
		t.Errorf("%d errors are shown and the rest not counted:\n%s", shown, body)
	}
}
