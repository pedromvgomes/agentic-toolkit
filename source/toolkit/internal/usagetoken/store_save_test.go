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

func TestCheckDestinationCreatesAnAbsentStateDirectoryAndPassesIt(t *testing.T) {
	path := isolate(t)
	if err := usagetoken.CheckDestination(); err != nil {
		t.Errorf("CheckDestination refused an absent state directory: %v", err)
	}
	info, err := os.Lstat(filepath.Dir(path))
	if err != nil {
		t.Fatalf("CheckDestination did not create the state directory: %v", err)
	}
	if !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Errorf("the state directory is %s, want a directory of mode 0700", info.Mode())
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("CheckDestination wrote a token file: %v", err)
	}
	if err := usagetoken.CheckDestination(); err != nil {
		t.Errorf("CheckDestination refused an ordinary state directory: %v", err)
	}
	writeTokenFile(t, path, parsedToken(t).String()+"\n", 0o600)
	if err := usagetoken.CheckDestination(); err != nil {
		t.Errorf("CheckDestination refused a state directory holding a token file: %v", err)
	}
}

func TestCheckDestinationRefusesADirectoryAtTheTokenPath(t *testing.T) {
	path := isolate(t)
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := usagetoken.CheckDestination(); err == nil || !strings.Contains(err.Error(), path) {
		t.Errorf("CheckDestination = %v, want the directory at %s refused", err, path)
	}
	if info, err := os.Lstat(path); err != nil || !info.IsDir() {
		t.Errorf("the directory at the token path is gone: %v", err)
	}
}

func TestCheckDestinationRefusesAStateRootThatCannotBeWritten(t *testing.T) {
	// A state root that is a regular file holds no directory, whatever the
	// account creating one.
	stateRoot := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(stateRoot, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", stateRoot)
	t.Setenv(usagetoken.EnvVar, "")
	err := usagetoken.CheckDestination()
	if err == nil {
		t.Fatal("CheckDestination passed a state directory that cannot be created")
	}
	if !strings.Contains(err.Error(), stateRoot) {
		t.Errorf("CheckDestination error %q does not name the state root %s", err, stateRoot)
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
