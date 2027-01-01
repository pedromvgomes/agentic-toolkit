package github

import (
	"context"
	"testing"
)

// A read whose ByViewer is cleared names no account, so no comment's login can match it.
func TestNoViewerNamesNoAccount(t *testing.T) {
	login, err := noViewer(context.Background())
	if login != "" || err != nil {
		t.Fatalf("noViewer() = %q, %v, want no login and no error", login, err)
	}
}
