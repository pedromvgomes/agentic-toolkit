package tests

import (
	"testing"
	"time"

	"go.pedromvgomes.dev/agentic-toolkit/backlog"
	"go.pedromvgomes.dev/agentic-toolkit/github"
)

// An item failing several conditions is refused for the first one judged. A
// refusal the issue or its history settles costs no permission read.
func TestWhichRefusalWinsOverAnother(t *testing.T) {
	label := func(names ...string) func(*fakeReader) {
		return func(f *fakeReader) { f.issue.Labels = append(f.issue.Labels, names...) }
	}
	lateEdit := github.BodyEdit{Editor: user("bob"), EditedAt: queued.Add(time.Hour)}
	for name, tc := range map[string]struct {
		alter []func(*fakeReader)
		want  backlog.Reason
		// unread is set in place of want where the item cannot be judged.
		unread backlog.ReadReason
	}{
		"a pull request before closed": {want: backlog.ReasonPullRequest, alter: []func(*fakeReader){
			func(f *fakeReader) { f.issue.PullRequest, f.issue.State = true, "closed" }}},
		"closed before the labels": {want: backlog.ReasonClosed, alter: []func(*fakeReader){
			func(f *fakeReader) { f.issue.State, f.issue.Labels = "closed", []string{backlog.LabelFeature} }}},
		"a Feature before its flags": {want: backlog.ReasonNotABacklogItem, alter: []func(*fakeReader){
			label(backlog.LabelStub, backlog.LabelFeature)}},
		"the kind before needs-info": {want: backlog.ReasonNotABacklogItem, alter: []func(*fakeReader){
			label(backlog.LabelNeedsInfo, backlog.LabelInitiative)}},
		"needs-info before stub": {want: backlog.ReasonNeedsInfo, alter: []func(*fakeReader){
			label(backlog.LabelStub, backlog.LabelNeedsInfo)}},
		"no queued event before a deleted author": {want: backlog.ReasonNoQueuedEvent, alter: []func(*fakeReader){
			func(f *fakeReader) { f.trust.LabelEvents, f.trust.Author = nil, nil }}},
		"an untimed event before a deleted author": {unread: backlog.ReasonHistoryUnreadable, alter: []func(*fakeReader){
			func(f *fakeReader) { f.trust.LabelEvents[1].CreatedAt, f.trust.Author = time.Time{}, nil }}},
		"a deleted author before a late edit": {want: backlog.ReasonAuthorDeleted, alter: []func(*fakeReader){
			func(f *fakeReader) { f.trust.Author, f.trust.Edits = nil, []github.BodyEdit{lateEdit} }}},
		"a deleted editor before a missing time": {want: backlog.ReasonEditorDeleted, alter: []func(*fakeReader){
			func(f *fakeReader) { f.trust.Edits[1] = github.BodyEdit{} }}},
		"a deleted editor before a late time": {want: backlog.ReasonEditorDeleted, alter: []func(*fakeReader){
			func(f *fakeReader) { f.trust.Edits[1] = github.BodyEdit{EditedAt: lateEdit.EditedAt} }}},
		"a deleted revision before its editor and time": {want: backlog.ReasonRevisionDeleted, alter: []func(*fakeReader){
			func(f *fakeReader) { f.trust.Edits[1] = github.BodyEdit{Deleted: true} }}},
		"the first revision that refuses": {want: backlog.ReasonEditedAfterQueued, alter: []func(*fakeReader){
			func(f *fakeReader) { f.trust.Edits = []github.BodyEdit{lateEdit, {Deleted: true}} }}},
	} {
		t.Run(name, func(t *testing.T) {
			f := trustedItem()
			for _, alter := range tc.alter {
				alter(f)
			}
			if tc.unread != "" {
				_ = mustNotRead(t, f, "", tc.unread)
			} else {
				mustRefuse(t, f, "", tc.want)
			}
			if len(f.permReads) != 0 {
				t.Errorf("permissions read: %v", f.permReads)
			}
		})
	}
}

// Who queued the item is judged before who wrote it, and, where the history is
// read, both before the hash.
func TestAnUntrustedQueuerIsReportedBeforeTheAuthorAndTheHash(t *testing.T) {
	f := trustedItem()
	f.trust.LabelEvents[1].Actor = user("mallory")
	f.trust.Author = user("trent")
	_, refusal, _ := verifyHash(t, f, "", hashOf("another body"))
	if refusal == nil || refusal.Reason != backlog.ReasonLabelActorUntrusted {
		t.Errorf("refusal = %+v, want %s", refusal, backlog.ReasonLabelActorUntrusted)
	}
}

// Without GraphQL the queuing, then the author's existence, then the hash are
// judged before any permission is read, and who queued before who wrote.
func TestWhichRefusalWinsWithoutGraphQL(t *testing.T) {
	queuedBy := func(f *fakeReader, login string) { f.labelEvents[1].Actor = user(login) }
	deleted := func(f *fakeReader) { f.issue.Author, f.issue.AuthorType = "", "" }
	for name, tc := range map[string]struct {
		alter func(*fakeReader)
		hash  string
		want  backlog.Reason
		reads int
	}{
		"unqueued before a deleted author": {hash: trustedBody, want: backlog.ReasonNoQueuedEvent, alter: func(f *fakeReader) {
			f.labelEvents = append(f.labelEvents, github.LabelEvent{Label: backlog.LabelQueued, CreatedAt: queued.Add(time.Minute)})
			deleted(f)
		}},
		"a deleted author before the hash": {hash: "another body", want: backlog.ReasonAuthorDeleted, alter: deleted},
		"the hash before any permission": {hash: "another body", want: backlog.ReasonBodyHashMismatch,
			alter: func(f *fakeReader) { queuedBy(f, "mallory") }},
		"the queuer before the author": {hash: trustedBody, want: backlog.ReasonLabelActorUntrusted, reads: 1, alter: func(f *fakeReader) {
			queuedBy(f, "mallory")
			f.issue.Author = "trent"
		}},
	} {
		t.Run(name, func(t *testing.T) {
			f := blockedItem()
			tc.alter(f)
			_, refusal, _ := verifyHash(t, f, "", hashOf(tc.hash))
			if refusal == nil || refusal.Reason != tc.want {
				t.Errorf("refusal = %+v, want %s", refusal, tc.want)
			}
			if len(f.permReads) != tc.reads {
				t.Errorf("permissions read: %v, want %d", f.permReads, tc.reads)
			}
		})
	}
}
