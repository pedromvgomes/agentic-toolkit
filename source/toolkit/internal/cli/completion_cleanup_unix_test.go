//go:build unix

package cli

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestCompletionHeaderCheckDoesNotBlockOnAFIFO(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "agtk")
	writeCompletionFile(t, path, bashScript)
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}

	done := make(chan bool, 1)
	go func() { done <- hasCompletionHeader(path, info, completionHeaders["bash"]) }()
	select {
	case got := <-done:
		if got {
			t.Error("a FIFO swapped in for the file was accepted")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the header check blocked opening a FIFO")
	}
}
