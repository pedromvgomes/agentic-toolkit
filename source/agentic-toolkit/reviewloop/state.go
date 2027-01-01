package reviewloop

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"go.pedromvgomes.dev/agentic-toolkit/ledgerdoc"
)

// Passes is how many passes the phase has recorded.
func (l *Ledger) Passes() int64 { return passes(l.doc) }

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
		if Awaits(raw.(obj)) {
			n++
		}
	}
	return n
}

// HandedOn is the outcome of a finding worth fixing that no further fix is
// tried on in phase, because its redesign failed or it lands on one: carried
// to the pull request from the local phase, and asked of the owner on the
// pull request. It is neither unfixed, which stalls a phase, nor settled.
func HandedOn(phase string) string {
	if phase == "pr" {
		return "asked"
	}
	return "carried"
}

// StandingHandedOn is every finding that stands carried or asked, sorted.
func (l *Ledger) StandingHandedOn() []string { return handedOn(l.doc) }

// handedOn is every finding that stands carried or asked, sorted. Only a later
// fix of it, the owner's acceptance or their answer settles one: a real finding
// is not closed because its fix failed. An answer settles what the passes before
// it left open, and the next pass carries it out.
func handedOn(ledger obj) []string {
	standing := map[string]bool{}
	answers := bugAnswers(ledger)
	for _, raw := range ledgerdoc.AsList(ledger["entries"]) {
		e := raw.(obj)
		if Remark(e) {
			continue
		}
		fp := ledgerdoc.AsString(e["fingerprint"])
		switch e["outcome"] {
		case "carried", "asked":
			standing[fp] = !answers[fp].answers(ledgerdoc.AsInt(e["pass"]))
		case "fixed", "accepted":
			delete(standing, fp)
		}
	}
	maps.DeleteFunc(standing, func(_ string, stands bool) bool { return !stands })
	return ledgerdoc.SortedKeys(standing)
}

// Chains is the chains of the ledger's findings and more (chains).
func (l *Ledger) Chains(more ...ledgerdoc.Obj) [][]ledgerdoc.Obj { return chains(l.doc, more...) }

// chains groups the ledger's findings and more by the fixes they land on: a
// finding, the fix of it, every finding that landed on that fix, and so on.
// Findings carried from one chain redesigned before the pull request
// (redesigned_chain) are one chain too. Two chains one commit or finding joins
// are one. A finding that is none of fixed, on a fix or carried from a redesign
// is in none, and a chain may hold a single fix nothing landed on.
func chains(ledger obj, more ...obj) [][]obj {
	var out [][]obj
	add := func(e obj) {
		own, on, from := FixCommit(e), EntryLanding(e).Commit, ledgerdoc.AsString(e["redesigned_chain"])
		if own == "" && on == "" && from == "" {
			return
		}
		var joined []obj
		out = slices.DeleteFunc(out, func(chain []obj) bool {
			meets := slices.ContainsFunc(chain, func(f obj) bool {
				sha := FixCommit(f)
				return sha != "" && (sha == own || sha == on) || from != "" && f["redesigned_chain"] == from
			})
			if meets {
				joined = append(joined, chain...)
			}
			return meets
		})
		out = append(out, append(joined, e))
	}
	for _, raw := range ledgerdoc.AsList(ledger["entries"]) {
		add(raw.(obj))
	}
	for _, e := range more {
		add(e)
	}
	for _, chain := range out {
		slices.SortStableFunc(chain, func(a, b obj) int {
			return cmp.Compare(ledgerdoc.AsInt(a["pass"]), ledgerdoc.AsInt(b["pass"]))
		})
	}
	return out
}

// NextFix is what fixes a finding worth fixing that lands on a chain.
type NextFix int

const (
	// Correction is a plain fix: the chain's fix has had no correction.
	Correction NextFix = iota
	// Redesign is one fresh run that replaces every attempt in the chain.
	Redesign
	// NoFix is none: the chain was redesigned, and the finding is handed on.
	NoFix
)

// NextFix is what fixes a finding that lands on landing and was carried from
// the chain named from, either of which may be zero.
func (l *Ledger) NextFix(landing Landing, from string) NextFix {
	finding := obj{"next": true, "lands_on": landing.Doc(), "redesigned_chain": from}
	for _, chain := range chains(l.doc, finding) {
		if slices.ContainsFunc(chain, func(e obj) bool { return e["next"] != nil }) {
			return ChainFix(chain)
		}
	}
	return Correction
}

// ChainFix reads what a chain's next fix is off what was tried in it. A
// redesign that failed counts as one: nothing says a second would not. A chain
// redesigned before the pull request gets one more, whatever landed since.
func ChainFix(chain []ledgerdoc.Obj) NextFix {
	next := Correction
	for _, e := range chain {
		if ledgerdoc.Truthy(e["redesign"]) {
			return NoFix
		}
		if FixCommit(e) != "" && e["lands_on"] != nil || ledgerdoc.AsString(e["redesigned_chain"]) != "" {
			next = Redesign
		}
	}
	return next
}

// chainSummary is what status prints of each fix a finding landed on, and of
// each chain carried from before the pull request: the
// chain's findings with the fix of each, those of the open pass included, and
// what fixes the next finding on it.
func chainSummary(ledger obj) []any {
	open := openStepOf(ledger)
	var landing []obj
	for _, fp := range slices.Sorted(maps.Keys(open.LandsOn)) {
		landing = append(landing, obj{"pass": open.Pass, "fingerprint": fp, "lands_on": open.LandsOn[fp].Doc()})
	}
	var out []any
	for _, chain := range chains(ledger, landing...) {
		if !slices.ContainsFunc(chain, func(e obj) bool { return e["lands_on"] != nil || e["redesigned_chain"] != nil }) {
			continue
		}
		var findings []any
		for _, e := range chain {
			f := obj{}
			for _, key := range []string{"pass", "fingerprint", "path", "line", "outcome", "commit", "lands_on", "redesign", "redesigned_chain"} {
				if v := e[key]; v != nil {
					f[key] = v
				}
			}
			findings = append(findings, f)
		}
		next := map[NextFix]string{Correction: "correction", Redesign: "redesign",
			NoFix: HandedOn(ledgerdoc.AsString(ledger["phase"]))}[ChainFix(chain)]
		out = append(out, obj{"findings": findings, "next_fix": next})
	}
	return out
}

// State is what the phase does next: review, check, clean, left, carried,
// asked, stalled, capped, rejected, stopped or open.
//
// Stopped is the owner's answer to a question of the loop, and is final.
//
// An owner's deferral or direction reopens the phase: the next pass carries it
// out (DueAnswers). It waits until every question of the ending is answered, so
// no pass is spent while the owner is still deciding.
//
// Rejected is a step a person has to look at: MaxViolations of its reports
// were rejected, commits one of them covered have left the branch's history, or
// the commit it began at has and `loop run` cannot restart it. It is answered
// before open, so no report is recorded into the step.
//
// A step stalls the phase only by the findings it left unfixed. An accepted
// finding is not unfixed, and the Dismissal check does not judge it, so a pass
// whose findings were all fixed, dismissed, deferred or accepted leaves the
// phase to review its fixes, or clean.
//
// Left is clean but for findings left for a person: the phase has nothing
// more to do, and it is not clean while one of them stands. Carried and asked
// are the same for findings a redesign did not close (HandedOn); a phase that
// has both answers left.
//
// Clean holds for the head it was reached at. Commits past that head are
// unreviewed, and a later review of them can report findings the ledger has
// no entry for, so a clean phase whose HEAD has moved on reopens: the next
// pass reviews from the clean head to HEAD and counts against the cap.
//
// The phase is read from its last pass and the Dismissal checks recorded
// after it. A check reviews nothing, so the commits the pass and those checks
// landed are unreviewed from where the pass began, and the findings any of
// them left unfixed stand.
//
// A phase that ends stalled or capped while dismissals or deferrals await the
// Dismissal check answers check first, with then naming the ending it resumes
// to and the fields that ending prints: a dismissal no check has judged gets
// no reply. Once the check is recorded the phase answers that ending again,
// never clean, and an overturn the check fixed at the cap is one more commit
// no review has read.
func (l *Ledger) State() (ledgerdoc.Obj, error) {
	ledger := l.doc
	if answer := stopped(ledger); answer != nil {
		return obj{"next": "stopped", "answer": answer}, nil
	}
	rejected, err := l.Rejected()
	if err != nil {
		return nil, err
	}
	if rejected != nil {
		out := rejected.doc()
		out["next"] = "rejected"
		return out, nil
	}
	if open, ok := ledger["open"].(obj); ok {
		current, err := l.history.Head()
		if err != nil {
			return nil, err
		}
		out := obj{"next": "open", "step": open["step"], "began_at": open["head"],
			"head_moved": current != ledgerdoc.AsString(open["head"])}
		// A session that resumes the step reads here what its next report is
		// held to.
		for _, key := range []string{"violations", "locks"} {
			if v := open[key]; v != nil {
				out[key] = v
			}
		}
		return out, nil
	}
	steps := ledgerdoc.AsList(ledger["steps"])
	if len(steps) == 0 {
		return obj{"next": "review", "base": nil}, nil
	}
	since := sinceLastPass(steps)
	pass := since[0]
	max := ledgerdoc.AsInt(ledger["max"])
	ending, err := l.ending(since, passes(ledger) >= max)
	if err != nil {
		return nil, err
	}
	if ending != nil && ending["next"] == "review" {
		return ending, nil
	}
	if awaitingCheck(ledger) > 0 {
		check := obj{}
		for k, v := range ending {
			check[k] = v
		}
		if ending != nil {
			check["then"] = ending["next"]
		}
		check["next"] = "check"
		return check, nil
	}
	if ending != nil {
		return ending, nil
	}
	current, err := l.history.Head()
	if err != nil {
		return nil, err
	}
	cleanAt := ledgerdoc.AsString(pass["head_after"])
	if current != cleanAt {
		unreviewed, err := l.history.CommitsBetween(cleanAt, current)
		if err != nil {
			return nil, err
		}
		if passes(ledger) >= max {
			return obj{"next": "capped", "unreviewed": ledgerdoc.StrsToAny(unreviewed), "clean_at": cleanAt}, nil
		}
		return obj{"next": "review", "base": cleanAt, "head": current, "reopened": true, "clean_at": cleanAt}, nil
	}
	left, settled := map[string]bool{}, cleared(ledger)
	for _, raw := range ledgerdoc.AsList(ledger["entries"]) {
		e := raw.(obj)
		if fp := ledgerdoc.AsString(e["fingerprint"]); e["outcome"] == "left" && !Remark(e) && !settled[fp] {
			left[fp] = true
		}
	}
	if len(left) > 0 {
		return obj{"next": "left", "standing": ledgerdoc.StrsToAny(ledgerdoc.SortedKeys(left))}, nil
	}
	if standing := handedOn(ledger); len(standing) > 0 {
		return obj{"next": HandedOn(ledgerdoc.AsString(ledger["phase"])), "standing": ledgerdoc.StrsToAny(standing)}, nil
	}
	if len(dueAnswers(ledger)) > 0 {
		return obj{"next": "review", "base": cleanAt, "head": current}, nil
	}
	return obj{"next": "clean"}, nil
}

// Rejection is why the open step takes no further report.
type Rejection struct {
	// Step is the open step, pass or check, and Began the commit it began at.
	Step, Began string
	Reason      string
	// Violations is each rejected report as the ledger holds it: errors, and
	// the head and time it was rejected at. It is empty when the step is
	// rejected for its start alone.
	Violations []any
	// Missing is the commits of the step, or covered by a rejected report of it,
	// that have left the branch's history, oldest first.
	Missing []string
}

func (r *Rejection) doc() obj {
	out := obj{"step": r.Step, "began_at": r.Began, "reason": r.Reason}
	if len(r.Violations) > 0 {
		out["violations"] = r.Violations
	}
	if len(r.Missing) > 0 {
		out["missing"] = ledgerdoc.StrsToAny(r.Missing)
	}
	return out
}

// Errors is every violation of the rejected reports, in the order the reports
// were rejected.
func (r *Rejection) Errors() []string {
	return violationErrors(r.Violations)
}

func violationErrors(violations []any) []string {
	var out []string
	for _, raw := range violations {
		out = append(out, ledgerdoc.AsStrings(raw.(obj)["errors"])...)
	}
	return out
}

// Rejected is why the open step takes no further report, and nil while it
// takes one: no step is open, or its start is in the history, or `loop run`
// restarts it, and no report of it was rejected or the rejected ones can still
// be corrected.
func (l *Ledger) Rejected() (*Rejection, error) {
	open, ok := l.doc["open"].(obj)
	if !ok {
		return nil, nil
	}
	violations := ledgerdoc.AsList(open["violations"])
	if why := l.doc["unreliable"]; ledgerdoc.Truthy(why) {
		violations = append([]any{obj{"errors": []any{why}}}, violations...)
	}
	if len(violations) == 0 {
		stranded, err := l.stranded(open)
		if err != nil || !stranded {
			return nil, err
		}
	}
	r := &Rejection{Step: ledgerdoc.AsString(open["step"]), Began: ledgerdoc.AsString(open["head"]), Violations: violations}
	missing, err := l.missingCommits(r.Began, violations)
	if err != nil {
		return nil, err
	}
	r.Missing = missing
	switch {
	case len(violations) == 0:
		r.Reason = "the " + r.Step + " " + BeganOutside(r.Began) + ", so the commits it made cannot be accounted for"
	case len(missing) > 0:
		short := make([]string, len(missing))
		for i, sha := range missing {
			short[i] = ledgerdoc.Prefix(sha, 12)
		}
		r.Reason = "commits a rejected report covered are not in this branch's history: " + strings.Join(short, ", ")
	case len(violations) >= MaxViolations:
		r.Reason = fmt.Sprintf("%d reports of this %s were rejected", len(violations), r.Step)
	default:
		return nil, nil
	}
	return r, nil
}

// stranded reports whether the open step can go on no way: the commit it began
// at is not in the history, and `loop run` does not restart it. It restarts a
// pass it opened that holds no review and nothing a rejected report locked, and
// whose review still starts in the history.
func (l *Ledger) stranded(open obj) (bool, error) {
	head, err := l.history.Head()
	if err != nil {
		return false, err
	}
	held, err := l.history.IsAncestor(ledgerdoc.AsString(open["head"]), head)
	if err != nil || held {
		return false, err
	}
	base := ledgerdoc.AsString(open["review_base"])
	if open[OpenedByKey] != OpenedByRun || open["reviewed"] != nil || open["locks"] != nil || base == "" {
		return true, nil
	}
	restarts, err := l.history.IsAncestor(base, head)
	return err == nil && !restarts, err
}

// missingCommits is the commits the rejected reports of a step begun at start
// covered that the phase's head does not descend from, start included. A report rejected
// at a head that does not descend from start covered none of the step's
// commits, so going back to the step's own history leaves nothing missing. A
// head the repository no longer holds is missing itself: its history cannot be read.
func (l *Ledger) missingCommits(start string, violations []any) ([]string, error) {
	current, err := l.history.Head()
	if err != nil {
		return nil, err
	}
	var missing []string
	seen := map[string]bool{}
	add := func(shas ...string) {
		for _, sha := range shas {
			if !seen[sha] {
				seen[sha] = true
				missing = append(missing, sha)
			}
		}
	}
	heads := []string{start}
	for _, raw := range violations {
		head := ledgerdoc.AsString(raw.(obj)["head"])
		if head == "" {
			continue
		}
		held, err := l.history.ResolveCommit(head)
		if err != nil {
			return nil, err
		}
		covers := held == ""
		if !covers {
			if covers, err = l.history.IsAncestor(start, head); err != nil {
				return nil, err
			}
		}
		if covers {
			heads = append(heads, head)
		}
	}
	for _, head := range heads {
		descends, err := l.history.IsAncestor(head, current)
		if err != nil {
			return nil, err
		}
		if descends {
			continue
		}
		held, err := l.history.ResolveCommit(head)
		if err != nil {
			return nil, err
		}
		if held == "" {
			add(head)
			continue
		}
		left, err := l.history.CommitsBetween(current, head)
		if err != nil {
			return nil, err
		}
		add(left...)
	}
	return missing, nil
}

// sinceLastPass is the last recorded pass and every step recorded after it,
// which are Dismissal checks. A ledger that records no pass yields every step.
func sinceLastPass(steps []any) []obj {
	var out []obj
	for _, raw := range steps {
		s := raw.(obj)
		if s["step"] == "pass" {
			out = nil
		}
		out = append(out, s)
	}
	return out
}

// ending is what the steps since the last pass leave the phase to do whatever
// awaits the Dismissal check: stalled while a finding any of them left unfixed
// stands and no answer of the owner decides it, and, once one of them landed
// commits, review from where the pass began, or capped when capped is true.
// Stalled and capped both carry the commits landed since as unreviewed. It is
// nil when they left nothing unfixed and landed nothing.
//
// The range ends at HEAD, not at a step's head_after: a commit made since,
// while the phase sat capped or between steps, is otherwise outside every
// pass's range, and the next pass opens at HEAD.
func (l *Ledger) ending(since []obj, capped bool) (obj, error) {
	standing := map[string]bool{}
	landed := false
	answers := bugAnswers(l.doc)
	for _, s := range since {
		for _, fp := range ledgerdoc.AsStrings(s["unfixed"]) {
			if !answers[fp].answers(ledgerdoc.AsInt(s["pass"])) {
				standing[fp] = true
			}
		}
		landed = landed || ledgerdoc.Truthy(s["commits"])
	}
	var ending obj
	if len(standing) > 0 {
		ending = obj{"next": "stalled", "standing": ledgerdoc.StrsToAny(ledgerdoc.SortedKeys(standing))}
	}
	if !landed {
		return ending, nil
	}
	base := since[0]["head_before"]
	current, err := l.history.Head()
	if err != nil {
		return nil, err
	}
	if ending == nil && !capped {
		return obj{"next": "review", "base": base, "head": current}, nil
	}
	unreviewed, err := l.history.CommitsBetween(ledgerdoc.AsString(base), current)
	if err != nil {
		return nil, err
	}
	if ending == nil {
		ending = obj{"next": "capped"}
	}
	ending["unreviewed"] = ledgerdoc.StrsToAny(unreviewed)
	return ending, nil
}

// OriginBase is the base the phase's first pass recorded, or "" when it
// recorded none.
func (l *Ledger) OriginBase() string {
	return ledgerdoc.AsString(l.doc["origin_base"])
}

// RulesBase is the commit the first recorded pass that had one read its rules
// at, or "" when no pass has: the change is compared with the branch it lands
// on.
func (l *Ledger) RulesBase() string {
	return ledgerdoc.AsString(l.doc["rules_base"])
}

// Unbegun reports whether the ledger holds what the local phase left open and
// nothing else: no step of the phase was begun and its owner raised no cap, so its
// cap is still begin's to set.
func (l *Ledger) Unbegun() bool {
	return l.doc["carried_in"] != nil && l.doc["open"] == nil && len(ledgerdoc.AsList(l.doc["steps"])) == 0 && l.doc["raised"] == nil
}

// Status is the whole account of a phase: Summary, every entry, the findings its
// owner accepted and those the local phase left open.
func (l *Ledger) Status() (ledgerdoc.Obj, error) {
	out, err := l.Summary(nil)
	if err != nil {
		return nil, err
	}
	out["entries"] = l.doc["entries"]
	if accepted := l.acceptedFindings(); len(accepted) > 0 {
		out["accepted_findings"] = accepted
	}
	if carried := l.doc["carried_in"]; carried != nil {
		out["carried_in"] = carried
	}
	if l.Unbegun() {
		out["ledger_state"] = "unbegun"
	}
	return out, nil
}

// NoLedger is Status for a phase Read returned no ledger of, and lost the reason it
// gave. Such a phase is never clean: it is to be reviewed from its start.
func NoLedger(lost string) ledgerdoc.Obj {
	state, reason := "absent", any(nil)
	if lost != "" {
		state, reason = "lost", lost
	}
	return obj{"ledger_state": state, "lost_reason": reason, "next": "review", "base": nil, "passes": 0}
}

// Summary is the phase, its findings in brief and what it does next, with extra's
// fields added.
func (l *Ledger) Summary(extra ledgerdoc.Obj) (ledgerdoc.Obj, error) {
	ledger := l.doc
	out := obj{
		"phase":                ledger["phase"],
		"branch":               ledger["branch"],
		"max":                  ledger["max"],
		"passes":               passes(ledger),
		"dismissals_unchecked": awaitingCheck(ledger),
	}
	st, err := l.State()
	if err != nil {
		return nil, err
	}
	for k, v := range st {
		out[k] = v
	}
	if ledgerdoc.Truthy(ledger["origin_base"]) {
		out["origin_base"] = ledger["origin_base"]
	}
	if base := l.RulesBase(); base != "" {
		out["rules_base"] = base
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
	if standing := handedOn(ledger); len(standing) > 0 {
		out[HandedOn(ledgerdoc.AsString(ledger["phase"]))] = ledgerdoc.StrsToAny(standing)
	}
	if chains := chainSummary(ledger); len(chains) > 0 {
		out["chains"] = chains
	}
	acceptanceSummary(ledger, out)
	answerSummary(ledger, out)
	for k, v := range extra {
		out[k] = v
	}
	return out, nil
}
