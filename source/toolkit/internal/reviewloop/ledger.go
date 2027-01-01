package reviewloop

import (
	"maps"
	"os"
	"path/filepath"
	"slices"

	"go.pedromvgomes.dev/agentic-toolkit/ledgerdoc"
	"go.pedromvgomes.dev/agentic-toolkit/reviewloop"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewgit"
)

// Ledger is a phase's ledger, read from where it is kept. Its document is
// reached only through its methods, so a step recorded into it changes only
// what those methods change. What a phase does next is the library's to decide; this
// package reads, records and saves.
//
// A Ledger that is saved is held from its read to its last save, by its home's
// lock, and dropped by Release.
type Ledger struct {
	*reviewloop.Ledger
	home home
	// git is what describing a finding or a commit asks.
	git reviewgit.Repo
	// doc is the document the library's Ledger holds.
	doc obj
}

// newLedger is the ledger of doc, kept in h.
func newLedger(git reviewgit.Repo, h home, doc obj) *Ledger {
	return holding(git, h, reviewloop.New(doc, gitHistory{git: git, head: h.head}))
}

// holding is the ledger the library read, kept in h.
func holding(git reviewgit.Repo, h home, l *reviewloop.Ledger) *Ledger {
	return &Ledger{Ledger: l, home: h, git: git, doc: l.Doc()}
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

// Load reads the phase's ledger of the branch checked out in the repository at
// dir, and takes the local ledger's lock first. The caller holds that lock until
// it calls Release, which it does once its last Save is made, and it takes the
// lock nowhere else meanwhile: a second lock of the same ledger waits on the
// first. A ledger that is lost is not returned, and lost says why; lost is empty
// when there is no ledger. Either way, and on an error, the lock is already
// released.
func Load(dir, phase string) (*Ledger, string, error) {
	git := reviewgit.Repo{Dir: dir}
	h, _, err := homeHere(git, phase)
	if err != nil {
		return nil, "", err
	}
	if err := h.lock(); err != nil {
		return nil, "", err
	}
	l, lost, err := load(git, h)
	if l == nil {
		h.release()
	}
	return l, lost, err
}

// Release drops the ledger's lock. Releasing a ledger read without it, or
// releasing one twice, does nothing.
func (l *Ledger) Release() {
	if l != nil {
		l.home.release()
	}
}

// Save writes the ledger back where it was read from. One another writer may
// have changed since is not written: a local ledger whose lock is not held, and
// a pr ledger another machine saved.
func (l *Ledger) Save() error { return l.home.save(l.doc) }

// Current refuses unless HEAD is the commit the phase stands at. For the pr phase
// that is the branch's head on GitHub, so what a step records names no commit
// another clone cannot fetch; the local phase stands at HEAD.
func (l *Ledger) Current() error { return l.home.current() }

// Shared reports whether every clone of the repository reads the ledger, so that
// another one may record the step this one opened.
func (l *Ledger) Shared() bool { return l.home.shared() }

// LandsOn is the fix f lands on at head, and false when no commit the ledger
// records as a fix wrote any of its lines. Of several, it is the newest: the
// newest fix's chain is the longest, so a finding attributed to the wrong one
// is at worst redesigned early.
func (l *Ledger) LandsOn(f FindingLines, head string) (Landing, bool) {
	fixed := map[string][]string{}
	for _, raw := range ledgerdoc.AsList(l.doc["entries"]) {
		e := raw.(obj)
		if sha := reviewloop.FixCommit(e); sha != "" {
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

// openStep opens step number at head, with the untracked files the worktree
// holds, when the phase keeps them, and the base the step's review reads from.
func (l *Ledger) openStep(step string, number int64, head string, untracked []string, reviewBase any) {
	open := obj{"step": step, "pass": number, "head": head, "started": reviewloop.Now(), "review_base": reviewBase}
	l.holdUntracked(open, untracked)
	l.doc["open"] = open
}

// holdUntracked keeps the worktree's untracked files in the open step. A shared
// ledger's step holds none: they are not in the clone that may record it.
func (l *Ledger) holdUntracked(open obj, untracked []string) {
	if !l.Shared() {
		open["untracked"] = ledgerdoc.StrsToAny(untracked)
	}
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

// SetRulesBase keeps commit as the phase's rules base.
func (l *Ledger) SetRulesBase(commit string) {
	l.doc["rules_base"] = commit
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
		"recorded":     reviewloop.Now(),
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

// AddAcceptance records the owner's acceptance of fingerprint at head, now,
// in the step open, and returns it.
func (l *Ledger) AddAcceptance(fingerprint, head string, open OpenStep) Acceptance {
	a := Acceptance{Fingerprint: fingerprint, Head: head, Time: reviewloop.Now(), Step: open.Step, Pass: open.Pass, InStep: open.Step != ""}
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
			obj{"fingerprint": fp, "head": head, "time": reviewloop.Now(), "pass": pass})
		added = true
	}
	return added
}

// ApplyVerdicts sets, on the entry at each index of Entries, every field its
// update holds.
func (l *Ledger) ApplyVerdicts(updates map[int]obj) {
	entries := ledgerdoc.AsList(l.doc["entries"])
	for n, update := range updates {
		maps.Copy(entries[n].(obj), update)
	}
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
		obj{"at": reviewloop.Now(), "head": head, "errors": ledgerdoc.StrsToAny(errs)})
}

// Summary is what status prints of the ledger and what the phase does next,
// with extra's fields added.
func (l *Ledger) Summary(extra obj) (obj, error) {
	out, err := l.Ledger.Summary(extra)
	if err != nil {
		return nil, err
	}
	out["ledger"] = l.home.String()
	return out, nil
}

// load is the ledger h holds, or nil and the reason the stored ledger is lost.
// The reason is empty when there is no ledger. A step the stored ledger marks
// unreliable is returned reopened; what is stored keeps the mark until a command
// that writes the ledger saves it.
func load(git reviewgit.Repo, h home) (*Ledger, string, error) {
	l, _, lost, err := readStored(git, h)
	return l, lost, err
}

// readStored is load with the bytes the ledger was read from, for what in a lost one
// outlives the history it is of.
func readStored(git reviewgit.Repo, h home) (l *Ledger, data []byte, lost string, err error) {
	data, lost, err = h.read()
	if data == nil || err != nil {
		return nil, nil, lost, err
	}
	read, lost, err := reviewloop.Read(data, gitHistory{git: git, head: h.head})
	if read == nil {
		return nil, data, lost, err
	}
	return holding(git, h, read), data, "", nil
}

// save writes ledger to path whole, through a temporary file renamed over it,
// so a reader never sees a torn ledger. The caller holds the ledger's lock:
// without it, a write made between another writer's load and save is lost.
func save(path string, ledger obj) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	body, err := reviewloop.Encode(ledger)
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
	err = writeAndClose(f, body)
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
