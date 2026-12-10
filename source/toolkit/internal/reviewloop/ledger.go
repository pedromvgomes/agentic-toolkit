package reviewloop

import (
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
type Ledger struct {
	path string
	git  reviewgit.Repo
	doc  obj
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
}

// Step is what a step established when it is recorded.
type Step struct {
	// HeadAfter is HEAD when the step is recorded.
	HeadAfter string
	// Commits is the commits the step landed, oldest first.
	Commits []string
	// Fingerprints is the fingerprints the step decided, sorted.
	Fingerprints []string
	// Unfixed is the fingerprints the step left standing, sorted: a phase
	// whose last step left one is stalled.
	Unfixed []string
	// Warnings is what the step noticed without refusing it.
	Warnings []string
}

// Load reads the phase's ledger in the repository at dir. A ledger that is
// lost is not returned, and lost says why; lost is empty when there is no
// ledger.
func Load(dir, phase string) (*Ledger, string, error) {
	git := reviewgit.Repo{Dir: dir}
	path, _, err := ledgerPath(git, phase)
	if err != nil {
		return nil, "", err
	}
	doc, lost, err := load(git, path)
	if err != nil || doc == nil {
		return nil, lost, err
	}
	return &Ledger{path: path, git: git, doc: doc}, "", nil
}

// Save writes the ledger back where it was read from.
func (l *Ledger) Save() error { return save(l.path, l.doc) }

// Open is the step the ledger holds open, and false when none is.
func (l *Ledger) Open() (OpenStep, bool) {
	open, _ := l.doc["open"].(obj)
	if len(open) == 0 {
		return OpenStep{}, false
	}
	return OpenStep{Step: ledgerdoc.AsString(open["step"]), Pass: ledgerdoc.AsInt(open["pass"]),
		Head: ledgerdoc.AsString(open["head"]), Untracked: ledgerdoc.AsStrings(open["untracked"])}, true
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

// awaits reports whether entry is a dismissal or deferral no Dismissal check
// has judged.
func awaits(entry obj) bool {
	return slices.Contains(checked, ledgerdoc.AsString(entry["outcome"])) && entry["dismissal_check"] == nil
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

// MarkUnreliable records why the phase can no longer be trusted. A phase
// marked unreliable does nothing more.
func (l *Ledger) MarkUnreliable(reason string) {
	l.doc["unreliable"] = reason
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
	common, err := git.Git("rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", "", err
	}
	return filepath.Join(common, "agtk-review-ledger", branch, phase+".json"), branch, nil
}

// load returns the ledger at path, or nil and the reason the stored ledger was
// set aside as lost. Both are empty when there is no ledger.
func load(git reviewgit.Repo, path string) (obj, string, error) {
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
			head, err := git.Head()
			if err != nil {
				return nil, "", err
			}
			if !git.IsAncestor(last, head) {
				return nil, fmt.Sprintf("its last recorded head %s is not in this branch's history", ledgerdoc.Prefix(last, 12)), nil
			}
		}
	}
	return ledger, "", nil
}

func save(path string, ledger obj) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	body, err := ledgerdoc.Dumps(ledger)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(body, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// setAside moves a lost ledger to path.lost-<time>, beside where it was.
func setAside(path string) error {
	if _, err := os.Stat(path); err != nil {
		return nil
	}
	return os.Rename(path, path+".lost-"+strings.ReplaceAll(now(), ":", ""))
}
