package triagecheck

// RaiseCapOptions name the phase whose cap the owner raises, and the cap.
type RaiseCapOptions struct {
	Phase string
	Max   int
}

// RaiseCap raises the cap stored in the phase's ledger to r.Max, the owner's
// decision that the phase may take more passes. A capped phase whose last
// pass landed fixes then reads review. The cap is never lowered: a Max equal
// to or below the stored cap changes nothing and says so. A Max outside 1 to
// Cap is refused, and so is a phase with no ledger, or a lost one: there is no
// cap to raise until a step has begun. Like an acceptance, the raise is a
// matter of trust: a writer of the ledger file can set the cap without this
// command.
func RaiseCap(o Options, r RaiseCapOptions) (int, error) {
	c := newChecker(o)
	return c.finish(c.raiseCap(r))
}

func (c *checker) raiseCap(r RaiseCapOptions) error {
	if r.Max < 1 || r.Max > Cap {
		return refuse("--max must be between 1 and %d", Cap)
	}
	path, _, err := c.ledgerPath(r.Phase)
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
		return refuse("no ledger to raise the cap of (%s): a phase has a cap once a step has begun", lost)
	}
	stored := asInt(ledger["max"])
	if int64(r.Max) <= stored {
		return c.printSummary(ledger, path, obj{"cap_state": "unchanged"})
	}
	// The summary reads git, so it is built before the save: a git failure
	// refuses the raise before anything is written.
	ledger["max"] = r.Max
	out, err := c.summary(ledger, path, obj{"cap_state": "raised", "max_raised_from": stored})
	if err != nil {
		return err
	}
	if err := save(path, ledger); err != nil {
		return err
	}
	return c.print(out)
}
