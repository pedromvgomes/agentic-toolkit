package backlog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.pedromvgomes.dev/agentic-toolkit/github"
)

// Reader is what this package reads GitHub through. A *github.ReadClient
// satisfies it; nothing in it writes, and nothing in it reads a comment.
type Reader interface {
	ReadIssue(ctx context.Context, number int) (github.Issue, error)
	ReadPermission(ctx context.Context, login string) (github.Permission, error)
	ReadIssueTrust(ctx context.Context, number int) (github.IssueTrust, error)
	// ReadLabelEvents reads the issue's label events, oldest first, without
	// GraphQL.
	ReadLabelEvents(ctx context.Context, number int) ([]github.LabelEvent, error)
	ReadLabelledIssues(ctx context.Context, label string) ([]github.Issue, error)
	ReadPredecessors(ctx context.Context, number int) ([]github.Issue, error)
	// ReadParentOfVisibleIssue reads the parent of an issue the reader has
	// already returned, so a 404 means it has none.
	ReadParentOfVisibleIssue(ctx context.Context, number int) (github.Issue, bool, error)
}

// Verified is a trusted item's work: the body exactly as verified, and the
// SHA-256 of its bytes. A run compares the hash against the body it is about
// to act on, so an edit landing after Verify changes the hash, not the work.
type Verified struct {
	Body string `json:"body"`
	// SHA256 is the lower-case hex SHA-256 of Body's bytes.
	SHA256 string `json:"sha256"`
}

// Reason names the condition an item fails.
type Reason string

// Reasons GitHub's record refuses an item.
const (
	ReasonPullRequest         Reason = "pull-request"
	ReasonClosed              Reason = "closed"
	ReasonStub                Reason = "stub"
	ReasonNeedsInfo           Reason = "needs-info"
	ReasonNotABacklogItem     Reason = "not-a-backlog-item"
	ReasonNotQueued           Reason = "not-queued"
	ReasonNoQueuedEvent       Reason = "no-queued-event"
	ReasonLabelActorUntrusted Reason = "label-actor-untrusted"
	ReasonAuthorDeleted       Reason = "author-deleted"
	ReasonAuthorLacksWrite    Reason = "author-lacks-write"
	ReasonEditorDeleted       Reason = "editor-deleted"
	ReasonEditorLacksWrite    Reason = "editor-lacks-write"
	ReasonRevisionDeleted     Reason = "revision-deleted"
	ReasonEditedAfterQueued   Reason = "edited-after-queued"
	// ReasonBodyHashMismatch is a body other than the one the caller says was
	// verified.
	ReasonBodyHashMismatch Reason = "body-hash-mismatch"
)

// Refusal is why an item whose record was read is not trusted. A person has to
// look at the item.
type Refusal struct {
	Reason Reason
	// Message says, for a person, what was found. Logins and labels in it
	// come from GitHub and are quoted.
	Message string
}

func refuse(reason Reason, format string, args ...any) *Refusal {
	return &Refusal{Reason: reason, Message: fmt.Sprintf(format, args...)}
}

// ReadReason names the read that failed.
type ReadReason string

// Reasons nothing was learned about an item.
const (
	// ReasonIssueUnreadable is a failed read of the issue itself.
	ReasonIssueUnreadable ReadReason = "issue-unreadable"
	// ReasonHistoryUnreadable is a failed read of the body's edit history or
	// the label events, or a record missing a timestamp the rule compares.
	ReasonHistoryUnreadable ReadReason = "history-unreadable"
	// ReasonGraphQLUnavailable is a network that refuses GraphQL, the only
	// place the body's edit history is exposed.
	ReasonGraphQLUnavailable ReadReason = "graphql-unavailable"
	// ReasonPermissionUnreadable is a permission lookup that did not answer.
	ReasonPermissionUnreadable ReadReason = "permission-unreadable"
)

// ReadError is a read Verify could not decide without. It is an error and not
// a Refusal because the two lead to different actions: this one means fix the
// reading, and an answer that merged them would make an outage
// indistinguishable from an attack.
type ReadError struct {
	Reason ReadReason
	// Message says, for a person, what could not be read, the failure
	// included. Logins in it come from GitHub and are quoted.
	Message string
	// Err is the failure, and nil when GitHub answered with a record missing
	// a time.
	Err error
}

func (e *ReadError) Error() string { return e.Message }

func (e *ReadError) Unwrap() error { return e.Err }

func unread(reason ReadReason, err error, format string, args ...any) error {
	return &ReadError{Reason: reason, Message: fmt.Sprintf(format, args...), Err: err}
}

// Verify decides whether issue number of repo may be acted on, and returns
// its body and the body's SHA-256 when it may.
//
// Exactly one of the three results is non-nil. The item is trusted only when
// the first is; a Refusal is a condition the item fails, and the error is a
// *ReadError when a read failed, or says which argument is malformed, before
// anything is read.
//
// It is trusted only when all of these hold, and refused otherwise:
//
//  1. The body is the work: only the body is returned, and no comment is read.
//  2. The issue's author and every editor in the body's edit history have
//     write access, read now rather than at the time of the edit.
//  3. The latest agtk:queued labeled event was applied by trustedApp's bot
//     account, when trustedApp is set, or by an account with write access.
//  4. No body edit is at or after that event.
//
// A deleted account or a deleted revision refuses, since it names nobody
// whose access can be checked. repo names the repository in messages; reader is
// already bound to it. trustedApp and verifiedSHA256 are empty when there is
// none.
//
// verifiedSHA256, when set, is the hash of the body a full verification
// printed to whoever started this run, and a body with another hash is
// refused. Where the network refuses GraphQL it also stands in for the edit
// history, which only that verification could read: see verifyByHash. Verify
// cannot tell where the hash came from, so a caller takes it from whoever
// started the run and never computes it (ADR 0064).
func Verify(ctx context.Context, reader Reader, repo string, number int, trustedApp, verifiedSHA256 string) (*Verified, *Refusal, error) {
	if err := checkItem(repo, number); err != nil {
		return nil, nil, err
	}
	if trustedApp != "" {
		if err := CheckAppSlug(trustedApp); err != nil {
			return nil, nil, err
		}
	}
	if verifiedSHA256 != "" {
		if err := CheckSHA256(verifiedSHA256); err != nil {
			return nil, nil, err
		}
	}
	item := fmt.Sprintf("%s#%d", repo, number)

	issue, err := reader.ReadIssue(ctx, number)
	if err != nil {
		return nil, nil, unread(ReasonIssueUnreadable, err, "could not read %s: %v", item, err)
	}
	switch {
	case issue.PullRequest:
		return nil, refuse(ReasonPullRequest, "%s is a pull request, not an issue", item), nil
	case issue.State != "open":
		return nil, refuse(ReasonClosed, "%s is %q, and only an open item is acted on", item, issue.State), nil
	case isPlanningKind(issue.Labels):
		return nil, refuse(ReasonNotABacklogItem, "%s is an Initiative, a Feature or a deferred finding that is not a backlog item, which is never acted on", item), nil
	case slices.Contains(issue.Labels, LabelNeedsInfo):
		return nil, refuse(ReasonNeedsInfo, "%s carries %s: its body leaves something open", item, LabelNeedsInfo), nil
	case slices.Contains(issue.Labels, LabelStub):
		return nil, refuse(ReasonStub, "%s carries %s: it holds nothing to implement yet", item, LabelStub), nil
	case !slices.Contains(issue.Labels, LabelQueued):
		return nil, refuse(ReasonNotQueued, "%s does not carry %s", item, LabelQueued), nil
	}

	trust, err := reader.ReadIssueTrust(ctx, number)
	if errors.Is(err, github.ErrGraphQLUnavailable) {
		if verifiedSHA256 != "" {
			return verifyByHash(ctx, reader, item, issue, trustedApp, verifiedSHA256)
		}
		return nil, nil, unread(ReasonGraphQLUnavailable, err,
			"could not read the edit history of %s: GraphQL is not reachable from this network. "+
				"Run `agtk backlog verify %s` where it is, and pass the hash it prints as --sha256: %v", item, item, err)
	}
	if err != nil {
		return nil, nil, unread(ReasonHistoryUnreadable, err, "could not read the edit history of %s: %v", item, err)
	}

	// The record is judged on what it says before any permission is read, so
	// an item the record already refuses is reported as untrusted rather than
	// as unreadable when a lookup fails.
	queued, refusal := queuingInForce(item, trust.LabelEvents)
	if refusal != nil {
		return nil, refusal, nil
	}
	if queued.CreatedAt.IsZero() {
		return nil, nil, unread(ReasonHistoryUnreadable, nil, "GitHub reported the %s event on %s with no time", LabelQueued, item)
	}
	if trust.Author == nil {
		return nil, refuseDeletedAuthor(item), nil
	}
	for i, edit := range trust.Edits {
		switch {
		case edit.Deleted:
			return nil, refuse(ReasonRevisionDeleted,
				"revision %d of the body of %s has been deleted, hiding what it said and who wrote it", i+1, item), nil
		case edit.Editor == nil:
			return nil, refuse(ReasonEditorDeleted,
				"revision %d of the body of %s was made by a deleted account, whose access cannot be checked", i+1, item), nil
		case edit.EditedAt.IsZero():
			return nil, nil, unread(ReasonHistoryUnreadable, nil, "GitHub reported revision %d of the body of %s with no time", i+1, item)
		case !edit.EditedAt.Before(queued.CreatedAt):
			return nil, refuse(ReasonEditedAfterQueued,
				"the body of %s was edited by %q at %s, not before it was queued at %s",
				item, edit.Editor.Login, edit.EditedAt.UTC().Format("2006-01-02T15:04:05Z"),
				queued.CreatedAt.UTC().Format("2006-01-02T15:04:05Z")), nil
		}
	}

	access := newAccess(reader)
	if refusal, err := access.queuerAndAuthor(ctx, item, queued.Actor, trust.Author, trustedApp); refusal != nil || err != nil {
		return nil, refusal, err
	}
	for i, edit := range trust.Edits {
		ok, err := access.write(ctx, edit.Editor)
		if err != nil {
			return nil, nil, unread(ReasonPermissionUnreadable, err,
				"could not read the permission of %q, who made revision %d of %s: %v", edit.Editor.Login, i+1, item, err)
		}
		if !ok {
			return nil, refuse(ReasonEditorLacksWrite,
				"revision %d of the body of %s was made by %s, who does not have write access", i+1, item, describeActor(edit.Editor)), nil
		}
	}

	verified, refusal := handOver(item, trust.Body, verifiedSHA256)
	return verified, refusal, nil
}

// verifyByHash decides on an item where the network refuses GraphQL, from
// what REST exposes and the hash of the body a full verification accepted.
//
// Who edited the body, and when, is exposed only over GraphQL. The hash
// answers for both: the body is the text that verification accepted, or it is
// refused. Everything REST does expose is judged as it is now: the queuing in
// force, who made it, and the author's access. issue is the read the item's
// labels were judged on, so the body handed over is from that same answer.
func verifyByHash(ctx context.Context, reader Reader, item string, issue github.Issue, trustedApp, verifiedSHA256 string) (*Verified, *Refusal, error) {
	events, err := reader.ReadLabelEvents(ctx, issue.Number)
	if err != nil {
		return nil, nil, unread(ReasonHistoryUnreadable, err, "could not read the label events of %s: %v", item, err)
	}
	queued, refusal := queuingInForce(item, events)
	if refusal != nil {
		return nil, refusal, nil
	}
	if issue.Author == "" {
		return nil, refuseDeletedAuthor(item), nil
	}
	verified, refusal := handOver(item, issue.Body, verifiedSHA256)
	if refusal != nil {
		return nil, refusal, nil
	}
	author := &github.Actor{Login: issue.Author, Type: issue.AuthorType}
	if refusal, err := newAccess(reader).queuerAndAuthor(ctx, item, queued.Actor, author, trustedApp); refusal != nil || err != nil {
		return nil, refusal, err
	}
	return verified, nil, nil
}

// handOver returns body with its hash, and refuses it when verifiedSHA256 is
// set and names another body.
func handOver(item, body, verifiedSHA256 string) (*Verified, *Refusal) {
	sum := sha256.Sum256([]byte(body))
	hash := hex.EncodeToString(sum[:])
	if verifiedSHA256 != "" && hash != verifiedSHA256 {
		return nil, refuse(ReasonBodyHashMismatch,
			"the body of %s hashes to %s, not to the %s this run was given: it is not the body that was verified", item, hash, verifiedSHA256)
	}
	return &Verified{Body: body, SHA256: hash}, nil
}

func refuseDeletedAuthor(item string) *Refusal {
	return refuse(ReasonAuthorDeleted, "the author of %s is a deleted account, whose access cannot be checked", item)
}

// queuingInForce returns the event that queued the item, and refuses when
// there is none or a later event removed the label.
func queuingInForce(item string, events []github.LabelEvent) (github.LabelEvent, *Refusal) {
	queued, found := latestQueuedEvent(events)
	if !found {
		return github.LabelEvent{}, refuse(ReasonNoQueuedEvent,
			"%s carries %s, but its timeline holds no %s labeled event that is still in force", item, LabelQueued, LabelQueued)
	}
	return queued, nil
}

// latestQueuedEvent returns the latest agtk:queued labeled event, and false
// when there is none or a later unlabeled event removed it. Events are in
// the timeline's order, oldest first.
func latestQueuedEvent(events []github.LabelEvent) (github.LabelEvent, bool) {
	for _, event := range slices.Backward(events) {
		if event.Label != LabelQueued {
			continue
		}
		return event, event.Added
	}
	return github.LabelEvent{}, false
}

// appliedByTrustedApp reports whether actor is the bot account of the App
// named trustedApp. GitHub reports a bot's login as the App's slug, with or
// without the "[bot]" suffix depending on the API, so both are matched. An
// unset trustedApp matches nothing.
func appliedByTrustedApp(actor *github.Actor, trustedApp string) bool {
	if actor == nil || trustedApp == "" || actor.Type != "Bot" {
		return false
	}
	return strings.EqualFold(strings.TrimSuffix(actor.Login, "[bot]"), trustedApp)
}

// access reads accounts' write access, each account once.
type access struct {
	reader Reader
	seen   map[string]bool
}

func newAccess(reader Reader) *access {
	return &access{reader: reader, seen: map[string]bool{}}
}

// write reports whether actor has write access to the repository.
//
// Only a User is looked up. A bot's login is its App's slug, which the
// collaborator endpoint would read as a user of the same name, and no other
// kind of account is a collaborator; none of them counts.
func (a *access) write(ctx context.Context, actor *github.Actor) (bool, error) {
	if actor == nil || actor.Type != "User" || actor.Login == "" {
		return false, nil
	}
	key := strings.ToLower(actor.Login)
	if ok, found := a.seen[key]; found {
		return ok, nil
	}
	perm, err := a.reader.ReadPermission(ctx, actor.Login)
	if err != nil {
		return false, err // [lydite:exclude_from_mutation][Verify returns on the error before reading the bool, so the value beside an error is never observed]
	}
	ok := perm.CanWrite()
	a.seen[key] = ok
	return ok, nil
}

// queuerAndAuthor refuses unless the item was queued by the trusted App or an
// account with write access, and written by an account with write access.
func (a *access) queuerAndAuthor(ctx context.Context, item string, queuer, author *github.Actor, trustedApp string) (*Refusal, error) {
	if !appliedByTrustedApp(queuer, trustedApp) {
		ok, err := a.write(ctx, queuer)
		if err != nil {
			return nil, unread(ReasonPermissionUnreadable, err,
				"could not read the permission of %q, who queued %s: %v", actorLogin(queuer), item, err)
		}
		if !ok {
			return refuse(ReasonLabelActorUntrusted,
				"%s was queued by %s, which is neither the trusted app nor an account with write access",
				item, describeActor(queuer)), nil
		}
	}
	ok, err := a.write(ctx, author)
	if err != nil {
		return nil, unread(ReasonPermissionUnreadable, err,
			"could not read the permission of %q, the author of %s: %v", author.Login, item, err)
	}
	if !ok {
		return refuse(ReasonAuthorLacksWrite,
			"the author of %s, %s, does not have write access", item, describeActor(author)), nil
	}
	return nil, nil
}

func actorLogin(actor *github.Actor) string {
	if actor == nil {
		return ""
	}
	return actor.Login
}

// describeActor names an account for a message, quoting what GitHub reported.
func describeActor(actor *github.Actor) string {
	if actor == nil {
		return "a deleted account"
	}
	return fmt.Sprintf("%q (type %q)", actor.Login, actor.Type)
}
