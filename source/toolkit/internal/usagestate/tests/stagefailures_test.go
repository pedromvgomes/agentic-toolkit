//go:build unix

package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagerow"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

// displacingStore stages one batch, then returns a Store over the same
// directory bounded so that staging another row displaces it.
func displacingStore(t *testing.T, h usagestate.Hooks) (*usagestate.Store, string) {
	t.Helper()
	s, dir := newStore(t)
	mustStage(t, s, rows("m1"))
	bound := mustStats(t, s).PendingBytes
	tight, err := usagestate.OpenWith(dir, bound, h)
	if err != nil {
		t.Fatalf("OpenWith: %v", err)
	}
	return tight, dir
}

func TestStageFailsWhenADisplacedBatchCannotBeRead(t *testing.T) {
	var dir string
	hooks := usagestate.Hooks{AfterBatchWrite: func() error {
		replaceWithDir(t, filepath.Join(dir, "outbox", "00000001.json"))
		return nil
	}}
	var s *usagestate.Store
	s, dir = displacingStore(t, hooks)
	if _, err := s.Stage(rows("m2")); err == nil {
		t.Error("Stage returned no error with its displaced batch unreadable")
	}
}

func TestStageFailsWhenADisplacedBatchCannotBeRemoved(t *testing.T) {
	var dir string
	hooks := usagestate.Hooks{AfterBatchWrite: func() error {
		readOnly(t, filepath.Join(dir, "outbox"))
		return nil
	}}
	var s *usagestate.Store
	s, dir = displacingStore(t, hooks)
	if _, err := s.Stage(rows("m2")); err == nil {
		t.Error("Stage returned no error with its displaced batch undeletable")
	}
}

func TestStageFailsWhenTheOversizeRowsCannotBeLogged(t *testing.T) {
	s, dir := newStoreBound(t, 200)
	occupy(t, filepath.Join(dir, "rejected.log"))
	big := row("req_big")
	big.SessionID = strings.Repeat("s", 1000)

	res, err := s.Stage([]usagerow.Row{big})
	if err == nil || res.Rejected != 0 {
		t.Errorf("Stage = %+v, %v; want an error and no row counted rejected", res, err)
	}
}

func TestPendingAndStatsFailWhenTheOutboxCannotBeListed(t *testing.T) {
	s, dir := newStore(t)
	mustStage(t, s, rows("m1"))
	outbox := filepath.Join(dir, "outbox")
	if os.Geteuid() == 0 {
		t.Skip("root lists any directory")
	}
	if err := os.Chmod(outbox, 0o300); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(outbox, 0o700) })

	if bs, err := s.Pending(); err == nil {
		t.Errorf("Pending = %+v and no error from an unlistable Outbox", bs)
	}
	if st, err := s.Stats(); err == nil {
		t.Errorf("Stats = %+v and no error from an unlistable Outbox", st)
	}
}
