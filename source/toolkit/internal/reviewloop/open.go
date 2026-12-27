package reviewloop

import (
	"maps"
	"slices"

	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewgit"
)

// Outcomes of an OpenFinding.
const (
	OpenCarried = "carried"
	OpenUnfixed = "unfixed"
	OpenLeft    = "left"
	// OpenUndecided is a finding nothing recorded settled: its step was
	// rejected, or it was dismissed or deferred and no Dismissal check agreed.
	OpenUndecided = "undecided"
)

// OpenFinding is a finding the local phase leaves open.
type OpenFinding struct {
	Fingerprint string
	// Outcome is one of the Open constants.
	Outcome string
	// Finding is the finding as its review reported it, with the commit that review
	// read as reviewed_head, and nil when the ledger was written without it.
	Finding obj
	// Reason is why a decided fix landed no commit, and is empty for a finding
	// that is not carried or unfixed.
	Reason string
	// Redesigned names the finding's chain when a redesign was run for it, and
	// is the same for every finding of one chain. It is empty otherwise.
	Redesigned string
	// Chain is the other findings of its chain, in the order they were tried.
	Chain []obj
}

// OpenFindings is every finding the local phase of branch leaves open and that
// was not handed over to pull request pr, whose head is head. It is empty when
// the branch has no local ledger. lost says why a ledger that exists cannot be
// read for head.
func OpenFindings(dir, branch, head string, pr int) (findings []OpenFinding, lost string, err error) {
	l, lost, err := readLocal(dir, branch, head)
	if l == nil || err != nil {
		return nil, lost, err
	}
	handed := l.handedOver(pr)
	return slices.DeleteFunc(l.openFindings(), func(f OpenFinding) bool {
		return slices.Contains(handed, f.Fingerprint)
	}), "", nil
}

// handedOver is the fingerprints of the findings handed over to pull request pr.
func (l *Ledger) handedOver(pr int) []string {
	handed, _ := l.doc["handed_over"].(obj)
	if ledgerdoc.AsInt(handed["pull_request"]) != int64(pr) {
		return nil
	}
	return ledgerdoc.AsStrings(handed["fingerprints"])
}

// HandOver records that the findings of branch's local phase that fingerprints
// names are on pull request pr, whose head is head, so no later review of it
// adds them again. It adds to what was handed over to pr before, and replaces
// what was handed over to another pull request.
func HandOver(dir, branch, head string, pr int, fingerprints []string) error {
	path, err := branchLedgerPath(reviewgit.Repo{Dir: dir}, branch, "local")
	if err != nil {
		return err
	}
	unlock, err := lockLedger(path)
	if err != nil {
		return err
	}
	defer unlock()
	l, lost, err := readLocal(dir, branch, head)
	if err != nil {
		return err
	}
	if l == nil {
		return ledgerdoc.Refuse("the local ledger of %s is gone: %s", branch, lost)
	}
	l.doc["handed_over"] = obj{"pull_request": int64(pr), "at": now(),
		"fingerprints": ledgerdoc.StrsToAny(append(l.handedOver(pr), fingerprints...))}
	return save(path, l.doc)
}

// readLocal reads the local ledger of branch as of head, whatever is checked
// out in dir. It takes no lock.
func readLocal(dir, branch, head string) (*Ledger, string, error) {
	git := reviewgit.Repo{Dir: dir}
	path, err := branchLedgerPath(git, branch, "local")
	if err != nil {
		return nil, "", err
	}
	l, lost, err := load(git, &fileHome{git: git, path: path, at: head})
	if l == nil {
		return nil, lost, err
	}
	// A ledger with no recorded step is held to the history by its open one. With
	// one, the branch is the ledger's, and what the open step's review reported
	// stands though the commit it began at was reworded since.
	if open := openStepOf(l.doc); len(ledgerdoc.AsList(l.doc["steps"])) == 0 && open.Head != "" && !git.IsAncestor(open.Head, head) {
		return nil, "its open step began at " + ledgerdoc.Prefix(open.Head, 12) + ", which is not in this branch's history", nil
	}
	return l, "", nil
}

// openFindings is every finding that stands, in the order each was first left
// open. As handedOn says, only a later fix or the owner's acceptance settles
// one that was left open.
func (l *Ledger) openFindings() []OpenFinding {
	var out []OpenFinding
	add := func(f OpenFinding) {
		if !slices.ContainsFunc(out, func(o OpenFinding) bool { return o.Fingerprint == f.Fingerprint }) {
			out = append(out, f)
		}
	}
	for _, raw := range ledgerdoc.AsList(l.doc["entries"]) {
		e := raw.(obj)
		fp, outcome := ledgerdoc.AsString(e["fingerprint"]), ledgerdoc.AsString(e["outcome"])
		switch {
		case Remark(e):
		case awaits(e):
			add(l.openFinding(OpenUndecided, e))
		case slices.Contains([]string{OpenCarried, OpenUnfixed, OpenLeft}, outcome):
			add(l.openFinding(outcome, e))
		case outcome == "fixed" || outcome == "accepted":
			out = slices.DeleteFunc(out, func(o OpenFinding) bool { return o.Fingerprint == fp })
		}
	}
	open := openStepOf(l.doc)
	held, _ := l.doc["open"].(obj)
	reported, _ := held["findings"].(obj)
	for _, fp := range sortedNames(reported) {
		f, _ := reported[fp].(obj)
		e := obj{"pass": open.Pass, "fingerprint": fp, "finding": f}
		landing, ok := open.LandsOn[fp]
		if !ok {
			landing, ok = l.LandsOn(LinesOf(f), open.Head)
		}
		if ok {
			e["lands_on"] = landing.Doc()
		}
		add(l.openFinding(OpenUndecided, e, e))
	}
	// What the open pass's review reported and no report ever named has only its
	// fingerprint here.
	for _, fp := range open.Reviewed {
		add(OpenFinding{Fingerprint: fp, Outcome: OpenUndecided})
	}
	return out
}

func sortedNames(o obj) []string {
	names := map[string]bool{}
	for name := range o {
		names[name] = true
	}
	return ledgerdoc.SortedKeys(names)
}

// LinesOf is where a finding of a review document is.
func LinesOf(f obj) FindingLines {
	return FindingLines{Fingerprint: ledgerdoc.AsString(f["fingerprint"]), Path: ledgerdoc.AsString(f["path"]),
		Start: ledgerdoc.AsInt(f["start_line"]), End: ledgerdoc.AsInt(f["end_line"])}
}

// openFinding is the finding e records, left open as outcome. more is e when
// the ledger holds no entry of it.
func (l *Ledger) openFinding(outcome string, e obj, more ...obj) OpenFinding {
	f := OpenFinding{Fingerprint: ledgerdoc.AsString(e["fingerprint"]), Outcome: outcome}
	if finding, ok := e["finding"].(obj); ok {
		f.Finding = maps.Clone(finding)
		f.Finding["reviewed_head"] = l.passHead(ledgerdoc.AsInt(e["pass"]))
	}
	if outcome == OpenCarried || outcome == OpenUnfixed {
		f.Reason = ledgerdoc.AsString(e["reason"])
		// The reason of an overturned dismissal argues for what the check refused.
		if e["dismissal_check"] == "overturn" {
			f.Reason = ledgerdoc.AsString(e["check_reason"])
		}
	}
	same := func(o obj) bool { return o["fingerprint"] == e["fingerprint"] && o["pass"] == e["pass"] }
	for _, chain := range chains(l.doc, more...) {
		if !slices.ContainsFunc(chain, same) {
			continue
		}
		if nextFix(chain) == NoFix {
			first := slices.IndexFunc(chain, func(o obj) bool { return fixCommit(o) != "" })
			f.Redesigned = ledgerdoc.Prefix(fixCommit(chain[first]), 12)
		}
		for _, o := range chain {
			if !same(o) {
				f.Chain = append(f.Chain, o)
			}
		}
	}
	return f
}

// CarryIn writes findings, which the local phase of branch left open, into the
// ledger of its pr phase with every earlier attempt at each, and creates that
// ledger when there is none. The pull request's comments state the same to a
// person; a clone that holds no local ledger reads it here.
//
// Writing the same findings again changes nothing.
func CarryIn(dir, branch string, findings []OpenFinding) error {
	git := reviewgit.Repo{Dir: dir}
	h, err := homeOf(git, branch, "pr")
	if err != nil {
		return err
	}
	ledger, _, err := readForBegin(git, BeginOptions{Phase: "pr", Max: DefaultMax}, h, branch)
	if err != nil {
		return err
	}
	written := map[string]bool{}
	var added []any
	for _, f := range findings {
		written[f.Fingerprint] = true
		added = append(added, f.doc())
	}
	held := slices.DeleteFunc(ledgerdoc.AsList(ledger.doc["carried_in"]), func(raw any) bool {
		return written[ledgerdoc.AsString(raw.(obj)["fingerprint"])]
	})
	ledger.doc["carried_in"] = append(held, added...)
	return ledger.Save()
}

// doc is f as the pr phase's ledger stores it, under carried_in.
func (f OpenFinding) doc() obj {
	tried := make([]any, len(f.Chain))
	for i, e := range f.Chain {
		tried[i] = e
	}
	out := obj{"fingerprint": f.Fingerprint, "outcome": f.Outcome, "reason": f.Reason, "finding": f.Finding, "tried": tried}
	if f.Redesigned != "" {
		out["redesigned_chain"] = f.Redesigned
	}
	return out
}

// CarriedFrom names the chain a finding was carried here from after a redesign of
// it, and is empty for any other finding.
func (l *Ledger) CarriedFrom(fingerprint string) string {
	for _, raw := range ledgerdoc.AsList(l.doc["carried_in"]) {
		if f := raw.(obj); f["fingerprint"] == fingerprint {
			return ledgerdoc.AsString(f["redesigned_chain"])
		}
	}
	return ""
}
