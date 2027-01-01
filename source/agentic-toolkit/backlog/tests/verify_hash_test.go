package tests

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"go.pedromvgomes.dev/agentic-toolkit/backlog"
	"go.pedromvgomes.dev/agentic-toolkit/github"
)

func hashOf(body string) string {
	sum := sha256.Sum256([]byte(body))
	return hex.EncodeToString(sum[:])
}

// blockedItem is trustedItem on a network that refuses GraphQL: the body, the
// author and the label events are answered over REST only.
func blockedItem() *fakeReader {
	f := trustedItem()
	f.issue.Body = f.trust.Body
	f.issue.AuthorType = "User"
	f.labelEvents = f.trust.LabelEvents
	f.trust = github.IssueTrust{}
	f.trustErr = fmt.Errorf("%w: 403 from the proxy", github.ErrGraphQLUnavailable)
	return f
}

// verifyHash runs Verify with a hash and fails unless exactly one of its
// results is set.
func verifyHash(t *testing.T, f *fakeReader, trustedApp, hash string) (*backlog.Verified, *backlog.Refusal, error) {
	t.Helper()
	got, refusal, err := backlog.Verify(context.Background(), f, repo, 7, trustedApp, hash)
	set := 0
	for _, is := range []bool{got != nil, refusal != nil, err != nil} {
		if is {
			set++
		}
	}
	if set != 1 {
		t.Errorf("Verify = %+v, %+v, %v, want exactly one of them", got, refusal, err)
	}
	return got, refusal, err
}

func TestTheVerifiedHashStandsInForAHistoryTheNetworkRefuses(t *testing.T) {
	full := mustTrust(t, trustedItem(), "")
	got, refusal, err := verifyHash(t, blockedItem(), "", full.SHA256)
	if got == nil {
		t.Fatalf("not trusted: %+v, %v", refusal, err)
	}
	if *got != full {
		t.Errorf("handed over %+v, want what the full verification did: %+v", got, full)
	}
}

func TestAHashIsCheckedAgainstTheBodyWhereGraphQLAnswersToo(t *testing.T) {
	f := trustedItem()
	if got, refusal, err := verifyHash(t, f, "", hashOf(trustedBody)); got == nil {
		t.Errorf("the verified body was refused: %+v, %v", refusal, err)
	}
	if f.eventReads != 0 {
		t.Error("the REST events were read although the full history was")
	}
	_, refusal, _ := verifyHash(t, trustedItem(), "", hashOf("another body"))
	if refusal == nil || refusal.Reason != backlog.ReasonBodyHashMismatch {
		t.Errorf("refusal = %+v, want %s", refusal, backlog.ReasonBodyHashMismatch)
	}
}

// A hash answers for who edited the body and when, and for nothing else.
func TestWithoutGraphQLEveryOtherConditionIsStillJudged(t *testing.T) {
	requeue := func(actor *github.Actor) func(*fakeReader) {
		return func(f *fakeReader) {
			f.labelEvents = append(slices.Clone(f.labelEvents),
				github.LabelEvent{Label: backlog.LabelQueued, Actor: user("alice"), CreatedAt: queued.Add(time.Minute)},
				github.LabelEvent{Label: backlog.LabelQueued, Added: true, Actor: actor, CreatedAt: queued.Add(2 * time.Minute)})
		}
	}
	for name, tc := range map[string]struct {
		change     func(*fakeReader)
		trustedApp string
		want       backlog.Reason
		unread     backlog.ReadReason
	}{
		"body changed":               {change: func(f *fakeReader) { f.issue.Body += "x" }, want: backlog.ReasonBodyHashMismatch},
		"closed":                     {change: func(f *fakeReader) { f.issue.State = "closed" }, want: backlog.ReasonClosed},
		"stub":                       {change: func(f *fakeReader) { f.issue.Labels = append(f.issue.Labels, backlog.LabelStub) }, want: backlog.ReasonStub},
		"queued by a triager":        {change: requeue(user("mallory")), want: backlog.ReasonLabelActorUntrusted},
		"queued by a deleted user":   {change: requeue(nil), want: backlog.ReasonLabelActorUntrusted},
		"queued by an unnamed App":   {change: requeue(bot("factory[bot]")), want: backlog.ReasonLabelActorUntrusted},
		"queued by another App":      {change: requeue(bot("lookalike[bot]")), trustedApp: "factory", want: backlog.ReasonLabelActorUntrusted},
		"queued by the App's double": {change: requeue(user("factory")), trustedApp: "factory", want: backlog.ReasonLabelActorUntrusted},
		"no queued event":            {change: func(f *fakeReader) { f.labelEvents = f.labelEvents[:1] }, want: backlog.ReasonNoQueuedEvent},
		"unqueued last": {change: func(f *fakeReader) {
			f.labelEvents = append(slices.Clone(f.labelEvents), github.LabelEvent{Label: backlog.LabelQueued, CreatedAt: queued.Add(time.Minute)})
		}, want: backlog.ReasonNoQueuedEvent},
		"author without write": {change: func(f *fakeReader) { f.issue.Author = "mallory" }, want: backlog.ReasonAuthorLacksWrite},
		"author is a bot":      {change: func(f *fakeReader) { f.issue.AuthorType = "Bot" }, want: backlog.ReasonAuthorLacksWrite},
		"deleted author": {change: func(f *fakeReader) { f.issue.Author, f.issue.AuthorType = "", "" },
			want: backlog.ReasonAuthorDeleted},
		"events unreadable": {change: func(f *fakeReader) { f.labelEventsErr = errRead },
			unread: backlog.ReasonHistoryUnreadable},
		"permission unreadable": {change: func(f *fakeReader) { f.permErr = map[string]error{"alice": errRead} },
			unread: backlog.ReasonPermissionUnreadable},
	} {
		t.Run(name, func(t *testing.T) {
			f := blockedItem()
			f.perms["mallory"] = triagePerm
			tc.change(f)
			_, refusal, err := verifyHash(t, f, tc.trustedApp, hashOf(trustedBody))
			if tc.unread != "" {
				var unread *backlog.ReadError
				if !errors.As(err, &unread) || unread.Reason != tc.unread || !errors.Is(err, errRead) {
					t.Errorf("error = %v, want %s", err, tc.unread)
				}
				return
			}
			if refusal == nil || refusal.Reason != tc.want {
				t.Errorf("refusal = %+v, want %s", refusal, tc.want)
			}
		})
	}
}

func TestWithoutGraphQLTheTrustedAppsQueuingCounts(t *testing.T) {
	f := blockedItem()
	f.labelEvents = []github.LabelEvent{{Label: backlog.LabelQueued, Added: true, Actor: bot("factory[bot]"), CreatedAt: queued}}
	if got, refusal, err := verifyHash(t, f, "factory", hashOf(trustedBody)); got == nil {
		t.Errorf("not trusted: %+v, %v", refusal, err)
	}
}

// Only the network's own refusal of GraphQL opens the REST path.
func TestAHashDoesNotStandInForAHistoryThatFailedToRead(t *testing.T) {
	f := blockedItem()
	f.trustErr = errRead
	_, _, err := verifyHash(t, f, "", hashOf(trustedBody))
	var unread *backlog.ReadError
	if !errors.As(err, &unread) || unread.Reason != backlog.ReasonHistoryUnreadable || !errors.Is(err, errRead) {
		t.Errorf("error = %v, want %s", err, backlog.ReasonHistoryUnreadable)
	}
	if f.eventReads != 0 {
		t.Error("the REST path was taken")
	}
}
