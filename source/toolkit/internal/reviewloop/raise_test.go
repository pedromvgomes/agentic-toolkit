package reviewloop

import (
	"os"
	"testing"
)

// A phase with no ledger, or one the loop cannot read, has no cap to
// raise; the lost ledger is left where it is.
func TestRaiseRefusesAPhaseWithNoLedger(t *testing.T) {
	r := newRepo(t)
	wantFailure(t, "a raise with no ledger", r.raise(3), "refused: no ledger whose cap to raise (absent): begin creates one\n")
	if _, err := os.Stat(r.ledgerFile()); !os.IsNotExist(err) {
		t.Errorf("a refused raise wrote a ledger: %v", err)
	}
	r.writeFile(".git/agtk-review-ledger/feat/local.json", "{")
	wantFailure(t, "a raise of a lost ledger", r.raise(3),
		"refused: no ledger whose cap to raise (unreadable: unexpected EOF): begin creates one\n")
	if body, err := os.ReadFile(r.ledgerFile()); err != nil || string(body) != "{" {
		t.Errorf("a refused raise moved or rewrote the lost ledger: %q, %v", body, err)
	}
}

// status and begin print the phase's rules base when the ledger holds one, a
// later pass is handed it, and a ledger without the key reads as one that never
// recorded any.
func TestThePhasePrintsAndHandsOnItsRulesBase(t *testing.T) {
	for _, recorded := range []bool{true, false} {
		r := newRepo(t)
		base := r.head()
		r.mustOpenReview()
		r.recordPass([]string{r.commit("a.go", 1)}, base)
		want := ""
		if recorded {
			want = base
			ledger, _, err := Load(r.dir, "local")
			if err != nil {
				t.Fatal(err)
			}
			ledger.SetRulesBase(base)
			err = ledger.Save()
			ledger.Release()
			if err != nil {
				t.Fatal(err)
			}
		}
		for what, out := range map[string]map[string]any{"status": r.status(), "begin": r.mustBegin("pass")} {
			if got, ok := out["rules_base"]; ok != recorded || (recorded && got != want) {
				t.Errorf("recorded %v: %s prints the rules base %v", recorded, what, got)
			}
		}
		if p := r.mustOpenReview(); p.RulesBase != want || p.OriginBase != base {
			t.Errorf("recorded %v: the later pass is handed the rules base %q and origin base %q", recorded, p.RulesBase, p.OriginBase)
		}
	}
}
