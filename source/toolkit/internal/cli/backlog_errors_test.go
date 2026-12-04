package cli

import (
	"strings"
	"testing"
)

// A read with no token to make it with hands back no client and no source, so
// nothing downstream can name a source that never supplied one.
func TestABacklogReaderWithNoTokenReturnsNoSource(t *testing.T) {
	reader, source, err := backlogReader(clientSeam{getenv: environment(nil)}, "acme/widgets")
	if err == nil {
		t.Fatal("a reader was built with no token")
	}
	if reader != nil || source != "" {
		t.Errorf("got reader %v and source %q beside the error", reader, source)
	}
}

// A --repo that is not owner/repo is refused with no repository beside the
// error.
func TestABacklogSyncRepoThatIsNotARepositoryReturnsNone(t *testing.T) {
	repo, err := backlogSyncRepo(&Env{WorkDir: t.TempDir()}, "not-a-repository")
	if err == nil || !strings.Contains(err.Error(), "--repo") {
		t.Fatalf("err = %v, want a --repo refusal", err)
	}
	if repo != "" {
		t.Errorf("repo = %q beside the error", repo)
	}
}

// ghLookupNote adds nothing to a refusal when gh was not asked.
func TestAGhLookupNoteIsEmptyWhenGhWasNotAsked(t *testing.T) {
	if note := ghLookupNote(nil); note != "" {
		t.Errorf("note = %q, want none", note)
	}
}
