package reviewloop

import (
	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
)

func passes(ledger obj) int64 {
	var n int64
	for _, s := range ledgerdoc.AsList(ledger["steps"]) {
		if s.(obj)["step"] == "pass" {
			n++
		}
	}
	return n
}

// awaitingCheck is how many dismissals and deferrals no Dismissal check has
// judged. It reads each entry's dismissal_check as recorded: a dismissal a
// later fix superseded is marked so when the fix is recorded.
func awaitingCheck(ledger obj) int {
	n := 0
	for _, raw := range ledgerdoc.AsList(ledger["entries"]) {
		if awaits(raw.(obj)) {
			n++
		}
	}
	return n
}

// state is what the phase does next: review, check, clean, left, stalled,
// capped, unreliable or open.
//
// A step stalls the phase only by the findings it left unfixed. An accepted
// finding is not unfixed, and the Dismissal check does not judge it, so a pass
// whose findings were all fixed, dismissed, deferred or accepted leaves the
// phase to review its fixes, or clean.
//
// Left is clean but for findings left for a person: the phase has nothing
// more to do, and it is not clean while one of them stands.
//
// Clean holds for the head it was reached at. Commits past that head are
// unreviewed, and a later review of them can report findings the ledger has
// no entry for, so a clean phase whose HEAD has moved on reopens: the next
// pass reviews from the clean head to HEAD and counts against the cap.
func (l *Ledger) state() (obj, error) {
	ledger := l.doc
	if ledgerdoc.Truthy(ledger["unreliable"]) {
		return obj{"next": "unreliable", "reason": ledger["unreliable"]}, nil
	}
	if open, ok := ledger["open"].(obj); ok {
		current, err := l.git.Head()
		if err != nil {
			return nil, err
		}
		return obj{"next": "open", "step": open["step"], "began_at": open["head"],
			"head_moved": current != ledgerdoc.AsString(open["head"])}, nil
	}
	steps := ledgerdoc.AsList(ledger["steps"])
	if len(steps) == 0 {
		return obj{"next": "review", "base": nil}, nil
	}
	last := steps[len(steps)-1].(obj)
	max := ledgerdoc.AsInt(ledger["max"])
	if ledgerdoc.Truthy(last["unfixed"]) {
		return obj{"next": "stalled", "standing": last["unfixed"]}, nil
	}
	if ledgerdoc.Truthy(last["commits"]) {
		// The range ends at HEAD, not at the step's head_after: a commit made
		// since, while the phase sat capped or between steps, is otherwise
		// outside every pass's range, and the next pass opens at HEAD.
		current, err := l.git.Head()
		if err != nil {
			return nil, err
		}
		if passes(ledger) >= max {
			unreviewed, err := l.git.CommitsBetween(ledgerdoc.AsString(last["head_before"]), current)
			if err != nil {
				return nil, err
			}
			return obj{"next": "capped", "unreviewed": ledgerdoc.StrsToAny(unreviewed)}, nil
		}
		return obj{"next": "review", "base": last["head_before"], "head": current}, nil
	}
	if awaitingCheck(ledger) > 0 {
		return obj{"next": "check"}, nil
	}
	current, err := l.git.Head()
	if err != nil {
		return nil, err
	}
	cleanAt := ledgerdoc.AsString(last["head_after"])
	if current != cleanAt {
		unreviewed, err := l.git.CommitsBetween(cleanAt, current)
		if err != nil {
			return nil, err
		}
		if passes(ledger) >= max {
			return obj{"next": "capped", "unreviewed": ledgerdoc.StrsToAny(unreviewed), "clean_at": cleanAt}, nil
		}
		return obj{"next": "review", "base": cleanAt, "head": current, "reopened": true, "clean_at": cleanAt}, nil
	}
	left := map[string]bool{}
	for _, raw := range ledgerdoc.AsList(ledger["entries"]) {
		if e := raw.(obj); e["outcome"] == "left" {
			left[ledgerdoc.AsString(e["fingerprint"])] = true
		}
	}
	if len(left) > 0 {
		return obj{"next": "left", "standing": ledgerdoc.StrsToAny(ledgerdoc.SortedKeys(left))}, nil
	}
	return obj{"next": "clean"}, nil
}

// OriginBase is the base the phase's first pass recorded, or "" when it
// recorded none.
func (l *Ledger) OriginBase() string {
	return ledgerdoc.AsString(l.doc["origin_base"])
}

// Summary is what status prints of the ledger and what the phase does next,
// with extra's fields added.
func (l *Ledger) Summary(extra obj) (obj, error) {
	ledger := l.doc
	out := obj{
		"ledger":               l.path,
		"phase":                ledger["phase"],
		"branch":               ledger["branch"],
		"max":                  ledger["max"],
		"passes":               passes(ledger),
		"dismissals_unchecked": awaitingCheck(ledger),
	}
	st, err := l.state()
	if err != nil {
		return nil, err
	}
	for k, v := range st {
		out[k] = v
	}
	if ledgerdoc.Truthy(ledger["origin_base"]) {
		out["origin_base"] = ledger["origin_base"]
	}
	if ledgerdoc.Truthy(ledger["raised"]) {
		out["raised"] = ledger["raised"]
	}
	if open, ok := ledger["open"].(obj); ok && open["reviewed"] != nil {
		out["reviewed"] = open["reviewed"]
	}
	var deferred []any
	for _, raw := range ledgerdoc.AsList(ledger["entries"]) {
		if e := raw.(obj); e["outcome"] == "deferred" {
			deferred = append(deferred, obj{"fingerprint": e["fingerprint"], "issue": e["issue"]})
		}
	}
	if len(deferred) > 0 {
		out["deferred"] = deferred
	}
	acceptanceSummary(ledger, out)
	for k, v := range extra {
		out[k] = v
	}
	return out, nil
}
