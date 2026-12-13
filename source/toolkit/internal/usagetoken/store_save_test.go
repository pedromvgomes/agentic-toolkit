//go:build unix

package usagetoken_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

func TestSaveRefusesATokenLongerThanTheFileReadsBackAndKeepsTheStoredOne(t *testing.T) {
	path := isolate(t)
	if _, err := usagetoken.Save(parsedToken(t)); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	huge, err := usagetoken.Parse(mint("https://usage.example.com/"+strings.Repeat("a", 64<<10), "k1"))
	if err != nil {
		t.Fatalf("the oversized token does not parse: %v", err)
	}

	if _, err := usagetoken.Save(huge); err == nil {
		t.Error("Save accepted a token longer than the token file reads back")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(before) {
		t.Errorf("the stored token file changed: %v", err)
	}
}

func TestSaveRefusesASymlinkedStateDirectoryAndWritesNothingThroughIt(t *testing.T) {
	path := isolate(t)
	dir := filepath.Dir(path)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, dir); err != nil {
		t.Fatal(err)
	}
	tok := parsedToken(t)

	_, err := usagetoken.Save(tok)
	if err == nil {
		t.Fatal("Save wrote through a symlinked state directory")
	}
	if strings.Contains(err.Error(), tok.String()) {
		t.Errorf("the error carries the token: %v", err)
	}
	entries, rerr := os.ReadDir(target)
	if rerr != nil || len(entries) != 0 {
		t.Errorf("the symlink's target was written to: %v %v", entries, rerr)
	}
}

func TestSaveStillWritesATokenToAnOrdinaryStateDirectory(t *testing.T) {
	path := isolate(t)
	got, err := usagetoken.Save(parsedToken(t))
	if err != nil || got != path {
		t.Fatalf("Save = %q, %v", got, err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Error(err)
	}
}
