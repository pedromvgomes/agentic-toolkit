//go:build unix

package tests

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

func TestASecondDeliveryCannotStartUntilTheFirstReleases(t *testing.T) {
	s, stateDir, _ := newStore(t)
	other, err := usagestate.Open(stateDir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	release, ok, err := s.TryDeliver()
	if err != nil || !ok {
		t.Fatalf("first TryDeliver = ok %v, err %v; want the lock", ok, err)
	}
	if _, ok, err := other.TryDeliver(); err != nil || ok {
		t.Fatalf("second TryDeliver while the first holds it = ok %v, err %v; want not ok and no error", ok, err)
	}
	if err := release(); err != nil {
		t.Fatalf("release: %v", err)
	}
	again, ok, err := other.TryDeliver()
	if err != nil || !ok {
		t.Fatalf("TryDeliver after release = ok %v, err %v; want the lock", ok, err)
	}
	if err := again(); err != nil {
		t.Fatalf("release: %v", err)
	}
}

func TestStagingGoesOnWhileADeliveryHoldsItsLock(t *testing.T) {
	s, _, tdir := newStore(t)
	file := transcript(t, tdir, "a.jsonl")

	release, ok, err := s.TryDeliver()
	if err != nil || !ok {
		t.Fatalf("TryDeliver = ok %v, err %v; want the lock", ok, err)
	}
	defer func() { _ = release() }()

	mustStage(t, s, file, rows("m1"))
	if got := len(mustPending(t, s)); got != 1 {
		t.Fatalf("%d batches pending, want 1", got)
	}
	if err := s.RecordFlush(time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("RecordFlush while delivering: %v", err)
	}
}

func TestTryDeliverRefusesASymlinkAtTheLockPath(t *testing.T) {
	s, stateDir, _ := newStore(t)
	target := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.Symlink(target, filepath.Join(stateDir, "deliver.lock")); err != nil {
		t.Fatal(err)
	}

	if _, ok, err := s.TryDeliver(); err == nil || ok {
		t.Fatalf("TryDeliver through a symlink = ok %v, err %v; want an error", ok, err)
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Errorf("the symlink's target was created: %v", err)
	}
}
