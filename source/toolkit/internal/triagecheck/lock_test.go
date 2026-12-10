package triagecheck

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// An acceptance made while a pass is being recorded lands in the same ledger:
// each writer holds the ledger's lock from load to save, so neither rewrites
// the ledger over the other's write.
func TestAnAcceptanceRacingARecordLosesNeither(t *testing.T) {
	r := newRepo(t)
	review := r.doc("review.json", obj{"findings": []any{}})
	report := r.doc("report.json", obj{"entries": []any{}})
	for i := range 20 {
		phase := fmt.Sprintf("race-%d", i)
		if res := r.begin(BeginOptions{Phase: phase, Step: "pass"}); res.code != 0 {
			t.Fatalf("begin %s exited %d:\n%s", phase, res.code, res.stderr)
		}
		var wg sync.WaitGroup
		codes := make([]int, 2)
		errs := make([]error, 2)
		stderr := make([]bytes.Buffer, 2)
		wg.Go(func() {
			codes[0], errs[0] = Record(Options{Dir: r.dir, Stderr: &stderr[0]},
				RecordOptions{Phase: phase, Findings: review, Report: report})
		})
		wg.Go(func() {
			codes[1], errs[1] = Accept(Options{Dir: r.dir, Stderr: &stderr[1]},
				AcceptOptions{Phase: phase, Fingerprint: "fp-1"})
		})
		wg.Wait()
		for n, what := range []string{"record", "accept"} {
			if errs[n] != nil || codes[n] != 0 {
				t.Fatalf("%s %s exited %d (%v):\n%s", what, phase, codes[n], errs[n], stderr[n].String())
			}
		}
		ledger := r.ledgerOf(phase)
		if ledger["open"] != nil {
			t.Errorf("%s: the recorded pass was lost: the step is still open", phase)
		}
		if got, _ := ledger["acceptances"].([]any); len(got) != 1 {
			t.Errorf("%s: the acceptance was lost: the ledger holds %d acceptances", phase, len(got))
		}
	}
}

// The ledger's lock is a file beside the ledger, under the git directory, so
// it never shows in the worktree.
func TestTheLedgersLockLivesBesideTheLedger(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	unlock, err := lockLedger(r.ledgerFile())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(r.ledgerFile() + ".lock"); err != nil {
		t.Errorf("no lock beside the ledger while it is held: %v", err)
	}
	unlock()
	if status := r.git("status", "--porcelain", "--ignored"); status != "" {
		t.Errorf("the worktree holds files the commands wrote:\n%s", status)
	}
}

// ledgerOf is the stored ledger of phase.
func (r *repo) ledgerOf(phase string) map[string]any {
	r.t.Helper()
	data, err := os.ReadFile(filepath.Join(filepath.Dir(r.ledgerFile()), phase+".json"))
	if err != nil {
		r.t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		r.t.Fatal(err)
	}
	return out
}
