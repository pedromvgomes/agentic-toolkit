package reviewloop

import "testing"

// A claim the owner never recorded is noted once per fingerprint and HEAD, so
// a retried step does not grow the list, and the note leaves the open step
// as it is.
func TestARefusedAcceptanceIsNotedOncePerHead(t *testing.T) {
	r := newRepo(t)
	ledger := r.mustLoad()
	defer ledger.Release()
	before := ledger.doc["open"]
	if !ledger.NoteRefusedAcceptances([]string{"fp-1", "fp-2", "fp-1"}, "abc", 1) {
		t.Fatal("the first claims were not noted")
	}
	if ledger.NoteRefusedAcceptances([]string{"fp-2", "fp-1"}, "abc", 1) {
		t.Error("claims already noted at that HEAD were noted again")
	}
	if !ledger.NoteRefusedAcceptances([]string{"fp-1"}, "def", 1) {
		t.Error("a claim at another HEAD was not noted")
	}
	if got := len(ledger.doc["refused_acceptances"].([]any)); got != 3 {
		t.Errorf("the ledger notes %d refused acceptances, want 3", got)
	}
	if ledger.doc["open"] == nil || ledger.doc["open"].(obj)["step"] != before.(obj)["step"] {
		t.Errorf("noting a claim changed the open step: %v", ledger.doc["open"])
	}
}
