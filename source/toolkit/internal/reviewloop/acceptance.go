package reviewloop

import (
	"maps"

	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
)

// Acceptance is an owner's acceptance of a finding as the ledger holds it,
// under acceptances. The ledger keeps every acceptance recorded; the triage
// checker decides what one is worth to a pass.
type Acceptance struct {
	Fingerprint string
	// Head is HEAD when the acceptance was recorded, and Time when it was.
	Head string
	Time string
	// Step and Pass name the step open when it was recorded. InStep is false
	// for an acceptance recorded while no step was open, which names none.
	Step   string
	Pass   int64
	InStep bool
}

// Doc is the acceptance as the ledger stores it.
func (a Acceptance) Doc() obj {
	out := obj{"fingerprint": a.Fingerprint, "head": a.Head, "time": a.Time}
	if a.InStep {
		out["step"], out["pass"] = a.Step, a.Pass
	}
	return out
}

// Covers reports whether a was recorded while open was open: it names the
// open step and its pass. One that names no step was recorded while none was
// open, and covers none. With no step open, the zero OpenStep, there is
// nothing to cover, and every acceptance stands.
func (a Acceptance) Covers(open OpenStep) bool {
	if open.Step == "" {
		return true
	}
	if !a.InStep {
		return false
	}
	return a.Step == open.Step && a.Pass == open.Pass
}

func acceptanceOf(raw any) Acceptance {
	a := raw.(obj)
	_, inStep := a["pass"]
	return Acceptance{Fingerprint: ledgerdoc.AsString(a["fingerprint"]), Head: ledgerdoc.AsString(a["head"]),
		Time: ledgerdoc.AsString(a["time"]), Step: ledgerdoc.AsString(a["step"]), Pass: ledgerdoc.AsInt(a["pass"]),
		InStep: inStep}
}

// Acceptances is the owner's acceptances the ledger holds, by fingerprint: the
// latest recorded for each.
func (l *Ledger) Acceptances() map[string]Acceptance {
	return ownerAcceptances(l.doc)
}

func ownerAcceptances(ledger obj) map[string]Acceptance {
	out := map[string]Acceptance{}
	for _, raw := range ledgerdoc.AsList(ledger["acceptances"]) {
		a := acceptanceOf(raw)
		out[a.Fingerprint] = a
	}
	return out
}

// AddAcceptance records the owner's acceptance of fingerprint at head, now,
// in the step open, and returns it.
func (l *Ledger) AddAcceptance(fingerprint, head string, open OpenStep) Acceptance {
	a := Acceptance{Fingerprint: fingerprint, Head: head, Time: now(), Step: open.Step, Pass: open.Pass, InStep: open.Step != ""}
	l.doc["acceptances"] = append(ledgerdoc.AsList(l.doc["acceptances"]), a.Doc())
	return a
}

// NoteRefusedAcceptances adds to refused_acceptances each of fingerprints, a
// pass's claim of an acceptance the owner never recorded, at head in pass,
// and reports whether it added any. A fingerprint already noted at that head
// is not noted again, so a retried step does not grow the list. The note
// leaves the open step as it is.
func (l *Ledger) NoteRefusedAcceptances(fingerprints []string, head string, pass int64) bool {
	noted := map[[2]string]bool{}
	for _, raw := range ledgerdoc.AsList(l.doc["refused_acceptances"]) {
		r := raw.(obj)
		noted[[2]string{ledgerdoc.AsString(r["fingerprint"]), ledgerdoc.AsString(r["head"])}] = true
	}
	added := false
	for _, fp := range fingerprints {
		key := [2]string{fp, head}
		if noted[key] {
			continue
		}
		noted[key] = true
		l.doc["refused_acceptances"] = append(ledgerdoc.AsList(l.doc["refused_acceptances"]),
			obj{"fingerprint": fp, "head": head, "time": now(), "pass": pass})
		added = true
	}
	return added
}

// standingAcceptances is the entry each finding that stands accepted was accepted
// in, in the order each fingerprint was first recorded. A fingerprint a later pass
// fixed, or decided otherwise, is not accepted. A remark decides nothing, so it
// neither replaces an acceptance nor stands as one, and a dismissal as the risk of
// an accepted finding rests on the owner's decision, so it leaves it standing.
func standingAcceptances(ledger obj) []obj {
	var order []string
	latest := map[string]obj{}
	for _, raw := range ledgerdoc.AsList(ledger["entries"]) {
		e := raw.(obj)
		if Remark(e) || (e["outcome"] == "dismissed" && e["same_as"] != nil) {
			continue
		}
		fp := ledgerdoc.AsString(e["fingerprint"])
		if _, ok := latest[fp]; !ok {
			order = append(order, fp)
		}
		latest[fp] = e
	}
	var out []obj
	for _, fp := range order {
		if e := latest[fp]; e["outcome"] == "accepted" {
			out = append(out, e)
		}
	}
	return out
}

// StandingAcceptance is the entry fingerprint stands accepted in, and false when it
// does not.
func (l *Ledger) StandingAcceptance(fingerprint string) (obj, bool) {
	for _, e := range standingAcceptances(l.doc) {
		if e["fingerprint"] == fingerprint {
			return e, true
		}
	}
	return nil, false
}

// AcceptedHead is the commit the pass that recorded accepted began at, which is the
// code the finding the owner read describes, and "" when the ledger holds no such
// pass. The owner accepts later, once fixes of the same pass may have landed, so HEAD
// at that time would pass off what those fixes changed as accepted.
func (l *Ledger) AcceptedHead(accepted obj) string { return acceptedHead(l.doc, accepted) }

func acceptedHead(ledger, accepted obj) string {
	for _, raw := range ledgerdoc.AsList(ledger["steps"]) {
		if s := raw.(obj); s["step"] == "pass" && s["pass"] == accepted["pass"] {
			return ledgerdoc.AsString(s["head_before"])
		}
	}
	return ""
}

// acceptanceSummary adds to out what status prints of the owner's
// acceptances: the findings that stand accepted, every acceptance the owner
// recorded and whether it covers the open step, and every acceptance a pass
// claimed that the owner had not recorded.
func acceptanceSummary(ledger, out obj) {
	// accepted_findings is what the triager is handed to tell a finding of an
	// accepted risk by: the review's own words, none of the triage's, and the head
	// the code is compared with.
	var accepted, findings []any
	for _, e := range standingAcceptances(ledger) {
		accepted = append(accepted, obj{"fingerprint": e["fingerprint"], "tracked": e["tracked"]})
		if f, ok := e["finding"].(obj); ok {
			f = maps.Clone(f)
			f["accepted_head"] = acceptedHead(ledger, e)
			findings = append(findings, f)
		}
	}
	if len(accepted) > 0 {
		out["accepted"] = accepted
	}
	if len(findings) > 0 {
		out["accepted_findings"] = findings
	}
	// covers_open_step says whether `triage record` on the open step takes
	// the acceptance. With no step open there is no step to cover, so it is
	// false on every row, though Covers lets every acceptance stand then.
	open := openStepOf(ledger)
	var owner []any
	for _, raw := range ledgerdoc.AsList(ledger["acceptances"]) {
		a := acceptanceOf(raw)
		owner = append(owner, obj{"fingerprint": a.Fingerprint, "head": a.Head, "time": a.Time,
			"covers_open_step": open.Step != "" && a.Covers(open)})
	}
	if len(owner) > 0 {
		out["owner_acceptances"] = owner
	}
	claimed := map[string]bool{}
	var refused []any
	for _, raw := range ledgerdoc.AsList(ledger["refused_acceptances"]) {
		r := raw.(obj)
		claimed[ledgerdoc.AsString(r["fingerprint"])] = true
		refused = append(refused, obj{"fingerprint": r["fingerprint"], "head": r["head"], "time": r["time"], "pass": r["pass"]})
	}
	if len(refused) > 0 {
		out["refused_acceptances"] = refused
	}
	// An accepted finding a pass claimed before the owner had recorded its
	// acceptance is marked, so the order of claim and record stays visible.
	for _, raw := range ledgerdoc.AsList(out["accepted"]) {
		if a := raw.(obj); claimed[ledgerdoc.AsString(a["fingerprint"])] {
			a["accepted_after_refused_claim"] = true
		}
	}
}
