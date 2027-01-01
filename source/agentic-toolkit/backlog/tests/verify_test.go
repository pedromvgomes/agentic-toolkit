package tests

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"go.pedromvgomes.dev/agentic-toolkit/backlog"
	"go.pedromvgomes.dev/agentic-toolkit/github"
)

const repo = "octo/widgets"

// mustRefuse runs Verify and fails unless it refuses for want, with no body
// handed over and no error beside the refusal.
func mustRefuse(t *testing.T, f *fakeReader, trustedApp string, want backlog.Reason) *backlog.Refusal {
	t.Helper()
	got, refusal, err := backlog.Verify(context.Background(), f, repo, 7, trustedApp, "")
	if refusal == nil {
		t.Fatalf("Verify = %+v, %v, want refusal %s", got, err, want)
	}
	if refusal.Reason != want {
		t.Fatalf("refusal reason = %s (%s), want %s", refusal.Reason, refusal.Message, want)
	}
	if refusal.Message == "" {
		t.Error("refusal carries no message")
	}
	if got != nil || err != nil {
		t.Errorf("a refusal came with a body or an error: %+v, %v", got, err)
	}
	return refusal
}

// mustNotRead runs Verify and fails unless it answers that the read want names
// failed, with no body handed over and no refusal beside the error.
func mustNotRead(t *testing.T, f *fakeReader, trustedApp string, want backlog.ReadReason) *backlog.ReadError {
	t.Helper()
	got, refusal, err := backlog.Verify(context.Background(), f, repo, 7, trustedApp, "")
	var unread *backlog.ReadError
	if !errors.As(err, &unread) {
		t.Fatalf("Verify = %+v, %+v, %v, want a read error %s", got, refusal, err, want)
	}
	if unread.Reason != want {
		t.Fatalf("read error reason = %s (%s), want %s", unread.Reason, unread.Message, want)
	}
	if unread.Message == "" || err.Error() != unread.Message {
		t.Errorf("message = %q, error = %q, want the same non-empty text", unread.Message, err)
	}
	if got != nil || refusal != nil {
		t.Errorf("a failed read came with a body or a refusal: %+v, %+v", got, refusal)
	}
	return unread
}

// mustTrust runs Verify and fails unless it hands over the body.
func mustTrust(t *testing.T, f *fakeReader, trustedApp string) backlog.Verified {
	t.Helper()
	got, refusal, err := backlog.Verify(context.Background(), f, repo, 7, trustedApp, "")
	if got == nil || refusal != nil || err != nil {
		t.Fatalf("Verify = %+v, %+v, %v, want a trusted item", got, refusal, err)
	}
	return *got
}

func TestATrustedItemHandsOverItsBodyAndTheHashOfItsBytes(t *testing.T) {
	got := mustTrust(t, trustedItem(), "")
	if got.Body != trustedBody {
		t.Errorf("body = %q, want %q", got.Body, trustedBody)
	}
	sum := sha256.Sum256([]byte(trustedBody))
	if want := hex.EncodeToString(sum[:]); got.SHA256 != want {
		t.Errorf("sha256 = %s, want %s", got.SHA256, want)
	}
}

func TestAQueuedBuiltItemVerifiesLikeAnyQueuedItem(t *testing.T) {
	f := trustedItem()
	f.issue.Labels = append(f.issue.Labels, backlog.LabelBuilt)
	mustTrust(t, f, "")
}

func TestAPullRequestIsRefused(t *testing.T) {
	f := trustedItem()
	f.issue.PullRequest = true
	mustRefuse(t, f, "", backlog.ReasonPullRequest)
}

func TestAClosedItemIsRefused(t *testing.T) {
	f := trustedItem()
	f.issue.State = "closed"
	mustRefuse(t, f, "", backlog.ReasonClosed)
}

func TestAStubIsRefusedEvenWhenQueued(t *testing.T) {
	f := trustedItem()
	f.issue.Labels = append(f.issue.Labels, backlog.LabelStub)
	mustRefuse(t, f, "", backlog.ReasonStub)
}

func TestAnItemNeedingInformationIsRefusedEvenWhenQueued(t *testing.T) {
	f := trustedItem()
	f.issue.Labels = append(f.issue.Labels, backlog.LabelNeedsInfo)
	mustRefuse(t, f, "", backlog.ReasonNeedsInfo)
}

func TestAnInitiativeOrAFeatureIsRefusedEvenWhenQueued(t *testing.T) {
	for _, kind := range []string{backlog.LabelInitiative, backlog.LabelFeature} {
		f := trustedItem()
		f.issue.Labels = append(f.issue.Labels, kind)
		mustRefuse(t, f, "", backlog.ReasonNotABacklogItem)
	}
}

func TestADeferredFindingIsRefusedEvenWhenQueued(t *testing.T) {
	f := trustedItem()
	f.issue.Labels = []string{backlog.LabelQueued, backlog.LabelDeferred, backlog.LabelSeverityAmber}
	mustRefuse(t, f, "", backlog.ReasonNotABacklogItem)
}

func TestABacklogItemAFindingWasDeferredToStaysABacklogItem(t *testing.T) {
	f := trustedItem()
	f.issue.Labels = append(f.issue.Labels, backlog.LabelBacklogItem, backlog.LabelDeferred, backlog.LabelSeverityRed)
	mustTrust(t, f, "")
}

func TestAnItemWithoutTheQueuedLabelIsRefused(t *testing.T) {
	f := trustedItem()
	f.issue.Labels = []string{"enhancement", backlog.LabelInProgress}
	mustRefuse(t, f, "", backlog.ReasonNotQueued)
	if f.trustReads != 0 {
		t.Errorf("the history of an unqueued item was read %d times", f.trustReads)
	}
}

func TestAQueuedLabelWithNoLabeledEventIsRefused(t *testing.T) {
	f := trustedItem()
	f.trust.LabelEvents = f.trust.LabelEvents[:1]
	mustRefuse(t, f, "", backlog.ReasonNoQueuedEvent)
}

func TestAQueuedLabelWhoseLatestEventRemovedItIsRefused(t *testing.T) {
	f := trustedItem()
	f.trust.LabelEvents = append(f.trust.LabelEvents,
		github.LabelEvent{Label: backlog.LabelQueued, Added: false, Actor: user("alice"), CreatedAt: queued.Add(time.Minute)})
	mustRefuse(t, f, "", backlog.ReasonNoQueuedEvent)
}

func TestALabelFromAnAccountWithoutWriteIsRefused(t *testing.T) {
	f := trustedItem()
	f.trust.LabelEvents[1].Actor = user("mallory")
	f.perms["mallory"] = triagePerm
	mustRefuse(t, f, "", backlog.ReasonLabelActorUntrusted)
}

func TestALabelFromADeletedAccountIsRefused(t *testing.T) {
	f := trustedItem()
	f.trust.LabelEvents[1].Actor = nil
	mustRefuse(t, f, "", backlog.ReasonLabelActorUntrusted)
}

// A refusal names the deleted account as such, so a person reading it is not
// left with an empty login to look up.
func TestALabelFromADeletedAccountIsNamedAsOneInTheRefusal(t *testing.T) {
	f := trustedItem()
	f.trust.LabelEvents[1].Actor = nil
	refusal := mustRefuse(t, f, "", backlog.ReasonLabelActorUntrusted)
	if !strings.Contains(refusal.Message, "queued by a deleted account,") {
		t.Errorf("refusal message = %q, want it to name a deleted account", refusal.Message)
	}
}

func TestOnlyTheLatestQueuingDecidesWhoQueuedTheItem(t *testing.T) {
	f := trustedItem()
	f.perms["mallory"] = triagePerm
	f.trust.LabelEvents = append(f.trust.LabelEvents,
		github.LabelEvent{Label: backlog.LabelQueued, Added: false, Actor: user("alice"), CreatedAt: queued.Add(time.Minute)},
		github.LabelEvent{Label: backlog.LabelQueued, Added: true, Actor: user("mallory"), CreatedAt: queued.Add(2 * time.Minute)})
	mustRefuse(t, f, "", backlog.ReasonLabelActorUntrusted)

	f = trustedItem()
	f.perms["mallory"] = triagePerm
	f.trust.LabelEvents = []github.LabelEvent{
		{Label: backlog.LabelQueued, Added: true, Actor: user("mallory"), CreatedAt: queued},
		{Label: backlog.LabelQueued, Added: false, Actor: user("alice"), CreatedAt: queued.Add(time.Minute)},
		{Label: backlog.LabelQueued, Added: true, Actor: user("alice"), CreatedAt: queued.Add(2 * time.Minute)},
	}
	mustTrust(t, f, "")
}

func TestAnAppsLabelIsRefusedWithoutATrustedApp(t *testing.T) {
	f := trustedItem()
	f.trust.LabelEvents[1].Actor = bot("factory")
	mustRefuse(t, f, "", backlog.ReasonLabelActorUntrusted)
	if slices.Contains(f.permReads, "factory") {
		t.Error("a bot's slug was looked up as a collaborator, which reads the user of that name")
	}
}

func TestTheTrustedAppsLabelIsAcceptedWhenConfigured(t *testing.T) {
	f := trustedItem()
	f.trust.LabelEvents[1].Actor = bot("factory")
	mustTrust(t, f, "factory")

	f = trustedItem()
	f.trust.LabelEvents[1].Actor = bot("factory[bot]")
	mustTrust(t, f, "factory")
}

func TestAnotherAppsLabelIsRefusedWhenATrustedAppIsConfigured(t *testing.T) {
	f := trustedItem()
	f.trust.LabelEvents[1].Actor = bot("lookalike")
	mustRefuse(t, f, "factory", backlog.ReasonLabelActorUntrusted)
}

func TestAUserNamedLikeTheTrustedAppIsNotTheApp(t *testing.T) {
	f := trustedItem()
	f.trust.LabelEvents[1].Actor = user("factory")
	mustRefuse(t, f, "factory", backlog.ReasonLabelActorUntrusted)
}

func TestAnAuthorWithoutWriteIsRefused(t *testing.T) {
	f := trustedItem()
	f.trust.Author = user("mallory")
	f.perms["mallory"] = github.Permission{Permission: "read", RoleName: "read"}
	mustRefuse(t, f, "", backlog.ReasonAuthorLacksWrite)
}

func TestABotAuthorIsRefused(t *testing.T) {
	f := trustedItem()
	f.trust.Author = bot("factory")
	mustRefuse(t, f, "factory", backlog.ReasonAuthorLacksWrite)
}

func TestADeletedAuthorIsRefused(t *testing.T) {
	f := trustedItem()
	f.trust.Author = nil
	mustRefuse(t, f, "", backlog.ReasonAuthorDeleted)
}

func TestAnEditorWithoutWriteIsRefused(t *testing.T) {
	f := trustedItem()
	f.trust.Edits = append(f.trust.Edits, github.BodyEdit{Editor: user("mallory"), EditedAt: edited.Add(time.Minute)})
	f.perms["mallory"] = triagePerm
	mustRefuse(t, f, "", backlog.ReasonEditorLacksWrite)
}

func TestADeletedEditorIsRefused(t *testing.T) {
	f := trustedItem()
	f.trust.Edits[1].Editor = nil
	mustRefuse(t, f, "", backlog.ReasonEditorDeleted)
}

func TestADeletedRevisionIsRefused(t *testing.T) {
	f := trustedItem()
	f.trust.Edits[1].Deleted = true
	f.trust.Edits[1].DeletedAt = edited.Add(time.Minute)
	f.trust.Edits[1].DeletedBy = user("alice")
	mustRefuse(t, f, "", backlog.ReasonRevisionDeleted)
}

// A refusal over one revision counts revisions from 1, oldest first, so the
// person reading it can find the revision in the issue's edit history.
func TestARefusalOverARevisionNamesItsNumberFromOne(t *testing.T) {
	for name, tc := range map[string]struct {
		alter  func(f *fakeReader)
		reason backlog.Reason
		unread backlog.ReadReason
		want   string
	}{
		"a deleted revision": {
			alter:  func(f *fakeReader) { f.trust.Edits[1].Deleted = true },
			reason: backlog.ReasonRevisionDeleted, want: "revision 2 of the body of octo/widgets#7 has been deleted",
		},
		"a deleted editor": {
			alter:  func(f *fakeReader) { f.trust.Edits[1].Editor = nil },
			reason: backlog.ReasonEditorDeleted, want: "revision 2 of the body of octo/widgets#7 was made by a deleted account",
		},
		"a revision with no time": {
			alter:  func(f *fakeReader) { f.trust.Edits[1].EditedAt = time.Time{} },
			unread: backlog.ReasonHistoryUnreadable, want: "revision 2 of the body of octo/widgets#7 with no time",
		},
		"an editor whose permission is unreadable": {
			alter:  func(f *fakeReader) { f.permErr = map[string]error{"bob": errRead} },
			unread: backlog.ReasonPermissionUnreadable, want: `of "bob", who made revision 2 of octo/widgets#7`,
		},
		"an editor without write": {
			alter:  func(f *fakeReader) { f.perms["bob"] = triagePerm },
			reason: backlog.ReasonEditorLacksWrite, want: `revision 2 of the body of octo/widgets#7 was made by "bob"`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := trustedItem()
			tc.alter(f)
			var message string
			if tc.unread != "" {
				message = mustNotRead(t, f, "", tc.unread).Message
			} else {
				message = mustRefuse(t, f, "", tc.reason).Message
			}
			if !strings.Contains(message, tc.want) {
				t.Errorf("message = %q, want it to contain %q", message, tc.want)
			}
		})
	}
}

func TestAnEditAfterTheQueuingIsRefused(t *testing.T) {
	f := trustedItem()
	f.trust.Edits = append(f.trust.Edits, github.BodyEdit{Editor: user("bob"), EditedAt: queued.Add(time.Second)})
	mustRefuse(t, f, "", backlog.ReasonEditedAfterQueued)
}

func TestAnEditInTheSameSecondAsTheQueuingIsRefused(t *testing.T) {
	f := trustedItem()
	f.trust.Edits = append(f.trust.Edits, github.BodyEdit{Editor: user("bob"), EditedAt: queued})
	mustRefuse(t, f, "", backlog.ReasonEditedAfterQueued)
}

func TestTriageReadAndReadBasedRolesNeverCountAsWrite(t *testing.T) {
	for _, perm := range []github.Permission{
		triagePerm,
		{Permission: "write", RoleName: "triage"},
		{Permission: "admin", RoleName: "read"},
		{Permission: "read", RoleName: "custom-reviewer"},
	} {
		t.Run(fmt.Sprintf("%s/%s", perm.Permission, perm.RoleName), func(t *testing.T) {
			f := trustedItem()
			f.perms["bob"] = perm
			mustRefuse(t, f, "", backlog.ReasonEditorLacksWrite)
		})
	}
}

func TestWriteMaintainAdminAndWriteBasedCustomRolesCountAsWrite(t *testing.T) {
	for _, perm := range []github.Permission{
		writePerm,
		maintainPerm,
		adminPerm,
		{Permission: "write", RoleName: "custom-engineer"},
	} {
		t.Run(fmt.Sprintf("%s/%s", perm.Permission, perm.RoleName), func(t *testing.T) {
			f := trustedItem()
			f.perms["bob"] = perm
			mustTrust(t, f, "")
		})
	}
}

func TestAnUnreadablePermissionCannotBeDetermined(t *testing.T) {
	f := trustedItem()
	f.permErr = map[string]error{"bob": errRead}
	unread := mustNotRead(t, f, "", backlog.ReasonPermissionUnreadable)
	if !errors.Is(unread, errRead) {
		t.Errorf("read error = %v, want the read failure", unread.Err)
	}
}

func TestARecordThatRefusesOutranksAnUnreadablePermission(t *testing.T) {
	f := trustedItem()
	f.permErr = map[string]error{"alice": errRead, "bob": errRead}
	f.trust.Edits = append(f.trust.Edits, github.BodyEdit{Editor: user("bob"), EditedAt: queued})
	mustRefuse(t, f, "", backlog.ReasonEditedAfterQueued)
}

func TestAnUnavailableGraphQLCannotBeDetermined(t *testing.T) {
	f := trustedItem()
	f.trustErr = fmt.Errorf("%w: 403 from the proxy", github.ErrGraphQLUnavailable)
	unread := mustNotRead(t, f, "", backlog.ReasonGraphQLUnavailable)
	if !errors.Is(unread, github.ErrGraphQLUnavailable) {
		t.Errorf("read error = %v, want ErrGraphQLUnavailable", unread.Err)
	}
}

func TestAnUnreadableHistoryCannotBeDetermined(t *testing.T) {
	f := trustedItem()
	f.trustErr = errRead
	_ = mustNotRead(t, f, "", backlog.ReasonHistoryUnreadable)
}

func TestAnUnreadableIssueCannotBeDetermined(t *testing.T) {
	f := trustedItem()
	f.issueErr = fmt.Errorf("%w: 404", github.ErrNotFound)
	unread := mustNotRead(t, f, "", backlog.ReasonIssueUnreadable)
	if !errors.Is(unread, github.ErrNotFound) {
		t.Errorf("read error = %v, want ErrNotFound", unread.Err)
	}
}

func TestAnUntimedEventCannotBeDetermined(t *testing.T) {
	f := trustedItem()
	f.trust.LabelEvents[1].CreatedAt = time.Time{}
	_ = mustNotRead(t, f, "", backlog.ReasonHistoryUnreadable)

	f = trustedItem()
	f.trust.Edits[1].EditedAt = time.Time{}
	_ = mustNotRead(t, f, "", backlog.ReasonHistoryUnreadable)
}

func TestEachAccountsPermissionIsReadOnce(t *testing.T) {
	f := trustedItem()
	mustTrust(t, f, "")
	slices.Sort(f.permReads)
	if want := []string{"alice", "bob"}; !slices.Equal(f.permReads, want) {
		t.Errorf("permission reads = %v, want %v", f.permReads, want)
	}
}

// Label names are compared exactly, so another case is another label.
func TestAQueuedLabelInAnotherCaseDoesNotQueueTheItem(t *testing.T) {
	f := trustedItem()
	f.issue.Labels = []string{"AGTK:QUEUED", "agtk:Queued"}
	mustRefuse(t, f, "", backlog.ReasonNotQueued)
}

// Events at one time keep the order GitHub reports them in.
func TestARemovalAtTheTimeOfTheQueuingEndsIt(t *testing.T) {
	f := trustedItem()
	f.trust.LabelEvents = append(f.trust.LabelEvents,
		github.LabelEvent{Label: backlog.LabelQueued, Actor: user("alice"), CreatedAt: queued})
	mustRefuse(t, f, "", backlog.ReasonNoQueuedEvent)
}

// The trusted App's slug matches a bot's login in any ASCII case, with one
// exact "[bot]" suffix trimmed, and matches no other login.
func TestWhichBotLoginsAreTheTrustedApp(t *testing.T) {
	for _, tc := range []struct {
		login, trustedApp string
		trusted           bool
	}{
		{"FacTory", "fACtory", true},
		{"factory[BOT]", "factory", false},
		{"factory[bot][bot]", "factory", false},
		{"factory-two", "factory", false},
		{"", "", false},
	} {
		t.Run(tc.login+"/"+tc.trustedApp, func(t *testing.T) {
			f := trustedItem()
			f.trust.LabelEvents[1].Actor = bot(tc.login)
			if tc.trusted {
				mustTrust(t, f, tc.trustedApp)
				return
			}
			mustRefuse(t, f, tc.trustedApp, backlog.ReasonLabelActorUntrusted)
		})
	}
}

func TestAnEditorWithNoLoginIsNotLookedUp(t *testing.T) {
	f := trustedItem()
	f.trust.Edits[1].Editor = user("")
	mustRefuse(t, f, "", backlog.ReasonEditorLacksWrite)
	if slices.Contains(f.permReads, "") {
		t.Error("an empty login was looked up")
	}
}

// Logins differing only in case are one account, looked up as first named.
func TestLoginsDifferingOnlyInCaseAreReadOnce(t *testing.T) {
	f := trustedItem()
	f.trust.Author = user("ALICE")
	f.trust.Edits = nil
	mustTrust(t, f, "")
	if want := []string{"alice"}; !slices.Equal(f.permReads, want) {
		t.Errorf("permission reads = %v, want %v", f.permReads, want)
	}
}

func TestAnEditANanosecondBeforeTheQueuingIsAllowed(t *testing.T) {
	f := trustedItem()
	f.trust.Edits[1].EditedAt = queued.Add(-time.Nanosecond)
	mustTrust(t, f, "")
}

// The latest queuing covers every edit before it, one that followed an earlier
// queuing included.
func TestAnEditBeforeTheLatestQueuingIsAllowed(t *testing.T) {
	f := trustedItem()
	f.trust.Edits = append(f.trust.Edits, github.BodyEdit{Editor: user("bob"), EditedAt: queued.Add(time.Minute)})
	f.trust.LabelEvents = append(f.trust.LabelEvents,
		github.LabelEvent{Label: backlog.LabelQueued, Actor: user("alice"), CreatedAt: queued.Add(2 * time.Minute)},
		github.LabelEvent{Label: backlog.LabelQueued, Added: true, Actor: user("alice"), CreatedAt: queued.Add(3 * time.Minute)})
	mustTrust(t, f, "")
}

func TestALateEditIsReportedInUTCToTheSecond(t *testing.T) {
	f := trustedItem()
	zone := time.FixedZone("east", 2*60*60)
	f.trust.Edits[1].EditedAt = queued.Add(500 * time.Millisecond).In(zone)
	f.trust.LabelEvents[1].CreatedAt = queued.In(zone)
	refusal := mustRefuse(t, f, "", backlog.ReasonEditedAfterQueued)
	want := "at 2026-11-01T11:00:00Z, not before it was queued at 2026-11-01T11:00:00Z"
	if !strings.Contains(refusal.Message, want) {
		t.Errorf("message = %q, want it to contain %q", refusal.Message, want)
	}
}

// The state is GitHub's text, so a message quotes it.
func TestTheStateInARefusalIsQuoted(t *testing.T) {
	f := trustedItem()
	f.issue.State = "a\nb"
	if refusal := mustRefuse(t, f, "", backlog.ReasonClosed); !strings.Contains(refusal.Message, `"a\nb"`) {
		t.Errorf("message = %q", refusal.Message)
	}
}

func TestAnUnreadableAuthorPermissionCannotBeDetermined(t *testing.T) {
	f := trustedItem()
	f.trust.Author = user("carol")
	f.permErr = map[string]error{"carol": errRead}
	_ = mustNotRead(t, f, "", backlog.ReasonPermissionUnreadable)
}

// Comments are the one place on an issue anybody who can see it writes, so
// the interface Verify reads through has no way to reach one.
func TestTheReaderCannotReadAComment(t *testing.T) {
	reader := reflect.TypeFor[backlog.Reader]()
	for i := range reader.NumMethod() {
		if name := reader.Method(i).Name; strings.Contains(strings.ToLower(name), "comment") {
			t.Errorf("backlog.Reader has %s, and no comment is ever read as work", name)
		}
	}
}

func TestAnUnreadableQueuerPermissionCannotBeDetermined(t *testing.T) {
	f := trustedItem()
	f.trust.LabelEvents[1].Actor = user("carol")
	f.permErr = map[string]error{"carol": errRead}
	_ = mustNotRead(t, f, "", backlog.ReasonPermissionUnreadable)
}

// Every argument reaches a request path or a comparison a caller outside this
// module may have read from a request of its own.
func TestVerifyRefusesAMalformedArgumentBeforeAnyRead(t *testing.T) {
	hash := hashOf(trustedBody)
	for name, tc := range map[string]struct {
		repo      string
		number    int
		app, hash string
	}{
		"repository": {repo: "octo/widgets/../x", number: 7, hash: hash},
		"number":     {repo: repo, number: 0, hash: hash},
		"App slug":   {repo: repo, number: 7, app: "factory[bot]", hash: hash},
		"hash":       {repo: repo, number: 7, hash: strings.ToUpper(hash)},
	} {
		t.Run(name, func(t *testing.T) {
			f := trustedItem()
			got, refusal, err := backlog.Verify(context.Background(), f, tc.repo, tc.number, tc.app, tc.hash)
			var unread *backlog.ReadError
			if got != nil || refusal != nil || err == nil || errors.As(err, &unread) {
				t.Errorf("Verify = %+v, %+v, %v, want an error that is not a failed read", got, refusal, err)
			}
			if len(f.issueReads) != 0 {
				t.Errorf("issues read: %v", f.issueReads)
			}
		})
	}
}
