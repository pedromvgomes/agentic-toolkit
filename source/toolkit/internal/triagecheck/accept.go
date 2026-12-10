package triagecheck

import "strings"

// AcceptOptions name the finding an owner accepts.
type AcceptOptions struct {
	Phase       string
	Fingerprint string
}

// Accept records the owner's acceptance of a finding in the phase's ledger:
// its fingerprint, HEAD, the time, and the step and pass open when it was
// recorded, under acceptances. A pass's accept
// decision holds only for a fingerprint recorded here, so the triager's report
// can name an acceptance but not supply one. The record is a matter of trust,
// not an unforgeable boundary: the fingerprint is not checked against any
// review, and a writer of the ledger file can add a record the checker cannot
// tell from this command's. It takes no text: the owner's words are not
// evidence the checker can hold to anything.
//
// An acceptance covers the step open when it was recorded and no other, so a
// later pass reporting the same fingerprint needs the owner again. The step
// is named, not inferred from the time: times are accurate to the second, so
// a pass can begin in the second an acceptance of the pass before it was
// recorded.
// Accepting a fingerprint already accepted while the open step was open
// changes nothing; one whose latest acceptance was recorded in another step,
// or in none, gets a new record beside it. A phase with no ledger, or a lost
// one, is refused: the acceptance belongs to the findings of a phase under
// review. So is a phase with no pass open, whether no step is open or a check
// is: only a pass reads an acceptance, and only while its step is open, so a
// record made then would cover no step that reads it.
func Accept(o Options, a AcceptOptions) (int, error) {
	c := newChecker(o)
	return c.finish(c.accept(a))
}

func (c *checker) accept(a AcceptOptions) error {
	fp := a.Fingerprint
	if fp == "" || strings.TrimSpace(fp) != fp {
		return refuse("the fingerprint %s is not one a finding carries", repr(fp))
	}
	path, _, err := c.ledgerPath(a.Phase)
	if err != nil {
		return err
	}
	unlock, err := lockLedger(path)
	if err != nil {
		return err
	}
	defer unlock()
	ledger, lost, err := c.load(path)
	if err != nil {
		return err
	}
	if ledger == nil {
		if lost == "" {
			lost = "absent"
		}
		return refuse("no ledger to record the acceptance in (%s): the phase has no findings under review", lost)
	}
	open, _ := ledger["open"].(obj)
	if len(open) == 0 {
		return refuse("no step is open to record the acceptance in: the owner accepts a finding " +
			"while the pass that decides it is open; run `agtk code-review triage begin` first")
	}
	if open["step"] != "pass" {
		return refuse("the open step is a %s, and only a pass reads an acceptance: "+
			"record it while the pass that decides the finding is open", str(open["step"]))
	}
	if recorded, ok := ownerAcceptances(ledger)[fp]; ok && coversOpenStep(recorded, open) {
		return c.printSummary(ledger, path, obj{"acceptance_state": "already recorded", "acceptance": recorded})
	}
	head, err := c.head()
	if err != nil {
		return err
	}
	recorded := obj{"fingerprint": fp, "head": head, "time": now(), "step": open["step"], "pass": asInt(open["pass"])}
	ledger["acceptances"] = append(asList(ledger["acceptances"]), recorded)
	if err := save(path, ledger); err != nil {
		return err
	}
	return c.printSummary(ledger, path, obj{"acceptance_state": "recorded", "acceptance": recorded})
}

// ownerAcceptances is the owner's acceptances the ledger holds, by
// fingerprint: the latest recorded for each.
func ownerAcceptances(ledger obj) map[string]obj {
	out := map[string]obj{}
	for _, raw := range asList(ledger["acceptances"]) {
		a := raw.(obj)
		out[asString(a["fingerprint"])] = a
	}
	return out
}

// coversOpenStep reports whether acceptance a was recorded while the open
// step was open: it names the open step and its pass. One that names no step
// was recorded while none was open, and covers none. With no step open there
// is nothing to cover, and every acceptance stands.
func coversOpenStep(a, open obj) bool {
	if len(open) == 0 {
		return true
	}
	if _, ok := a["pass"]; !ok {
		return false
	}
	return asString(a["step"]) == asString(open["step"]) && asInt(a["pass"]) == asInt(open["pass"])
}
