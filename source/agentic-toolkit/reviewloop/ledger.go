// Package reviewloop decides what a phase of the review loop does next from its
// ledger and the history of its branch. It reads the ledger from the bytes its
// caller hands over (Read) and asks a History about commits: it opens no
// repository, and saves nothing it changes.
//
// A phase is clean only when its ledger was read and the head its last pass
// reviewed is the head the History names. An absent or a lost ledger is no ledger,
// and a question the History could not answer is an error, never a state.
package reviewloop

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.pedromvgomes.dev/agentic-toolkit/ledgerdoc"
)

const (
	// Version is the ledger format the loop reads and writes.
	Version = 1
	// Cap is the most passes a phase may be begun with.
	Cap = 10
	// RaiseCeiling is the most passes a raise may allow a phase. It is Cap: a
	// raise lets a phase run past the cap it was created with, never past the
	// most passes any phase takes, so a phase begun at the ceiling has no raise
	// left to it.
	RaiseCeiling = Cap
	// maxBytes is the most text a ledger is decoded from.
	maxBytes = 16 << 20
)

// Steps are the steps a phase opens: a pass, or the Dismissal check.
var Steps = []string{"pass", "check"}

// OpenedByKey marks an open step with the command that opened it. Only a pass
// `loop run` opened carries it, and its value is OpenedByRun.
const (
	OpenedByKey = "opened_by"
	OpenedByRun = "run"
)

// checked are the outcomes the Dismissal check judges: a deferral is a
// decision that a finding is not fixed here, and is as open to being wrong as
// a dismissal. An accepted finding is not judged, and neither is a deferral the
// owner chose (Awaits): the owner's decision to live with a finding is not a
// claim about the code.
var checked = []string{"dismissed", "deferred"}

type obj = ledgerdoc.Obj

// Now is the time as the ledger stores one.
func Now() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05Z")
}

// Ledger is a phase's ledger.
type Ledger struct {
	history History
	doc     obj
}

// New is the ledger of doc, which is one Parse returned or a caller made, judged
// against history. Unlike Read it does not ask whether doc is still the branch's.
func New(doc ledgerdoc.Obj, history History) *Ledger {
	return &Ledger{history: history, doc: doc}
}

// Doc is the ledger's own document: changing it changes the ledger.
func (l *Ledger) Doc() ledgerdoc.Obj { return l.doc }

// Read is the ledger data holds. It is nil when data is, which is how a caller says
// there is none, and when the ledger is lost: data holds no ledger, or the branch's
// history moved out from under it. lost says why, and is empty otherwise. A ledger
// its owner stopped is not lost to the history while the branch is still the pull
// request's the stop was given on (stopStands).
//
// A step the ledger marks unreliable is returned reopened (reopenUnreliable).
func Read(data []byte, history History) (l *Ledger, lost string, err error) {
	if data == nil {
		return nil, "", nil
	}
	doc, err := Parse(data)
	if err != nil {
		return nil, "unreadable: " + err.Error(), nil
	}
	l = New(doc, history)
	head, err := history.Head()
	if err != nil {
		return nil, "", err
	}
	why, err := l.rewritten(head)
	if err != nil {
		return nil, "", err
	}
	if why != "" {
		stands, err := l.stopStands(head)
		if err != nil {
			return nil, "", err
		}
		if !stands {
			return nil, why, nil
		}
	}
	if err := l.reopenUnreliable(head); err != nil {
		return nil, "", err
	}
	return l, "", nil
}

// Parse is the document data holds, and an error when it is no ledger.
func Parse(data []byte) (ledgerdoc.Obj, error) {
	if len(data) > maxBytes {
		return nil, fmt.Errorf("the ledger is %d bytes, more than %d", len(data), maxBytes)
	}
	doc, err := ledgerdoc.ParseJSON(data)
	if err != nil {
		return nil, err
	}
	if err := checkShape(doc); err != nil {
		return nil, err
	}
	return doc.(obj), nil
}

// OpenStep is the step a ledger holds open.
type OpenStep struct {
	// Step is pass or check.
	Step string
	Pass int64
	// Head is the commit the step began at.
	Head string
	// Untracked is the untracked files the worktree held when the step began. A
	// step of the pr phase holds none.
	Untracked []string
	// Reviewed is the fingerprints of the findings the step's `loop run`
	// review reported that a pass must decide, and ReviewedFingerprints says
	// whether the step holds such a list: a step opened by begin, and one whose
	// review ran no panel, holds none.
	Reviewed             []string
	ReviewedFingerprints bool
	// LandsOn is the fix each finding of the step's `loop run` review lands
	// on, by fingerprint. A finding that lands on none is absent.
	LandsOn map[string]Landing
	// DocsBase is the commit the step's `loop run` review read the repository's
	// own documents at, and is empty when the step holds none.
	DocsBase string
	// RulesBase is the commit the step's `loop run` recorded that the change's
	// rules are read at, and is empty when the step holds none.
	RulesBase string
}

// Landing is the recorded fix a finding lands on: the commit that last wrote
// one of the finding's lines, and the fingerprints that commit fixed.
type Landing struct {
	Commit       string
	Fingerprints []string
}

// Doc is the landing as the ledger stores it.
func (n Landing) Doc() obj {
	return obj{"commit": n.Commit, "fingerprints": ledgerdoc.StrsToAny(n.Fingerprints)}
}

// landingOf is the landing raw stores, and the zero Landing when it stores
// none.
func landingOf(raw any) Landing {
	n, _ := raw.(obj)
	return Landing{Commit: ledgerdoc.AsString(n["commit"]), Fingerprints: ledgerdoc.AsStrings(n["fingerprints"])}
}

// Open is the step the ledger holds open, and false when none is.
func (l *Ledger) Open() (OpenStep, bool) {
	open := openStepOf(l.doc)
	return open, open.Step != ""
}

// openStepOf is the step ledger holds open, and the zero OpenStep when none
// is.
func openStepOf(ledger obj) OpenStep {
	open, _ := ledger["open"].(obj)
	if len(open) == 0 {
		return OpenStep{}
	}
	step := OpenStep{Step: ledgerdoc.AsString(open["step"]), Pass: ledgerdoc.AsInt(open["pass"]),
		Head: ledgerdoc.AsString(open["head"]), Untracked: ledgerdoc.AsStrings(open["untracked"])}
	if reviewed, ok := open["reviewed"].(obj); ok {
		if _, present := reviewed["fingerprints"]; present {
			step.Reviewed, step.ReviewedFingerprints = ledgerdoc.AsStrings(reviewed["fingerprints"]), true
		}
		step.DocsBase = ledgerdoc.AsString(reviewed["docs_base"])
		step.RulesBase = ledgerdoc.AsString(reviewed["rules_base"])
		lands, _ := reviewed["lands_on"].(obj)
		step.LandsOn = map[string]Landing{}
		for fp, raw := range lands {
			step.LandsOn[fp] = landingOf(raw)
		}
	}
	return step
}

// EntryLanding is the fix the finding entry records lands on, and the zero
// Landing when it lands on none.
func EntryLanding(entry obj) Landing {
	return landingOf(entry["lands_on"])
}

// FixCommit is the commit that fixed entry, and "" when none did.
func FixCommit(entry ledgerdoc.Obj) string {
	if entry["outcome"] != "fixed" {
		return ""
	}
	return ledgerdoc.AsString(entry["commit"])
}

// Entries is a copy of every entry the ledger holds, in the order they were
// recorded. Setting a field of one leaves the ledger as it was.
func (l *Ledger) Entries() []obj {
	raw := ledgerdoc.AsList(l.doc["entries"])
	out := make([]obj, len(raw))
	for i, e := range raw {
		out[i] = maps.Clone(e.(obj))
	}
	return out
}

// AwaitingCheck is the index in Entries of every dismissal and deferral no
// Dismissal check has judged, in the order they were recorded.
func (l *Ledger) AwaitingCheck() []int {
	var out []int
	for n, raw := range ledgerdoc.AsList(l.doc["entries"]) {
		if Awaits(raw.(obj)) {
			out = append(out, n)
		}
	}
	return out
}

// Need is one unlikely condition a finding's scenario depends on, and the
// path:line that makes it one.
type Need struct {
	Condition string `json:"condition"`
	Line      string `json:"line"`
}

// NeedsOf is the unlikely conditions entry lists, and nil when it lists none.
func NeedsOf(entry obj) []Need {
	var out []Need
	for _, raw := range ledgerdoc.AsList(entry["needs"]) {
		need, _ := raw.(obj)
		out = append(out, Need{Condition: ledgerdoc.AsString(need["condition"]), Line: ledgerdoc.AsString(need["line"])})
	}
	return out
}

// Awaits reports whether entry is a dismissal or deferral no Dismissal check
// has judged. A deferral the owner chose, which holds their owner_answer, awaits
// none: the check may not overturn it.
func Awaits(entry ledgerdoc.Obj) bool {
	return slices.Contains(checked, ledgerdoc.AsString(entry["outcome"])) && entry["dismissal_check"] == nil && entry["owner_answer"] == nil
}

// Remark reports whether entry records a GREEN remark rather than a triaged
// finding: severity GREEN and no decision. A remark is recorded so an account
// of the loop counts it per pass; it is never triaged, so it takes no part in
// what the phase does next, in the Dismissal check or in what stands accepted.
// A GREEN prompt-injection finding is triaged and carries a decision, so it is
// not a remark.
func Remark(entry obj) bool {
	return entry["severity"] == "GREEN" && entry["decision"] == nil
}

// MaxViolations is how many rejected reports the open step takes before the
// phase is rejected and only a person can say what happens to the step.
const MaxViolations = 3

// Locks is what the rejected reports of the open step fixed, by fingerprint
// and then by the name of what is locked. A report recorded into the step
// afterwards is held to every one of them. The names are the Lock constants.
type Locks map[string]map[string]string

const (
	// LockFinding marks a finding a rejected report held in a step that does
	// not hold what its review reported, so none is left out. LockDecisionDue marks one whose severity was no
	// known one, which a pass decides as an AMBER: it never becomes a remark.
	// Both hold LockSet.
	LockFinding     = "finding"
	LockDecisionDue = "decision_due"
	// LockNotDismissed marks a finding a rejected report decided and did not
	// dismiss, so it is never dismissed in the step. It holds LockSet, or
	// LockUnlessNeeds when the decision was refused for the finding's unlikely
	// conditions, which are then the one ground it is dismissed on.
	LockNotDismissed = "not_dismissed"
	// The rest hold the value as first given.
	LockSeverity = "severity"
	LockCategory = "category"
	LockOrigin   = "origin"
	LockHarm     = "harm"
	LockNeeds    = "needs"
	LockVerdict  = "verdict"

	LockSet         = "yes"
	LockUnlessNeeds = "unless_needs"
)

// Set locks name for fingerprint at value, unless it is already locked: a
// value stays as first given.
func (k Locks) Set(fingerprint, name, value string) {
	if k[fingerprint] == nil {
		k[fingerprint] = map[string]string{}
	}
	if _, ok := k[fingerprint][name]; !ok {
		k[fingerprint][name] = value
	}
}

// Locks is what the open step's rejected reports locked, and empty when none
// was rejected.
func (l *Ledger) Locks() Locks {
	out := Locks{}
	open, _ := l.doc["open"].(obj)
	stored, _ := open["locks"].(obj)
	for fp, raw := range stored {
		values, _ := raw.(obj)
		for name, value := range values {
			out.Set(fp, name, ledgerdoc.AsString(value))
		}
	}
	return out
}

// reopenUnreliable clears the mark of a ledger whose step was marked
// unreliable, so the step is open again from its start and is triaged or
// checked anew: the mark names no judgement to hold the next report to. A
// step whose start is not in head's history keeps the mark, which state
// answers as rejected.
//
// The step has been triaged, so `loop run` must not restart it at HEAD past
// the commits made since: it is owned by begin and triage, as a resumed step
// is.
func (l *Ledger) reopenUnreliable(head string) error {
	if !ledgerdoc.Truthy(l.doc["unreliable"]) {
		return nil
	}
	if open, ok := l.doc["open"].(obj); ok {
		held, err := l.history.IsAncestor(ledgerdoc.AsString(open["head"]), head)
		if err != nil || !held {
			return err
		}
		delete(open, OpenedByKey)
	}
	l.doc["unreliable"] = nil
	return nil
}

// ClearOpen closes the open step.
func (l *Ledger) ClearOpen() {
	l.doc["open"] = nil
}

// rewritten is why the ledger is lost to a rewrite of the branch, whose head is head,
// and "" when it is not. With no step recorded, the open step stands for the history, unless it
// holds a rejected report or what one locked, or is marked unreliable: such a step
// is rejected, and only its owner drops it.
func (l *Ledger) rewritten(head string) (string, error) {
	last := lastRecorded(l.doc)
	if last == "" {
		open, _ := l.doc["open"].(obj)
		if open["violations"] != nil || open["locks"] != nil || ledgerdoc.Truthy(l.doc["unreliable"]) {
			return "", nil
		}
		return l.FirstStartLost(head)
	}
	held, err := l.history.IsAncestor(last, head)
	if err != nil || held {
		return "", err
	}
	return fmt.Sprintf("its last recorded head %s is not in this branch's history", ledgerdoc.Prefix(last, 12)), nil
}

// stopStands reports whether the ledger's owner stopped it on the pull request whose
// head is head. The ledger is kept by branch name, and a branch made again under a
// deleted one's name is another change: GitHub leaves the head of a closed pull
// request where it was. A stop whose URL names no pull request stands on none.
func (l *Ledger) stopStands(head string) (bool, error) {
	stop := stopped(l.doc)
	if stop == nil {
		return false, nil
	}
	_, comment, _ := strings.Cut(ledgerdoc.AsString(stop["url"]), "/pull/")
	digits, _, _ := strings.Cut(comment, "#")
	// ParseUint takes digits alone. The URL is text others can write, and the number
	// goes into the path of a ref or a request.
	number, err := strconv.ParseUint(digits, 10, 31)
	if err != nil {
		return false, nil
	}
	of, err := l.history.PullRequestHead(int(number))
	return err == nil && of == head, err
}

// FirstStartLost is why a ledger with no recorded step is not one of head's
// history, and "" when it records a step, holds none open, or its open step
// began in that history.
func (l *Ledger) FirstStartLost(head string) (string, error) {
	open := openStepOf(l.doc)
	if lastRecorded(l.doc) != "" || open.Head == "" {
		return "", nil
	}
	held, err := l.history.IsAncestor(open.Head, head)
	if err != nil || held {
		return "", err
	}
	return "its open step " + BeganOutside(open.Head), nil
}

// BeganOutside says that a step's start has left the branch's history.
func BeganOutside(start string) string {
	return "began at " + ledgerdoc.Prefix(start, 12) + ", which is not in this branch's history"
}

// lastRecorded is the commit ledger's last step was recorded at, and "" when it
// recorded none.
func lastRecorded(ledger obj) string {
	steps := ledgerdoc.AsList(ledger["steps"])
	if len(steps) == 0 {
		return ""
	}
	return ledgerdoc.AsString(steps[len(steps)-1].(obj)["head_after"])
}

// Encode is doc as it is kept. One that could not be read back is refused:
// saved, it would be lost whole, with every pass and decision before it.
func Encode(doc ledgerdoc.Obj) ([]byte, error) {
	body, err := ledgerdoc.Dumps(doc)
	if err != nil {
		return nil, err
	}
	if _, err := Parse(body); err != nil {
		return nil, ledgerdoc.Refuse("nothing was saved, since the ledger could not be read back: %v", err)
	}
	return append(body, '\n'), nil
}
