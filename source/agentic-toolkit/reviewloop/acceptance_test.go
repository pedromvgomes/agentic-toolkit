package reviewloop

import (
	"testing"
)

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

// The latest acceptance recorded of a finding is the one that counts.
func TestTheLatestAcceptanceOfAFindingIsKept(t *testing.T) {
	l := New(obj{"acceptances": []any{
		Acceptance{Fingerprint: "a", Head: "old"}.Doc(), Acceptance{Fingerprint: "b", Head: "b"}.Doc(), Acceptance{Fingerprint: "a", Head: "new"}.Doc()}}, nil)
	if got := l.Acceptances(); len(got) != 2 || got["a"].Head != "new" || got["b"].Head != "b" {
		t.Errorf("the acceptances are %+v, want a at new and b", got)
	}
}

// On a pull request an accepted finding is compared with the commit its review read:
// the one the local phase carried in, until a pass here fixed it.
func TestAnAcceptanceOnAPullRequestIsComparedWithTheCommitItsReviewRead(t *testing.T) {
	accepted := finding(3, "fp", "RED", "accept", "accepted")
	accepted["finding"] = obj{"reviewed_head": "here"}
	carried := []any{obj{"fingerprint": "other", "finding": obj{"reviewed_head": "elsewhere"}}, obj{"fingerprint": "fp", "finding": obj{"reviewed_head": "before"}}}
	for _, c := range []struct {
		name    string
		carried []any
		entries []any
		want    string
	}{
		{"found here", nil, []any{accepted}, "here"},
		{"carried in", carried, []any{accepted}, "before"},
		{"carried in and fixed here", carried, []any{fixed(2, "fp", "c1"), accepted}, "here"},
		{"carried in, another fixed here", carried, []any{fixed(2, "other", "c1"), accepted}, "before"},
	} {
		l := New(obj{"phase": "pr", "carried_in": c.carried, "entries": c.entries}, nil)
		if got := l.AcceptedHead(accepted); got != c.want {
			t.Errorf("%s: the acceptance is compared with %q, want %q", c.name, got, c.want)
		}
	}
}

// An acceptance a later pass decided otherwise is listed only while a dismissal rests
// on it, and says that it does not stand.
func TestAnAcceptanceReplacedIsListedOnlyWhileADismissalRestsOnIt(t *testing.T) {
	accepted := finding(1, "fp", "RED", "accept", "accepted")
	accepted["finding"] = obj{"issue": "x"}
	wordless := finding(1, "wordless", "RED", "accept", "accepted")
	rests := finding(3, "new", "RED", "dismiss", "dismissed")
	rests["same_as"] = "fp"
	l := New(obj{"entries": []any{accepted, wordless, fixed(2, "fp", "c1")}}, nil)
	if got := l.acceptedFindings(); got != nil {
		t.Errorf("an acceptance nothing rests on is listed: %v", got)
	}
	if got := l.StandingAcceptances(); len(got) != 1 || got[0]["fingerprint"] != "wordless" {
		t.Errorf("%v stands accepted, want wordless alone", got)
	}
	l.doc["entries"] = append(l.doc["entries"].([]any), rests)
	got := l.acceptedFindings()
	if len(got) != 1 || got[0].(obj)["issue"] != "x" || got[0].(obj)["stands"] != false {
		t.Errorf("the accepted findings are %v, want fp, which does not stand", got)
	}
}

// The account says which acceptances the open step takes, and which a pass claimed
// before the owner had recorded them.
func TestTheAccountTellsAnOwnersAcceptanceFromAClaim(t *testing.T) {
	entry := finding(1, "fp", "RED", "accept", "accepted")
	entry["tracked"] = "#4"
	doc := obj{"entries": []any{entry},
		"acceptances": []any{Acceptance{Fingerprint: "fp", Head: "h", Time: "t", Step: "pass", Pass: 2, InStep: true}.Doc(),
			Acceptance{Fingerprint: "none", Head: "h", Time: "t"}.Doc()},
		"refused_acceptances": []any{obj{"fingerprint": "fp", "head": "h", "time": "t", "pass": int64(1), "extra": "x"}}}
	account := func() obj {
		out := obj{}
		acceptanceSummary(doc, out)
		return out
	}
	covers := func(out obj) []any {
		var got []any
		for _, raw := range out["owner_acceptances"].([]any) {
			got = append(got, raw.(obj)["covers_open_step"])
		}
		return got
	}
	out := account()
	if got := covers(out); got[0] != false || got[1] != false {
		t.Errorf("with no step open the acceptances cover %v, want none", got)
	}
	if got, want := rendered(t, out["accepted"]), rendered(t, []any{obj{"fingerprint": "fp", "tracked": "#4", "accepted_after_refused_claim": true}}); got != want {
		t.Errorf("the accepted findings are\n%s\nwant\n%s", got, want)
	}
	if got, want := rendered(t, out["refused_acceptances"]), rendered(t, []any{obj{"fingerprint": "fp", "head": "h", "time": "t", "pass": int64(1)}}); got != want {
		t.Errorf("the refused acceptances are\n%s\nwant\n%s", got, want)
	}
	doc["open"] = obj{"step": "pass", "pass": int64(2)}
	if got := covers(account()); got[0] != true || got[1] != false {
		t.Errorf("with pass 2 open the acceptances cover %v, want the first alone", got)
	}
}
