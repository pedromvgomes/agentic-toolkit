package triagecheck

import (
	"os"
	"reflect"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
)

func (r *repo) raise(max int) result {
	r.t.Helper()
	return r.run(func(o Options) (int, error) {
		return reviewloop.Raise(o, reviewloop.RaiseOptions{Phase: "local", Max: max})
	})
}

// mustRaise raises the phase's cap to max and fails the test unless it did.
func (r *repo) mustRaise(max int) map[string]any {
	r.t.Helper()
	res := r.raise(max)
	if res.code != 0 || res.stderr != "" {
		r.t.Fatalf("raise to %d exited %d:\n%s", max, res.code, res.stderr)
	}
	return res.out(r.t)
}

// capped is a repository whose local phase spent a cap of one on a pass that
// landed a fix.
func capped(t *testing.T) (*repo, string) {
	t.Helper()
	r := newRepo(t)
	if res := r.begin(reviewloop.BeginOptions{Max: 1}); res.code != 0 {
		t.Fatalf("begin exited %d:\n%s", res.code, res.stderr)
	}
	sha := r.commit("a.go", 1)
	r.mustRecordPass([]any{finding("fp-1", "RED")}, []any{fixedBy("fp-1", sha)})
	wantFields(t, "the phase before the raise", r.status(), map[string]any{"next": "capped", "max": 1.0})
	return r, sha
}

// raisedFromTo is the from and to of every raise the ledger records.
func raisedFromTo(t *testing.T, ledger map[string]any) [][2]float64 {
	t.Helper()
	var out [][2]float64
	raised, _ := ledger["raised"].([]any)
	for _, raw := range raised {
		raise := raw.(map[string]any)
		if at, ok := raise["at"].(string); !ok || at == "" {
			t.Errorf("a raise records no time: %v", raise)
		}
		out = append(out, [2]float64{raise["from"].(float64), raise["to"].(float64)})
	}
	return out
}

// A raise lifts a capped phase's cap, so the phase answers what it would have
// with the larger cap, and a pass may begin again.
func TestRaiseReopensACappedPhaseForReview(t *testing.T) {
	r, sha := capped(t)
	out := r.mustRaise(3)
	wantFields(t, "raise", out, map[string]any{"max": 3.0, "raised_from": 1.0, "next": "review", "head": sha})
	wantFields(t, "status after the raise", r.status(), map[string]any{"next": "review", "max": 3.0, "passes": 1.0})
	if got := r.mustBegin("pass"); got["pass_number"] != 2.0 {
		t.Errorf("the pass after the raise is %v, want 2", got["pass_number"])
	}
}

// Every raise stays in the ledger, each starting where the one before it
// left the cap, and status prints them.
func TestRaiseRecordsEveryRaiseInTheLedger(t *testing.T) {
	r, _ := capped(t)
	r.mustRaise(3)
	if got, want := raisedFromTo(t, r.ledger()), [][2]float64{{1, 3}}; !reflect.DeepEqual(got, want) {
		t.Errorf("the ledger records raises %v, want %v", got, want)
	}
	r.mustRaise(reviewloop.RaiseCeiling)
	want := [][2]float64{{1, 3}, {3, reviewloop.RaiseCeiling}}
	if got := raisedFromTo(t, r.ledger()); !reflect.DeepEqual(got, want) {
		t.Errorf("the ledger records raises %v, want %v", got, want)
	}
	if got := raisedFromTo(t, r.status()); !reflect.DeepEqual(got, want) {
		t.Errorf("status prints raises %v, want %v", got, want)
	}
}

// A ledger no raise touched prints no raises.
func TestStatusPrintsNoRaisesForALedgerNeverRaised(t *testing.T) {
	r, _ := capped(t)
	if _, ok := r.status()["raised"]; ok {
		t.Error("status of a ledger never raised prints raises")
	}
	if _, ok := r.ledger()["raised"]; ok {
		t.Error("a ledger never raised records raises")
	}
}

// A raise never lowers or keeps the cap, and never lifts it past the ceiling;
// a refused raise leaves the ledger as it was.
func TestRaiseRefusesACapNotAboveTheCurrentOneOrAboveTheCeiling(t *testing.T) {
	r, _ := capped(t)
	before, err := os.ReadFile(r.ledgerFile())
	if err != nil {
		t.Fatal(err)
	}
	for _, max := range []int{-1, 0, 1} {
		wantFailure(t, "a raise to the cap or below", r.raise(max), "refused: --max must be above the current cap of 1\n")
	}
	wantFailure(t, "a raise past the ceiling", r.raise(reviewloop.RaiseCeiling+1), "refused: --max must be at most 10\n")
	after, err := os.ReadFile(r.ledgerFile())
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Errorf("a refused raise changed the ledger:\n%s\nwant:\n%s", after, before)
	}
}

// A step that is open when the cap is raised stays open.
func TestRaiseKeepsAnOpenStepOpen(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	wantFields(t, "raise", r.mustRaise(reviewloop.DefaultMax+1), map[string]any{"next": "open", "step": "pass", "max": float64(reviewloop.DefaultMax + 1)})
	r.mustRecordPass([]any{}, []any{})
	wantFields(t, "status", r.status(), map[string]any{"next": "clean", "max": float64(reviewloop.DefaultMax + 1)})
}
