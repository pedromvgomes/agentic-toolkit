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
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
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
	ReadPermission(ctx context.Context, login string) (githubapp.Permission, error)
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
	perm githubapp.Permission
	err  error
}

func (m *permissionMemo) ReadPermission(ctx context.Context, login string) (githubapp.Permission, error) {
	key := strings.ToLower(login)
	if a, ok := m.seen[key]; ok {
		return a.perm, a.err
	}
	perm, err := m.perms.ReadPermission(ctx, login)
	if err == nil || errors.Is(err, githubapp.ErrNotFound) {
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

// ReadAnswer is the newest answer among replies, a question's own oldest first,
// from an account that can push to the repository, and every newer reply that was
// refused. The answer is nil when no reply counts. options is what the question
// offers. app is the review App's login, and empty when ByViewer tells it.
//
// A reply from the App, from an account that cannot push, or from one whose
// permission cannot be read is passed over: an older answer stands whatever such an
// account writes after it. One from an account that can push replaces every answer
// before it even when it names no option the question offers.
func ReadAnswer(ctx context.Context, options []string, replies []githubapp.ThreadReply, app string, perms PermissionReader) (*Answer, []RefusedReply) {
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
			continue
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
	// Recorded reports that the ledger took Answer. It is false when that failed.
	Recorded bool
}

// DecideAnswers reads what the thread of each question of asking decides, in their
// order, and records each answer in ledger, which the caller saves or drops. It
// reports whether a question still waits. A stop ends the loop, so the questions
// after it are not read and none waits.
//
// A question's thread is the one the ledger names, never one that quotes it. An
// answer the ledger does not take is an error, returned with every decision up to
// that one.
func DecideAnswers(ctx context.Context, ledger *reviewloop.Ledger, asking Asking, threads []githubapp.CommentThread, perms PermissionReader) (decisions []Decision, waiting bool, err error) {
	perms = ReadPermissionsOnce(perms)
	for _, q := range asking.Questions {
		subject := q.Saved().Subject()
		saved, _ := ledger.OpenQuestion(subject)
		d := Decision{ID: saved.ID, Subject: subject}
		n := slices.IndexFunc(threads, func(t githubapp.CommentThread) bool { return t.ID == saved.Thread })
		if n >= 0 {
			d.Asked = true
			d.Answer, d.Refused = ReadAnswer(ctx, q.Options, threads[n].Replies, saved.Bot, perms)
		}
		if d.Answer == nil {
			decisions, waiting = append(decisions, d), true
			continue
		}
		reply := d.Answer.Reply
		err := ledger.ApplyAnswer(reviewloop.Answer{Question: saved.ID, Option: d.Answer.Option, Finding: q.Finding, Step: q.Step,
			How: d.Answer.How, By: reply.Author, URL: reply.URL, At: reply.CreatedAt})
		d.Recorded = err == nil
		decisions = append(decisions, d)
		if err != nil {
			return decisions, waiting, err
		}
		if d.Answer.Option == OptionStop {
			// Its owner ended it, so whatever else was asked waits for nothing.
			return decisions, false, nil
		}
	}
	return decisions, waiting, nil
}

// quotedAnswer bounds an answer's text where it is printed.
const quotedAnswer = 200

// QuoteAnswer is text somebody wrote in an answer as one quoted line: clipped,
// with no line break, control character or HTML comment of its own.
func QuoteAnswer(s string) string {
	return strconv.QuoteToGraphic(oneLine(s, quotedAnswer))
}

// AskedAfter reports whether question a, on thread on, was asked after b, on
// thread than, for approval, which has the threads alone to go by. The pass each
// names only settles a tie: a ledger lost to a rewritten history starts its passes
// at 1 again.
func AskedAfter(a QuestionRef, on githubapp.AnsweredThread, b QuestionRef, than githubapp.AnsweredThread) bool {
	return cmp.Or(cmp.Compare(on.CreatedAt, than.CreatedAt), cmp.Compare(a.Pass, b.Pass)) > 0
}
