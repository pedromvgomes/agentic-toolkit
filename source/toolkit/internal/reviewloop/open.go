package reviewloop

import (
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
	// Finding is the finding as its review reported it, and nil when the ledger
	// was written without it.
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

// OpenFindings is every finding the local phase of branch leaves open, for the
// first review of pull request pr, whose head is head. It is empty once they
// were handed over to pr, and when the branch has no local ledger. lost says
// why a ledger that exists cannot be read for head.
func OpenFindings(dir, branch, head string, pr int) (findings []OpenFinding, lost string, err error) {
	l, lost, err := readLocal(dir, branch, head)
	if l == nil || err != nil {
		return nil, lost, err
	}
	if handed, ok := l.doc["handed_over"].(obj); ok && ledgerdoc.AsInt(handed["pull_request"]) == int64(pr) {
		return nil, "", nil
	}
	// The open step's findings are of a history the head left. The recorded
	// steps' are not, and stand without it.
	if l.openedOutside(head) {
		l.doc["open"] = nil
	}
	return l.openFindings(), "", nil
}

// openedOutside reports whether the open step began at a commit head's history
// does not hold.
func (l *Ledger) openedOutside(head string) bool {
	open := openStepOf(l.doc)
	return open.Head != "" && !l.git.IsAncestor(open.Head, head)
}

// HandOver records that the open findings of branch's local phase are on pull
// request pr, whose head is head, so no later review of it adds them again.
func HandOver(dir, branch, head string, pr int) error {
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
	l.doc["handed_over"] = obj{"pull_request": int64(pr), "at": now()}
	return save(l.path, l.doc)
}

// readLocal reads the local ledger of branch as of head, whatever is checked
// out in dir. It takes no lock.
func readLocal(dir, branch, head string) (*Ledger, string, error) {
	git := reviewgit.Repo{Dir: dir}
	path, err := branchLedgerPath(git, branch, "local")
	if err != nil {
		return nil, "", err
	}
	doc, lost, err := loadAt(git, path, func() (string, error) { return head, nil })
	if doc == nil || err != nil {
		return nil, lost, err
	}
	l := &Ledger{path: path, git: git, doc: doc}
	// A ledger with no recorded step is held to the history by its open one.
	if len(ledgerdoc.AsList(doc["steps"])) == 0 && l.openedOutside(head) {
		return nil, "its open step began at " + ledgerdoc.Prefix(openStepOf(doc).Head, 12) + ", which is not in this branch's history", nil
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
	f.Finding, _ = e["finding"].(obj)
	if outcome == OpenCarried || outcome == OpenUnfixed {
		f.Reason = ledgerdoc.AsString(e["reason"])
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
