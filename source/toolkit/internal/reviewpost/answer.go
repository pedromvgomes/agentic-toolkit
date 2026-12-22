package reviewpost

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
)

// answerPrefix opens a reply that answers a question.
const answerPrefix = "agtk:"

// ParseAnswer reads body as an answer, "agtk: <option>" and whatever follows
// the option, and is false when it does not start as one. The option is
// whatever word was written, offered or not.
func ParseAnswer(body string) (option, how string, ok bool) {
	body = strings.TrimSpace(body)
	if len(body) < len(answerPrefix) || !strings.EqualFold(body[:len(answerPrefix)], answerPrefix) {
		return "", "", false
	}
	rest := strings.TrimSpace(body[len(answerPrefix):])
	word := rest
	if n := strings.IndexFunc(rest, func(r rune) bool { return r == ' ' || r == '\t' || r == '\r' || r == '\n' }); n >= 0 {
		word, how = rest[:n], strings.TrimSpace(rest[n:])
	}
	option = strings.ToLower(strings.TrimRight(word, ".,:;!"))
	return option, how, option != ""
}

// PermissionReader reads an account's access to the repository.
type PermissionReader interface {
	ReadPermission(ctx context.Context, login string) (githubapp.Permission, error)
}

// Answer is what a question's thread says its owner decided.
type Answer struct {
	Option string
	// How is what follows the option. It is somebody's text, to be read as
	// data and neutralised where it is printed.
	How   string
	Reply githubapp.ThreadReply
}

// RefusedReply is a reply written as an answer that decides nothing.
type RefusedReply struct {
	Reply  githubapp.ThreadReply
	Reason string
	// Unreadable is the failed read of the author's permission, when that is
	// why.
	Unreadable error
}

// ReadAnswer is the newest answer on a question's thread from an account that
// can push to the repository, and every newer reply that was refused. The
// answer is nil when no reply counts. app is the review App's login, and empty
// when it is not known.
//
// A reply from the App, or from an account that cannot push, is passed over: an
// older answer stands whatever such an account writes after it. One from an
// account that can push replaces every answer before it even when it names no
// option the question offered, and so does one whose author's permission cannot
// be read: acting on the older one could act on an answer its owner took back.
func ReadAnswer(ctx context.Context, ref QuestionRef, thread githubapp.AnsweredThread, app string, perms PermissionReader) (*Answer, []RefusedReply) {
	var refused []RefusedReply
	for _, reply := range slices.Backward(thread.Replies) {
		option, how, ok := ParseAnswer(reply.Body)
		if !ok {
			continue
		}
		refuse := func(format string, args ...any) {
			refused = append(refused, RefusedReply{Reply: reply, Reason: fmt.Sprintf(format, args...)})
		}
		switch {
		case reply.ByViewer || reply.Bot && githubapp.SameLogin(reply.Author, app):
			refuse("the review App asks the question and may not answer it")
			continue
		case reply.Bot:
			refuse("%s is an App's account, and only a user's can answer", reply.Author)
			continue
		case reply.Author == "":
			refuse("its author's account is deleted")
			continue
		}
		perm, err := perms.ReadPermission(ctx, reply.Author)
		switch {
		case errors.Is(err, githubapp.ErrNotFound) || err == nil && !perm.CanWrite():
			refuse("%s cannot push to the repository", reply.Author)
			continue
		case err != nil:
			refuse("whether %s can push to the repository could not be read", reply.Author)
			refused[len(refused)-1].Unreadable = err
			return nil, refused
		case !slices.Contains(ref.Options, option):
			refuse("the question offers %s, not %s", strings.Join(ref.Options, ", "), QuoteAnswer(option))
			return nil, refused
		case option == OptionDirect && how == "":
			refuse("a direction says how to fix the bug, after `agtk: direct`")
			return nil, refused
		}
		return &Answer{Option: option, How: how, Reply: reply}, refused
	}
	return nil, refused
}

// quotedAnswer bounds an answer's text where it is printed.
const quotedAnswer = 200

// QuoteAnswer is text somebody wrote in an answer as one quoted line: clipped,
// with no line break, control character or HTML comment of its own.
func QuoteAnswer(s string) string {
	return strconv.QuoteToGraphic(oneLine(s, quotedAnswer))
}

// AskedAfter reports whether question a, on thread on, was asked after b, on
// thread than. The pass each names only settles a tie: a ledger lost to a
// rewritten history starts its passes at 1 again.
func AskedAfter(a QuestionRef, on githubapp.AnsweredThread, b QuestionRef, than githubapp.AnsweredThread) bool {
	return cmp.Or(cmp.Compare(on.CreatedAt, than.CreatedAt), cmp.Compare(a.Pass, b.Pass)) > 0
}

// AskedByApp reports whether the review App opened thread. app is the App's
// login for a reader whose credential is a token, which no ByViewer speaks for.
// The account's type is held as well as its login: a user can hold the App's
// slug as their own.
func AskedByApp(thread githubapp.AnsweredThread, app string) bool {
	return thread.ByViewer || thread.RootBot && githubapp.SameLogin(thread.RootAuthor, app)
}
