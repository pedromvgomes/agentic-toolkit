package triagecheck

import (
	"strings"

	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
)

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
// The record itself covers the step open when it was made and no other. A later
// pass's dismissal rests on the finding it accepted, through same_as. The step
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
//
// The local ledger's lock is held from the read to the save.
func Accept(o Options, a AcceptOptions) (int, error) {
	c := newChecker(o)
	return c.finish(c.accept(a))
}

func (c *checker) accept(a AcceptOptions) error {
	fp := a.Fingerprint
	if fp == "" || strings.TrimSpace(fp) != fp {
		return ledgerdoc.Refuse("the fingerprint %s is not one a finding carries", ledgerdoc.Repr(fp))
	}
	ledger, lost, err := reviewloop.Load(c.Dir, a.Phase)
	if err != nil {
		return err
	}
	if ledger == nil {
		if lost == "" {
			lost = "absent"
		}
		return ledgerdoc.Refuse("no ledger to record the acceptance in (%s): the phase has no findings under review", lost)
	}
	defer ledger.Release()
	open, ok := ledger.Open()
	if !ok {
		return ledgerdoc.Refuse("no step is open to record the acceptance in: the owner accepts a finding " +
			"while the pass that decides it is open; run `agtk code-review loop begin` first")
	}
	if open.Step != "pass" {
		return ledgerdoc.Refuse("the open step is a %s, and only a pass reads an acceptance: "+
			"record it while the pass that decides the finding is open", open.Step)
	}
	if recorded, ok := ledger.Acceptances()[fp]; ok && recorded.Covers(open) {
		return c.printSummary(ledger, obj{"acceptance_state": "already recorded", "acceptance": recorded.Doc()})
	}
	head, err := c.git.Head()
	if err != nil {
		return err
	}
	recorded := ledger.AddAcceptance(fp, head, open)
	if err := ledger.Save(); err != nil {
		return err
	}
	return c.printSummary(ledger, obj{"acceptance_state": "recorded", "acceptance": recorded.Doc()})
}

// printSummary prints the ledger's summary with extra's fields added.
func (c *checker) printSummary(ledger *reviewloop.Ledger, extra obj) error {
	out, err := ledger.Summary(extra)
	if err != nil {
		return err
	}
	return ledgerdoc.Print(c.Stdout, out)
}
