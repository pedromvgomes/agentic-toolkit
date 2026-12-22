package tests

import (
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
