package reviewloop

import "testing"

// With no step open there is no step for an acceptance to miss, so every
// acceptance stands, one recorded in no step included. With a step open, one
// recorded in no step covers nothing.
func TestAnAcceptanceStandsWhileNoStepIsOpen(t *testing.T) {
	inPass := Acceptance{Fingerprint: "fp-1", Step: "pass", Pass: 1, InStep: true}
	inNoStep := Acceptance{Fingerprint: "fp-1"}
	open := OpenStep{Step: "pass", Pass: 1}
	for _, c := range []struct {
		name string
		a    Acceptance
		open OpenStep
		want bool
	}{
		{"one of a pass, no step open", inPass, OpenStep{}, true},
		{"one of no step, no step open", inNoStep, OpenStep{}, true},
		{"one of the open pass", inPass, open, true},
		{"one of no step, a pass open", inNoStep, open, false},
		{"one of another pass", inPass, OpenStep{Step: "pass", Pass: 2}, false},
	} {
		if got := c.a.Covers(c.open); got != c.want {
			t.Errorf("%s: Covers = %v, want %v", c.name, got, c.want)
		}
	}
}

// An acceptance is stored with the step it was recorded in, and one recorded
// in no step names none; either reads back as it was written.
func TestAnAcceptanceReadsBackAsItWasStored(t *testing.T) {
	for _, a := range []Acceptance{
		{Fingerprint: "fp-1", Head: "abc", Time: "t", Step: "pass", Pass: 2, InStep: true},
		{Fingerprint: "fp-2", Head: "abc", Time: "t"},
	} {
		doc := a.Doc()
		if _, named := doc["step"]; named != a.InStep {
			t.Errorf("%s: stored step present %v, want %v", a.Fingerprint, named, a.InStep)
		}
		if got := acceptanceOf(doc); got != a {
			t.Errorf("%s: read back %+v, want %+v", a.Fingerprint, got, a)
		}
	}
}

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

// A remark decides nothing, so a remark under an accepted fingerprint leaves
// the acceptance standing and is never one itself; a GREEN finding that
// carries a decision is triaged and replaces it as any entry does.
func TestARemarkNeitherReplacesNorStandsAsAnAcceptance(t *testing.T) {
	accepted := obj{"fingerprint": "fp-1", "severity": "RED", "decision": "accept", "outcome": "accepted", "tracked": "none"}
	remark := obj{"fingerprint": "fp-1", "severity": "GREEN", "outcome": "left"}
	got := standingAcceptances(obj{"entries": []any{accepted, remark}})
	if len(got) != 1 || got[0]["fingerprint"] != "fp-1" {
		t.Errorf("a remark after an acceptance left %v standing, want fp-1", got)
	}
	triaged := obj{"fingerprint": "fp-1", "severity": "GREEN", "decision": "escalate", "outcome": "left"}
	if got := standingAcceptances(obj{"entries": []any{accepted, triaged}}); len(got) != 0 {
		t.Errorf("a triaged GREEN entry after an acceptance left %v standing, want none", got)
	}
	if !Remark(remark) || Remark(triaged) || Remark(accepted) {
		t.Error("Remark does not tell a GREEN entry with no decision from a triaged one")
	}
}

// The head an acceptance is compared with is the one its own pass began at, and none
// when the ledger holds no such pass.
func TestAnAcceptanceIsComparedWithTheHeadItsPassBeganAt(t *testing.T) {
	ledger := &Ledger{doc: obj{"steps": []any{
		obj{"step": "pass", "pass": int64(1), "head_before": "one"},
		obj{"step": "check", "pass": int64(2), "head_before": "check"},
		obj{"step": "pass", "pass": int64(2), "head_before": "two"},
	}}}
	for pass, want := range map[int]string{1: "one", 2: "two", 3: ""} {
		if got := ledger.AcceptedHead(obj{"pass": int64(pass)}); got != want {
			t.Errorf("an acceptance of pass %d is compared with %q, want %q", pass, got, want)
		}
	}
}
