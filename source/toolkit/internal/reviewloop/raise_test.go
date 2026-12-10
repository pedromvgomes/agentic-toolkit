package reviewloop

import (
	"fmt"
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

// A raise the ledger records names where it lifted the cap from and to, and
// the raises chain up to the ledger's max: one that does not is unreadable.
func TestALedgerWhoseRaisesDoNotHoldIsUnreadable(t *testing.T) {
	raised := func() obj {
		l := validLedger()
		l["max"] = 9
		l["raised"] = []any{obj{"from": 5, "to": 7, "at": "t"}, obj{"from": 7, "to": 9, "at": "t"}}
		return l
	}
	if err := checkShape(raised()); err != nil {
		t.Fatalf("a ledger with raises was refused: %v", err)
	}
	for _, c := range []struct {
		want   string
		mutate func(l obj)
	}{
		{"the ledger 'raised' is dict", func(l obj) { l["raised"] = obj{} }},
		{"raise 0 is a str, not an object", func(l obj) { l["raised"] = []any{"5"} }},
		{"raise 0 has no 'from'", func(l obj) { delete(l["raised"].([]any)[0].(obj), "from") }},
		{"raise 1 'to' is str", func(l obj) { l["raised"].([]any)[1].(obj)["to"] = "9" }},
		{"raise 0 has no 'at'", func(l obj) { delete(l["raised"].([]any)[0].(obj), "at") }},
		{"raise 0 lowers the cap from 5 to 5", func(l obj) { l["raised"].([]any)[0].(obj)["to"] = 5 }},
		{"raise 1 starts from 6, not the 7 the raise before it reached", func(l obj) { l["raised"].([]any)[1].(obj)["from"] = 6 }},
		{"raise 0 starts from 0, outside 1..10", func(l obj) {
			l["raised"] = []any{obj{"from": 0, "to": 3, "at": "t"}}
			l["max"] = 3
		}},
		{"raise 1 reaches 11, above 10", func(l obj) {
			l["max"] = 11
			l["raised"].([]any)[1].(obj)["to"] = 11
		}},
		{"the ledger 'max' is 12, not the 9 its last raise reached", func(l obj) { l["max"] = 12 }},
	} {
		l := raised()
		c.mutate(l)
		if err := checkShape(l); err == nil || err.Error() != c.want {
			t.Errorf("checkShape = %v, want %q", err, c.want)
		}
	}
	empty := validLedger()
	empty["raised"] = []any{}
	if err := checkShape(empty); err != nil {
		t.Errorf("a ledger with an empty list of raises was refused: %v", err)
	}
}

// A ledger that records no raise holds a max the loop could have begun with:
// one above the ceiling of --max, or below one, is a hand edit and the ledger
// is unreadable. One at the ceiling, which begin accepts, loads.
func TestALedgerWithNoRaiseAndAMaxOutsideTheCapIsUnreadable(t *testing.T) {
	ceiling := validLedger()
	ceiling["max"] = Cap
	if err := checkShape(ceiling); err != nil {
		t.Errorf("a ledger with no raise and a max at the ceiling was refused: %v", err)
	}
	for _, max := range []int{0, Cap + 1} {
		l := validLedger()
		l["max"] = max
		want := fmt.Sprintf("the ledger 'max' is %d, outside 1..10 with no raise recorded", max)
		if err := checkShape(l); err == nil || err.Error() != want {
			t.Errorf("max %d: checkShape = %v, want %q", max, err, want)
		}
	}
}
