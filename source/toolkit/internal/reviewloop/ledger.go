package reviewloop

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewgit"
)

// Ledger is a phase's ledger, read from where it is kept. Its document is
// reached only through its methods, so a step recorded into it changes only
// what those methods change.
//
// A Ledger that can be saved holds the ledger's lock, taken before it was read
// and dropped by Release: every write of the ledger is made by the command that
// read it, under one lock from that read to its last save.
type Ledger struct {
	path string
	git  reviewgit.Repo
	doc  obj
	// unlock releases the ledger's lock; it is nil for a ledger read without
	// it, which is never saved.
	unlock func()
	// replaces is a ledger Rebuild put together, whose first Save sets aside
	// whatever unreadable file is in its place.
	replaces bool
}

// OpenStep is the step a ledger holds open.
type OpenStep struct {
	// Step is pass or check.
	Step string
	Pass int64
	// Head is the commit the step began at.
	Head string
	// Untracked is the untracked files the worktree held when the step began.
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

// Step is what a step established when it is recorded.
type Step struct {
	// HeadAfter is HEAD when the step is recorded.
	HeadAfter string
	// Commits is the commits the step landed, oldest first.
	Commits []string
	// OtherCommits is the commits among Commits that the report named with a
	// reason of their own rather than as a finding's fix.
	OtherCommits []OtherCommit
	// Fingerprints is the fingerprints the step decided, sorted.
	Fingerprints []string
	// Unfixed is the fingerprints the step left standing, sorted: a phase
	// whose last step left one is stalled.
	Unfixed []string
	// Warnings is what the step noticed without refusing it.
	Warnings []string
}

// OtherCommit is a commit a step landed that no finding's fix names, and why
// it is there.
type OtherCommit struct {
	Commit, Reason string
}

// Load takes the ledger's lock and reads the phase's ledger in the repository
// at dir. The caller holds the lock until it calls Release, which it does once
// its last Save is made, and it takes the lock nowhere else meanwhile: a second
// lock of the same ledger waits on the first. A ledger that is lost is not
// returned, and lost says why; lost is empty when there is no ledger. Either
// way, and on an error, the lock is already released.
func Load(dir, phase string) (*Ledger, string, error) {
	git := reviewgit.Repo{Dir: dir}
	path, _, err := ledgerPath(git, phase)
	if err != nil {
		return nil, "", err
	}
	unlock, err := lockLedger(path)
	if err != nil {
		return nil, "", err
	}
	doc, lost, err := load(git, path)
	if err != nil || doc == nil {
		unlock()
		return nil, lost, err
	}
	return &Ledger{path: path, git: git, doc: doc, unlock: unlock}, "", nil
}

// Release drops the ledger's lock. Releasing a ledger read without it, or
// releasing one twice, does nothing.
func (l *Ledger) Release() {
	if l == nil || l.unlock == nil {
		return
	}
	l.unlock()
	l.unlock = nil
}

// errUnlocked is a save of a ledger whose lock is not held.
var errUnlocked = errors.New("the ledger is saved only under its lock")

// Save writes the ledger back where it was read from. A ledger whose lock is
// not held is not written: a write made without it can land between another
// writer's read and save and be lost.
func (l *Ledger) Save() error {
	if l.unlock == nil {
		return errUnlocked
	}
	if l.replaces {
		if err := setAside(l.path); err != nil {
			return err
		}
		l.replaces = false
	}
	return save(l.path, l.doc)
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
		lands, _ := reviewed["lands_on"].(obj)
		step.LandsOn = map[string]Landing{}
		for fp, raw := range lands {
			step.LandsOn[fp] = landingOf(raw)
		}
	}
	return step
}

// LandsOn is the fix f lands on at head, and false when no commit the ledger
// records as a fix wrote any of its lines. Of several, it is the newest: the
// newest fix's chain is the longest, so a finding attributed to the wrong one
// is at worst redesigned early.
func (l *Ledger) LandsOn(f FindingLines, head string) (Landing, bool) {
	fixed := map[string][]string{}
	for _, raw := range ledgerdoc.AsList(l.doc["entries"]) {
		e := raw.(obj)
		if sha := fixCommit(e); sha != "" {
			fixed[sha] = append(fixed[sha], ledgerdoc.AsString(e["fingerprint"]))
		}
	}
	if len(fixed) == 0 || f.Path == "" || f.Start < 1 {
		return Landing{}, false
	}
	wrote := l.git.LineCommits(head, f.Path, f.Start, max(f.Start, f.End))
	for _, step := range slices.Backward(ledgerdoc.AsList(l.doc["steps"])) {
		for _, sha := range slices.Backward(ledgerdoc.AsStrings(step.(obj)["commits"])) {
			if wrote[sha] && fixed[sha] != nil {
				return Landing{Commit: sha, Fingerprints: fixed[sha]}, true
			}
		}
	}
	return Landing{}, false
}

// landings is the fix each of findings lands on at head, by fingerprint, as
// the ledger stores it.
func (l *Ledger) landings(findings []FindingLines, head string) obj {
	out := obj{}
	for _, f := range findings {
		if n, ok := l.LandsOn(f, head); ok {
			out[f.Fingerprint] = n.Doc()
		}
	}
	return out
}

// EntryLanding is the fix the finding entry records lands on, and the zero
// Landing when it lands on none.
func EntryLanding(entry obj) Landing {
	return landingOf(entry["lands_on"])
}

// fixCommit is the commit that fixed entry, and "" when none did.
func fixCommit(entry obj) string {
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
		if awaits(raw.(obj)) {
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

// awaits reports whether entry is a dismissal or deferral no Dismissal check
// has judged. A deferral the owner chose, which holds their owner_answer, awaits
// none: the check may not overturn it.
func awaits(entry obj) bool {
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

// openStep opens step number at head, with the untracked files the worktree
// holds and the base the step's review reads from.
func (l *Ledger) openStep(step string, number int64, head string, untracked []string, reviewBase any) {
	l.doc["open"] = obj{"step": step, "pass": number, "head": head, "started": now(),
		"untracked": ledgerdoc.StrsToAny(untracked), "review_base": reviewBase}
}

// AppendPass records the open pass: its entries, then originBase as the
// phase's origin base unless it is empty, then the step.
func (l *Ledger) AppendPass(s Step, entries []obj, originBase string) {
	recorded := ledgerdoc.AsList(l.doc["entries"])
	for _, e := range entries {
		recorded = append(recorded, maps.Clone(e))
	}
	l.doc["entries"] = recorded
	if originBase != "" {
		l.doc["origin_base"] = originBase
	}
	l.appendStep("pass", s)
}

// AppendCheck records the open Dismissal check.
func (l *Ledger) AppendCheck(s Step) {
	l.appendStep("check", s)
}

// appendStep records the open step as name. The review `loop run` recorded in
// the step stays with it, so every recorded pass that ran a review says which
// head it reviewed and what that cost.
func (l *Ledger) appendStep(name string, s Step) {
	open, _ := l.doc["open"].(obj)
	step := obj{
		"step":         name,
		"pass":         open["pass"],
		"head_before":  open["head"],
		"head_after":   s.HeadAfter,
		"commits":      ledgerdoc.StrsToAny(s.Commits),
		"fingerprints": ledgerdoc.StrsToAny(s.Fingerprints),
		"unfixed":      ledgerdoc.StrsToAny(s.Unfixed),
		"warnings":     ledgerdoc.StrsToAny(s.Warnings),
		"recorded":     now(),
	}
	if len(s.OtherCommits) > 0 {
		others := make([]any, len(s.OtherCommits))
		for i, o := range s.OtherCommits {
			others[i] = obj{"commit": o.Commit, "reason": o.Reason}
		}
		step["other_commits"] = others
	}
	if reviewed, ok := open["reviewed"].(obj); ok {
		step["reviewed"] = maps.Clone(reviewed)
	}
	l.doc["steps"] = append(ledgerdoc.AsList(l.doc["steps"]), step)
}

// ApplyVerdicts sets, on the entry at each index of Entries, every field its
// update holds.
func (l *Ledger) ApplyVerdicts(updates map[int]obj) {
	entries := ledgerdoc.AsList(l.doc["entries"])
	for n, update := range updates {
		maps.Copy(entries[n].(obj), update)
	}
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

// RejectReport records in the open step that a report recorded into it was
// rejected at head for errs, and adds to the step's locks what that report
// locks, and to its findings those the report was to decide. The step stays
// open, and recording it drops all three.
func (l *Ledger) RejectReport(errs []string, head string, locks Locks, findings map[string]obj) {
	open := l.doc["open"].(obj)
	held := l.Locks()
	for fp, values := range locks {
		for name, value := range values {
			held.Set(fp, name, value)
		}
	}
	stored := obj{}
	for fp, values := range held {
		row := obj{}
		for name, value := range values {
			row[name] = value
		}
		stored[fp] = row
	}
	open["locks"] = stored
	if len(findings) > 0 {
		kept, _ := open["findings"].(obj)
		if kept == nil {
			kept = obj{}
		}
		for fp, f := range findings {
			kept[fp] = f
		}
		open["findings"] = kept
	}
	open["violations"] = append(ledgerdoc.AsList(open["violations"]),
		obj{"at": now(), "head": head, "errors": ledgerdoc.StrsToAny(errs)})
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
func reopenUnreliable(git reviewgit.Repo, ledger obj, at func() (string, error)) error {
	if !ledgerdoc.Truthy(ledger["unreliable"]) {
		return nil
	}
	if open, ok := ledger["open"].(obj); ok {
		head, err := at()
		if err != nil {
			return err
		}
		if !git.IsAncestor(ledgerdoc.AsString(open["head"]), head) {
			return nil
		}
		delete(open, openedByKey)
	}
	ledger["unreliable"] = nil
	return nil
}

// ClearOpen closes the open step.
func (l *Ledger) ClearOpen() {
	l.doc["open"] = nil
}

func ledgerPath(git reviewgit.Repo, phase string) (string, string, error) {
	branch := git.GitQuiet("symbolic-ref", "--quiet", "--short", "HEAD")
	if branch == "" {
		return "", "", ledgerdoc.Refuse("HEAD is detached: the ledger is keyed by branch") // [lydite:exclude_from_mutation][callers read the path and branch only when err is nil]
	}
	path, err := branchLedgerPath(git, branch, phase)
	if err != nil {
		return "", "", err
	}
	return path, branch, nil
}

// branchLedgerPath is where the phase's ledger of branch is kept, whatever is
// checked out.
func branchLedgerPath(git reviewgit.Repo, branch, phase string) (string, error) {
	common, err := git.Git("rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	return filepath.Join(common, "agtk-review-ledger", branch, phase+".json"), nil
}

// load returns the ledger at path, or nil and the reason the stored ledger was
// set aside as lost. Both are empty when there is no ledger. A step the stored
// ledger marks unreliable is returned reopened (reopenUnreliable); the file
// keeps the mark until a command that writes the ledger saves it.
func load(git reviewgit.Repo, path string) (obj, string, error) {
	return loadAt(git, path, git.Head)
}

// loadAt is load for a branch whose head is what at answers.
func loadAt(git reviewgit.Repo, path string, at func() (string, error)) (obj, string, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, "", nil
	}
	data, err := os.ReadFile(path) // #nosec G304 -- the ledger at the path this package derives from the git common directory
	if err != nil {
		return nil, "unreadable: " + err.Error(), nil
	}
	doc, err := ledgerdoc.ParseJSON(data)
	if err == nil {
		err = checkShape(doc)
	}
	if err != nil {
		return nil, "unreadable: " + err.Error(), nil
	}
	ledger := doc.(obj)
	if steps := ledgerdoc.AsList(ledger["steps"]); len(steps) > 0 {
		last := ledgerdoc.AsString(steps[len(steps)-1].(obj)["head_after"])
		if last != "" {
			head, err := at()
			if err != nil {
				return nil, "", err
			}
			if !git.IsAncestor(last, head) {
				return nil, fmt.Sprintf("its last recorded head %s is not in this branch's history", ledgerdoc.Prefix(last, 12)), nil
			}
		}
	}
	if err := reopenUnreliable(git, ledger, at); err != nil {
		return nil, "", err
	}
	return ledger, "", nil
}

// save writes ledger to path whole, through a temporary file renamed over it,
// so a reader never sees a torn ledger. The caller holds the ledger's lock:
// without it, a write made between another writer's load and save is lost.
func save(path string, ledger obj) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	body, err := ledgerdoc.Dumps(ledger)
	if err != nil {
		return err
	}
	// A fresh, exclusively created file never follows a link planted at a
	// predictable name beside the ledger.
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	err = writeAndClose(f, append(body, '\n'))
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		// The write's or the rename's error is the one reported: a temporary
		// file that also cannot be removed adds nothing the caller can act on.
		_ = os.Remove(tmp)
	}
	return err
}

// syncFile is the part of *os.File that writeAndClose uses.
type syncFile interface {
	Write(p []byte) (int, error)
	Sync() error
	Close() error
}

// writeAndClose writes body to f and syncs it, and closes f whatever fails.
// It returns the first error of the three, so a failed write is never
// reported as a ledger saved.
func writeAndClose(f syncFile, body []byte) error {
	_, err := f.Write(body)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// setAside moves a lost ledger to path.lost-<time>, beside where it was.
func setAside(path string) error {
	if _, err := os.Stat(path); err != nil {
		return nil
	}
	return os.Rename(path, path+".lost-"+strings.ReplaceAll(now(), ":", ""))
}
