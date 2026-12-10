package usage

import (
	"os"
	"path/filepath"
	"testing"
)

// writeOnly opens a file of n bytes that cannot be read, so every read of it
// fails while Stat succeeds.
func writeOnly(t *testing.T, n int) *os.File {
	t.Helper()
	path := filepath.Join(t.TempDir(), "t.jsonl")
	if err := os.WriteFile(path, make([]byte, n), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func TestAPrefixThatCannotBeReadHasNoDigest(t *testing.T) {
	f := writeOnly(t, 100)
	if d, err := prefixDigest(f, 50); err == nil || d != "" {
		t.Errorf("prefixDigest = %q, %v; want no digest and the read error", d, err)
	}
}

func TestAResumePointWhosePrefixCannotBeReadIsNotResumable(t *testing.T) {
	f := writeOnly(t, 100)
	if ok, err := resumable(f, Resume{Offset: 50}); ok || err == nil {
		t.Errorf("resumable = %v, %v; want false and the read error", ok, err)
	}
}

func TestTheDigestCoversThePrefixLength(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jsonl")
	body := make([]byte, 3*resumeWindow)
	for i := range body {
		body[i] = 'a'
	}
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	short, err := prefixDigest(f, 2*resumeWindow+1)
	if err != nil {
		t.Fatal(err)
	}
	long, err := prefixDigest(f, 2*resumeWindow+2)
	if err != nil {
		t.Fatal(err)
	}
	if short == long {
		t.Error("prefixes of different lengths over identical bytes have one digest")
	}
}
