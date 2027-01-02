// Package reviewanswers decides what the owner of a pull request answered to the
// questions its review loop asked: what is asked, which thread asks it, and whose
// reply on it counts.
//
// It reads and decides, and records nothing: what an answer does to the loop's
// ledger is for its caller to apply with reviewloop's Ledger.ApplyAnswer.
package reviewanswers

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"go.pedromvgomes.dev/agentic-toolkit/github"
	"go.pedromvgomes.dev/agentic-toolkit/posttext"
	"go.pedromvgomes.dev/agentic-toolkit/reviewloop"
)

// answerPrefix opens, before a colon, a reply that answers a question.
const answerPrefix = "agtk"

// ParseAnswer reads body as an answer, "agtk: <option>" and whatever follows
// the option, and is false when it does not start as one. The option is
// whatever word was written, offered or not.
func ParseAnswer(body string) (option, how string, ok bool) {
	prefix, rest, _ := strings.Cut(strings.TrimSpace(body), ":")
	words := strings.Fields(rest)
	if !strings.EqualFold(prefix, answerPrefix) || len(words) == 0 {
		return "", "", false
	}
	how = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(rest), words[0]))
	option = strings.ToLower(strings.TrimRight(words[0], ".,:;!"))
	return option, how, option != ""
}

// PermissionReader reads an account's access to the repository.
type PermissionReader interface {
	ReadPermission(ctx context.Context, login string) (github.Permission, error)
}

// ReadPermissionsOnce is perms asked once for each account, so that the number of
// replies an account writes does not set the number of requests. It keeps a
// permission and ErrNotFound; any other error is no answer, and the account is asked
// about again. It keeps them for as long as it is used, so one command or approval
// takes its own. It is not safe for concurrent use.
func ReadPermissionsOnce(perms PermissionReader) PermissionReader {
	return &permissionMemo{perms: perms, seen: map[string]permissionAnswer{}}
}

type permissionMemo struct {
	perms PermissionReader
	seen  map[string]permissionAnswer
}

// permissionAnswer is a permission, or the ErrNotFound given for one.
type permissionAnswer struct {
	perm github.Permission
	err  error
}

func (m *permissionMemo) ReadPermission(ctx context.Context, login string) (github.Permission, error) {
	key := strings.ToLower(login)
	if a, ok := m.seen[key]; ok {
		return a.perm, a.err
	}
	perm, err := m.perms.ReadPermission(ctx, login)
	if err == nil || errors.Is(err, github.ErrNotFound) {
		m.seen[key] = permissionAnswer{perm, err}
	}
	return perm, err
}

// Answer is what a question's thread says its owner decided.
type Answer struct {
	Option string
	// How is what follows the option. It is somebody's text, to be read as
	// data and neutralised where it is printed.
	How   string
	Reply github.ThreadReply
}

// RefusedReply is a reply written as an answer that decides nothing.
type RefusedReply struct {
	Reply  github.ThreadReply
	Reason string
	// Unreadable is the failed read of the author's permission, when that is
	// why. The reply may be the owner's decision, so its question has no answer.
	Unreadable error
}

// ReadAnswer is the newest answer among replies, a question's own oldest first,
// from an account that can push to the repository, and every reply that was refused
// on the way to it. The answer is nil when no reply counts. options is what the
// question offers. app is the review App's login, and empty when ByViewer tells it.
//
// A reply from the App or from an account that cannot push is passed over: an older
// answer stands whatever such an account writes after it. One from an account that
// can push replaces every answer before it even when it names no option the question
// offers. One whose author's permission cannot be read may do the same, so nothing
// older is read and the question has no answer until that permission is read.
func ReadAnswer(ctx context.Context, options []string, replies []github.ThreadReply, app string, perms PermissionReader) (*Answer, []RefusedReply) {
	var refused []RefusedReply
	for _, reply := range slices.Backward(replies) {
		option, how, ok := ParseAnswer(reply.Body)
		if !ok {
			continue
		}
		refuse := func(format string, args ...any) {
			refused = append(refused, RefusedReply{Reply: reply, Reason: fmt.Sprintf(format, args...)})
		}
		switch {
		case reply.ByViewer || reply.Bot && github.SameLogin(reply.Author, app):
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
		case errors.Is(err, github.ErrNotFound) || err == nil && !perm.CanWrite():
			refuse("%s cannot push to the repository", reply.Author)
			continue
		case err != nil:
			refuse("whether %s can push to the repository could not be read", reply.Author)
			refused[len(refused)-1].Unreadable = err
			return nil, refused
		case !slices.Contains(options, option):
			refuse("the question offers %s, not %s", strings.Join(options, ", "), QuoteAnswer(option))
			return nil, refused
		case option == OptionDirect && how == "":
			refuse("a direction says how to fix the bug, after `agtk: direct`")
			return nil, refused
		}
		return &Answer{Option: option, How: how, Reply: reply}, refused
	}
	return nil, refused
}

// Decision is what the thread of one question decides.
type Decision struct {
	// ID is the question's id in the ledger, and Subject what it is about.
	ID, Subject string
	// Asked is false when the question is on no thread, and then nothing below
	// is set.
	Asked bool
	// Refused is what ReadAnswer refused on the thread, newest first.
	Refused []RefusedReply
	// Answer is the reply that counts, and nil while the question waits for one.
	Answer *Answer
}

// Decide reads what the thread of each question of asking decides, in their order,
// and reports whether a question still waits. ledger is the one asking was read from,
// and is left as it is. A stop ends the loop, so the questions after it are not read
// and none waits.
//
// A question's thread is the one the ledger names, never one that quotes it.
//
// The error joins every failed read of an account's permission. The decisions come
// with it, and each Answer among them stands: a question whose thread holds a reply
// nobody could judge, newer than any answer, has none.
func Decide(ctx context.Context, ledger *reviewloop.Ledger, asking Asking, threads []github.CommentThread, perms PermissionReader) (decisions []Decision, waiting bool, err error) {
	perms = ReadPermissionsOnce(perms)
	for _, q := range asking.Questions {
		subject := q.Saved().Subject()
		saved, _ := ledger.OpenQuestion(subject)
		d := Decision{ID: saved.ID, Subject: subject}
		n := slices.IndexFunc(threads, func(t github.CommentThread) bool { return t.ID == saved.Thread })
		if n >= 0 {
			d.Asked = true
			d.Answer, d.Refused = ReadAnswer(ctx, q.Options, threads[n].Replies, saved.Bot, perms)
		}
		for _, r := range d.Refused {
			if r.Unreadable != nil {
				err = errors.Join(err, fmt.Errorf("%s: %w", r.Reason, r.Unreadable))
			}
		}
		decisions = append(decisions, d)
		if d.Answer == nil {
			waiting = true
		} else if d.Answer.Option == OptionStop {
			// Its owner ended it, so whatever else was asked waits for nothing.
			return decisions, false, err
		}
	}
	return decisions, waiting, err
}

// quotedAnswer bounds an answer's text where it is printed.
const quotedAnswer = 200

// QuoteAnswer is text somebody wrote in an answer as one quoted line: clipped,
// with no line break, control character or HTML comment of its own.
func QuoteAnswer(s string) string {
	return strconv.QuoteToGraphic(posttext.OneLine(s, quotedAnswer))
}
