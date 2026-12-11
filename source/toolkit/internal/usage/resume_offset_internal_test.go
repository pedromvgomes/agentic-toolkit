package usage

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestAResumeAtOffsetOneIsResumedFromThatOffset(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jsonl")
	if err := os.WriteFile(path, []byte("\n\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := prefixDigest(f, 1)
	_ = f.Close()
	if err != nil {
		t.Fatal(err)
	}
	res, err := ParseFileFrom(context.Background(), path, Options{}, Resume{Offset: 1, Digest: digest})
	if err != nil {
		t.Fatal(err)
	}
	if res.From != 1 {
		t.Errorf("From = %d, want 1: a one-byte prefix whose digest matches is resumed", res.From)
	}
}
