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
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		t.Errorf("the token file is %s, want a regular file of mode 0600", info.Mode())
	}
}

func TestSaveRefusesAStateDirectoryOthersCanWriteAndWritesNothing(t *testing.T) {
	for _, mode := range []os.FileMode{0o720, 0o702, 0o777} {
		t.Run(mode.String(), func(t *testing.T) {
			path := isolate(t)
			dir := filepath.Dir(path)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dir, mode); err != nil {
				t.Fatal(err)
			}
			tok := parsedToken(t)
			_, err := usagetoken.Save(tok)
			if err == nil {
				t.Fatalf("Save wrote to a state directory of mode %s", mode)
			}
			if strings.Contains(err.Error(), tok.String()) {
				t.Errorf("the error carries the token: %v", err)
			}
			if err := usagetoken.CheckDestination(); err == nil {
				t.Errorf("CheckDestination passed a state directory of mode %s", mode)
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
				t.Errorf("the state directory holds %v, %v; want nothing written", entries, err)
			}
		})
	}
}

func TestCheckDestinationPassesAnAbsentOrOrdinaryStateDirectory(t *testing.T) {
	path := isolate(t)
	if err := usagetoken.CheckDestination(); err != nil {
		t.Errorf("CheckDestination refused an absent state directory: %v", err)
	}
	if _, err := os.Lstat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Errorf("CheckDestination created the state directory: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := usagetoken.CheckDestination(); err != nil {
		t.Errorf("CheckDestination refused an ordinary state directory: %v", err)
	}
}

func TestCheckDestinationRefusesASymlinkedOrNonDirectoryStateDirectory(t *testing.T) {
	path := isolate(t)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), dir); err != nil {
		t.Fatal(err)
	}
	if err := usagetoken.CheckDestination(); err == nil || !strings.Contains(err.Error(), dir) {
		t.Errorf("CheckDestination = %v, want the symlinked state directory %s refused", err, dir)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := usagetoken.CheckDestination(); err == nil {
		t.Error("CheckDestination passed a state directory that is a file")
	}
}
