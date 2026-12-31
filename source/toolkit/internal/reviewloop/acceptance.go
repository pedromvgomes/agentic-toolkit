package reviewloop

import (
	"maps"
	"slices"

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

// AcceptedHead is the commit whose code the finding accepted records describes: the
// one its review read. The owner reads the finding as reported, so a later commit
// would pass off what changed in between as accepted. In the local phase the pass
// reviewed the commit it began at. On a pull request the thread can be older than the
// pass, so the finding names the commit as reviewed_head, and one the local phase
// left open keeps the one read there, until a pass here fixed it: a report after that
// is of the code the fix left. It is "" when the ledger does not say.
func (l *Ledger) AcceptedHead(accepted obj) string {
	if l.doc["phase"] != "pr" {
		return l.passHead(ledgerdoc.AsInt(accepted["pass"]))
	}
	finding, _ := accepted["finding"].(obj)
	fixed := slices.ContainsFunc(l.Entries(), func(e obj) bool {
		return e["fingerprint"] == accepted["fingerprint"] && e["outcome"] == "fixed" && ledgerdoc.AsInt(e["pass"]) < ledgerdoc.AsInt(accepted["pass"]) // [lydite:exclude_from_mutation][conditional-boundary "<" -> "<=": a pass records a fingerprint once, and the accepted entry is not fixed, so no fixed one has its pass]
	})
	for _, raw := range ledgerdoc.AsList(l.doc["carried_in"]) {
		if c := raw.(obj); !fixed && c["fingerprint"] == accepted["fingerprint"] {
			finding, _ = c["finding"].(obj)
		}
	}
	return ledgerdoc.AsString(finding["reviewed_head"])
}

// passHead is the commit pass began at, the open one included, and "" when the
// ledger holds no such pass.
func (l *Ledger) passHead(pass int64) string {
	for _, raw := range ledgerdoc.AsList(l.doc["steps"]) {
		if s := raw.(obj); s["step"] == "pass" && ledgerdoc.AsInt(s["pass"]) == pass {
			return ledgerdoc.AsString(s["head_before"])
		}
	}
	if open := openStepOf(l.doc); open.Step == "pass" && open.Pass == pass {
		return open.Head
	}
	return ""
}

// acceptedFindings is what the triager and the Dismissal check are handed to tell a
// finding of an accepted risk by: each finding the owner accepted in the review's own
// words, none of the triage's, with what changed since the code it describes: the files,
// and which lines of its own, never their text, since status prints to a terminal and a
// log. One git cannot compare has neither. An acceptance a later pass decided
// otherwise is listed, with stands false, while a dismissal resting on it awaits the
// check, which judges it against what the owner accepted.
func (l *Ledger) acceptedFindings() []any {
	var order []string
	accepted, named := map[string]obj{}, map[string]bool{}
	for _, e := range l.Entries() {
		fp := ledgerdoc.AsString(e["fingerprint"])
		if e["outcome"] == "accepted" {
			if accepted[fp] == nil {
				order = append(order, fp)
			}
			accepted[fp] = e
		}
		if awaits(e) {
			named[ledgerdoc.AsString(e["same_as"])] = true
		}
	}
	var out []any
	for _, fp := range order {
		_, stands := l.StandingAcceptance(fp)
		f, ok := accepted[fp]["finding"].(obj)
		if !ok || !stands && !named[fp] {
			continue
		}
		f = maps.Clone(f)
		head := l.AcceptedHead(accepted[fp])
		f["accepted_head"], f["stands"] = head, stands
		files, err := l.repo.ChangedSince(head)
		changed, linesErr := l.repo.ChangedLines(head, ledgerdoc.AsString(f["path"]))
		if err == nil && linesErr == nil {
			lines := []any{}
			for _, h := range changed {
				lines = append(lines, obj{"line": h.First, "added": h.Added, "removed": h.Removed})
			}
			f["changed_files"], f["changed_lines"] = ledgerdoc.StrsToAny(ledgerdoc.SortedKeys(files)), lines
		}
		out = append(out, f)
	}
	return out
}

// acceptanceSummary adds to out what status prints of the owner's
// acceptances: the findings that stand accepted, every acceptance the owner
// recorded and whether it covers the open step, and every acceptance a pass
// claimed that the owner had not recorded.
func acceptanceSummary(ledger, out obj) {
	var accepted []any
	for _, e := range standingAcceptances(ledger) {
		accepted = append(accepted, obj{"fingerprint": e["fingerprint"], "tracked": e["tracked"]})
	}
	if len(accepted) > 0 {
		out["accepted"] = accepted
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
