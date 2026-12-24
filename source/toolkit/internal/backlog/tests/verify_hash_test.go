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

	"github.com/pedromvgomes/agentic-toolkit/internal/backlog"
	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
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
	f.trust = githubapp.IssueTrust{}
	f.trustErr = fmt.Errorf("%w: 403 from the proxy", githubapp.ErrGraphQLUnavailable)
	return f
}

// verifyHash runs Verify with a hash and fails when a refusal hands over a body.
func verifyHash(t *testing.T, f *fakeReader, trustedApp, hash string) (backlog.Verified, *backlog.Refusal) {
	t.Helper()
	got, refusal := backlog.Verify(context.Background(), f, repo, 7, trustedApp, hash)
	if refusal != nil && got != (backlog.Verified{}) {
		t.Errorf("a refusal handed over a body: %+v", got)
	}
	return got, refusal
}

func TestTheVerifiedHashStandsInForAHistoryTheNetworkRefuses(t *testing.T) {
	full := mustTrust(t, trustedItem(), "")
	got, refusal := verifyHash(t, blockedItem(), "", full.SHA256)
	if refusal != nil {
		t.Fatalf("refused (%s): %s", refusal.Reason, refusal.Message)
	}
	if got != full {
		t.Errorf("handed over %+v, want what the full verification did: %+v", got, full)
	}
}

func TestAHashIsCheckedAgainstTheBodyWhereGraphQLAnswersToo(t *testing.T) {
	f := trustedItem()
	if _, refusal := verifyHash(t, f, "", hashOf(trustedBody)); refusal != nil {
		t.Errorf("the verified body was refused: %s", refusal.Message)
	}
	if f.eventReads != 0 {
		t.Error("the REST events were read although the full history was")
	}
	_, refusal := verifyHash(t, trustedItem(), "", hashOf("another body"))
	if refusal == nil || refusal.Reason != backlog.ReasonBodyHashMismatch || refusal.Kind != backlog.Untrusted {
		t.Errorf("refusal = %+v, want %s", refusal, backlog.ReasonBodyHashMismatch)
	}
}

// A hash answers for who edited the body and when, and for nothing else.
func TestWithoutGraphQLEveryOtherConditionIsStillJudged(t *testing.T) {
	requeue := func(actor *githubapp.Actor) func(*fakeReader) {
		return func(f *fakeReader) {
			f.labelEvents = append(slices.Clone(f.labelEvents),
				githubapp.LabelEvent{Label: backlog.LabelQueued, Actor: user("alice"), CreatedAt: queued.Add(time.Minute)},
				githubapp.LabelEvent{Label: backlog.LabelQueued, Added: true, Actor: actor, CreatedAt: queued.Add(2 * time.Minute)})
		}
	}
	for name, tc := range map[string]struct {
		change     func(*fakeReader)
		trustedApp string
		want       backlog.Reason
		kind       backlog.Kind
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
			f.labelEvents = append(slices.Clone(f.labelEvents), githubapp.LabelEvent{Label: backlog.LabelQueued, CreatedAt: queued.Add(time.Minute)})
		}, want: backlog.ReasonNoQueuedEvent},
		"author without write": {change: func(f *fakeReader) { f.issue.Author = "mallory" }, want: backlog.ReasonAuthorLacksWrite},
		"author is a bot":      {change: func(f *fakeReader) { f.issue.AuthorType = "Bot" }, want: backlog.ReasonAuthorLacksWrite},
		"deleted author": {change: func(f *fakeReader) { f.issue.Author, f.issue.AuthorType = "", "" },
			want: backlog.ReasonAuthorDeleted},
		"events unreadable": {change: func(f *fakeReader) { f.labelEventsErr = errRead },
			want: backlog.ReasonHistoryUnreadable, kind: backlog.Undetermined},
		"permission unreadable": {change: func(f *fakeReader) { f.permErr = map[string]error{"alice": errRead} },
			want: backlog.ReasonPermissionUnreadable, kind: backlog.Undetermined},
	} {
		t.Run(name, func(t *testing.T) {
			f := blockedItem()
			f.perms["mallory"] = triagePerm
			tc.change(f)
			kind := tc.kind
			if kind == "" {
				kind = backlog.Untrusted
			}
			_, refusal := verifyHash(t, f, tc.trustedApp, hashOf(trustedBody))
			if refusal == nil || refusal.Reason != tc.want || refusal.Kind != kind {
				t.Errorf("refusal = %+v, want %s (%s)", refusal, tc.want, kind)
			}
		})
	}
}

func TestWithoutGraphQLTheTrustedAppsQueuingCounts(t *testing.T) {
	f := blockedItem()
	f.labelEvents = []githubapp.LabelEvent{{Label: backlog.LabelQueued, Added: true, Actor: bot("factory[bot]"), CreatedAt: queued}}
	if _, refusal := verifyHash(t, f, "factory", hashOf(trustedBody)); refusal != nil {
		t.Errorf("refused (%s): %s", refusal.Reason, refusal.Message)
	}
}

// Only the network's own refusal of GraphQL opens the REST path.
func TestAHashDoesNotStandInForAHistoryThatFailedToRead(t *testing.T) {
	f := blockedItem()
	f.trustErr = errRead
	_, refusal := verifyHash(t, f, "", hashOf(trustedBody))
	if refusal == nil || refusal.Reason != backlog.ReasonHistoryUnreadable || !errors.Is(refusal.Err, errRead) {
		t.Errorf("refusal = %+v, want %s", refusal, backlog.ReasonHistoryUnreadable)
	}
	if f.eventReads != 0 {
		t.Error("the REST path was taken")
	}
}
