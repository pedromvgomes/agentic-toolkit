// Package triagecheck is the triage contract's checker behind
// `agtk code-review triage`: it keeps the review loops' ledger, and checks a
// triage step against git before it is recorded there.
//
// The triager's report is prose from a model, so nothing in it is taken on its
// word: every fix must be a commit in the step's range, every commit in that
// range must be a reported fix, every dismissal must cite lines that exist at
// HEAD, and a prompt-injection finding is never dismissed: it is left for a
// person. The checker is the only writer of the ledger, so the ledger never
// holds a step that failed those checks. A fix whose commit touches neither the
// finding's file nor a file the entry's fix_files names is recorded with a
// warning, because a finding can be closed by a change elsewhere.
//
// A finding that is not fixed here may be deferred when an open issue records
// it, named with its repository (owner/repo#N or its URL, never a bare #N),
// with the issue confirmed through gh to be open and to carry agtk:deferred and
// the label of the finding's severity: an AMBER or GREEN finding whatever its
// origin, a RED one only when its origin is preexisting. A finding with no
// origin is introduced, so an introduced RED is never deferred. The Dismissal
// check judges a deferral as it judges a dismissal.
//
// The first pass's review document names the origin base every finding's
// origin was judged against (origin_base). The ledger keeps it, and status
// prints it, so a later pass that reviews only fix commits judges origin
// against the same base.
//
// A report whose fields do not agree with each other (a decision the outcome
// cannot follow, a missing decision) is refused and nothing is recorded: the
// step stays open and the report is corrected and recorded again. A step that
// contradicts git or the contract marks the ledger unreliable.
//
// Git and GitHub are read through the git and gh executables on PATH, run in
// the repository the ledger belongs to.
//
// A phase's cap is set when its ledger is created and spent one pass at a
// time. Raise lifts the cap of an existing ledger, never above RaiseCeiling,
// and the ledger keeps every raise (raised: from, to, at), so a phase that ran
// past its first cap says who allowed it and when.
//
// Contract: pr-review-resolver's references/triage.md. Exit status: 0 the step
// holds (or the command succeeded), 1 the step is unreliable or the command
// refused.
package triagecheck

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// Version is the ledger format the checker reads and writes.
	Version = 1
	// Cap is the most passes a phase may take, and the default of --max.
	Cap = 5
	// RaiseCeiling is the most passes a raise may allow a phase.
	RaiseCeiling = 50
)

// Phases are the review phases a ledger is kept for: before the pull request
// and after it.
var Phases = []string{"local", "pr"}

// Steps are the steps a phase opens: a pass, or the Dismissal check.
var Steps = []string{"pass", "check"}

var (
	decisions   = []string{"fix", "dismiss", "escalate", "defer"}
	escalations = []string{"local-fix", "reproduced", "no-repro", "person"}
	outcomes    = []string{"fixed", "dismissed", "unfixed", "left", "deferred"}
	// A deferred finding is real and is not fixed in this change: an open
	// issue records it. A finding of these severities is deferred only when its
	// origin is preexisting: a RED the change introduced is always fixed in it.
	deferrableOnlyIfPreexisting = []string{"RED"}
	// Whether a finding's defect was already reachable at the change's base. A
	// finding that carries no origin is introduced: uncertainty never lets a
	// regression the change made be deferred.
	origins = []string{"introduced", "preexisting"}
	// Every issue a finding is deferred to carries deferredLabel and the label
	// of the finding's severity, so the open deferrals of a repository and how
	// much each matters are read off its labels.
	severities = []string{"RED", "AMBER", "GREEN"}
	// What a failure scenario damages if it happens. An improbable dismissal
	// is judged by this, never by the finding's category: only harm none may
	// be dismissed as improbable, whatever the finding is filed under.
	harms = []string{"none", "security", "data", "silent"}
	// The outcomes the Dismissal check judges: a deferral is a decision that a
	// finding is not fixed here, and is as open to being wrong as a dismissal.
	checked = []string{"dismissed", "deferred"}
)

const (
	deferredLabel = "agtk:deferred"
	// A finding filed under this category, or under a sub-category of it such
	// as security:prompt-injection:suppression, says the change carries text
	// written to steer a reviewer. Only a person decides what to do about it:
	// the Fixer that dismisses or fixes one has acted on the very text the
	// finding is about.
	promptInjection = "security:prompt-injection"
)

func severityLabel(severity string) string { return "agtk:severity-" + strings.ToLower(severity) }

func contains(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

// Options is where a command runs and writes.
type Options struct {
	// Dir is the repository whose ledger the command keeps; git and gh run
	// there.
	Dir    string
	Stdout io.Writer
	Stderr io.Writer
}

// refusal is a command that cannot go on; its message says why.
type refusal struct{ msg string }

func (r *refusal) Error() string { return r.msg }

func refuse(format string, args ...any) error {
	return &refusal{msg: fmt.Sprintf(format, args...)}
}

// checker is one run of a command.
type checker struct {
	Options
	// formErrors are the errors that are a mistake in how a report was
	// written, not a contradiction of git or of the contract. A step whose
	// errors are all of this kind is refused and nothing is recorded, so the
	// report can be corrected and recorded again.
	formErrors map[string]bool
	// warnings are what a recorded step noticed without refusing it.
	warnings []string
	// repo and repoErr are the one lookup of the checkout's own repository a
	// run makes.
	repo, repoErr string
	repoRead      bool
}

func newChecker(o Options) *checker {
	if o.Stdout == nil {
		o.Stdout = io.Discard
	}
	if o.Stderr == nil {
		o.Stderr = io.Discard
	}
	return &checker{Options: o, formErrors: map[string]bool{}}
}

// form records message as an error in how the report was written.
func (c *checker) form(errs *[]string, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	*errs = append(*errs, msg)
	c.formErrors[msg] = true
}

// allForm reports whether errs holds errors and every one is a form error.
func (c *checker) allForm(errs []string) bool {
	if len(errs) == 0 {
		return false
	}
	for _, e := range errs {
		if !c.formErrors[e] {
			return false
		}
	}
	return true
}

// errReported is a step that was refused or marked unreliable and has
// already written its own account to stderr.
var errReported = errors.New("the step was refused or is unreliable")

// finish turns a command's outcome into its exit status. A refusal prints
// `refused:` and its reason and exits 1, as does a step that reported its own
// failure; any other error is returned for the caller to report.
func (c *checker) finish(err error) (int, error) {
	var r *refusal
	switch {
	case err == nil:
		return 0, nil
	case errors.As(err, &r):
		fmt.Fprintf(c.Stderr, "refused: %s\n", r.msg)
		return 1, nil
	case errors.Is(err, errReported):
		return 1, nil
	default:
		return 0, err
	}
}

func now() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05Z")
}

func (c *checker) print(v any) error {
	out, err := dumps(v)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(c.Stdout, "%s\n", out)
	return err
}

func (c *checker) ledgerPath(phase string) (string, string, error) {
	branch := c.gitQuiet("symbolic-ref", "--quiet", "--short", "HEAD")
	if branch == "" {
		return "", "", refuse("HEAD is detached: the ledger is keyed by branch") // [lydite:exclude_from_mutation][callers read the path and branch only when err is nil]
	}
	common, err := c.git("rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", "", err
	}
	return filepath.Join(common, "agtk-review-ledger", branch, phase+".json"), branch, nil
}

// checkShape fails unless ledger has every key, of the type, that the commands
// read. A ledger that parses as JSON with the right version and the wrong
// shape is as unreadable as one that does not parse: reading it would stop
// the command partway instead of setting it aside.
func checkShape(doc any) error {
	ledger, ok := doc.(obj)
	if !ok {
		return fmt.Errorf("the ledger is a %s, not an object", kindOf(doc))
	}
	if v := ledger["version"]; kindOf(v) != kindInt || asInt(v) != Version {
		return fmt.Errorf("version %s", repr(v))
	}
	for _, f := range []struct {
		key      string
		kinds    []string
		optional bool
	}{
		{"phase", []string{kindStr}, false},
		{"branch", []string{kindStr}, false},
		{"max", []string{kindInt}, false},
		{"unreliable", []string{kindStr, kindNone}, false},
		{"origin_base", []string{kindStr, kindNone}, true},
	} {
		if _, err := require(ledger, f.key, f.kinds, "the ledger", f.optional); err != nil {
			return err
		}
	}
	if err := checkRaisedShape(ledger); err != nil {
		return err
	}
	opened, err := require(ledger, "open", []string{kindDict, kindNone}, "the ledger", false)
	if err != nil {
		return err
	}
	if open, ok := opened.(obj); ok {
		if err := checkOpenShape(open); err != nil {
			return err
		}
	}
	steps, err := require(ledger, "steps", []string{kindList}, "the ledger", false)
	if err != nil {
		return err
	}
	for n, raw := range steps.([]any) {
		if err := checkStepShape(n, raw); err != nil {
			return err
		}
	}
	entries, err := require(ledger, "entries", []string{kindList}, "the ledger", false)
	if err != nil {
		return err
	}
	for n, raw := range entries.([]any) {
		if err := checkEntryShape(n, raw); err != nil {
			return err
		}
	}
	return nil
}

// checkRaisedShape fails unless every raise the ledger records has its from,
// to and at, each raise starts at the cap the one before it reached, lifts it,
// and the last reaches the ledger's max. A ledger that records no raise has no
// raised key.
func checkRaisedShape(ledger obj) error {
	raised, err := require(ledger, "raised", []string{kindList}, "the ledger", true)
	if err != nil || raised == nil {
		return err
	}
	var reached int64
	for n, raw := range raised.([]any) {
		where := fmt.Sprintf("raise %d", n)
		raise, ok := raw.(obj)
		if !ok {
			return fmt.Errorf("%s is a %s, not an object", where, kindOf(raw))
		}
		for _, f := range []struct{ key, kind string }{{"from", kindInt}, {"to", kindInt}, {"at", kindStr}} {
			if _, err := require(raise, f.key, []string{f.kind}, where, false); err != nil {
				return err
			}
		}
		from, to := asInt(raise["from"]), asInt(raise["to"])
		if to <= from {
			return fmt.Errorf("%s lowers the cap from %d to %d", where, from, to)
		}
		if n > 0 && from != reached {
			return fmt.Errorf("%s starts from %d, not the %d the raise before it reached", where, from, reached)
		}
		reached = to
	}
	if len(raised.([]any)) > 0 && reached != asInt(ledger["max"]) {
		return fmt.Errorf("the ledger 'max' is %d, not the %d its last raise reached", asInt(ledger["max"]), reached)
	}
	return nil
}

// checkOpenShape fails unless the open step has every key the commands read.
func checkOpenShape(open obj) error {
	step, err := require(open, "step", []string{kindStr}, "the open step", false)
	if err != nil {
		return err
	}
	if !contains(Steps, step.(string)) {
		return fmt.Errorf("the open step is a %s", repr(step))
	}
	if _, err := require(open, "pass", []string{kindInt}, "the open step", false); err != nil {
		return err
	}
	if _, err := require(open, "head", []string{kindStr}, "the open step", false); err != nil {
		return err
	}
	if _, err := require(open, "review_base", []string{kindStr, kindNone}, "the open step", true); err != nil {
		return err
	}
	if _, present := open["untracked"]; present {
		return requireStrings(open, "untracked", "the open step")
	}
	return nil
}

// checkStepShape fails unless recorded step n has every key the commands
// read.
func checkStepShape(n int, raw any) error {
	where := fmt.Sprintf("step %d", n)
	step, ok := raw.(obj)
	if !ok {
		return fmt.Errorf("%s is a %s, not an object", where, kindOf(raw))
	}
	name, err := require(step, "step", []string{kindStr}, where, false)
	if err != nil {
		return err
	}
	if !contains(Steps, name.(string)) {
		return fmt.Errorf("%s is a %s", where, repr(name))
	}
	for _, f := range []struct {
		key  string
		kind string
	}{{"pass", kindInt}, {"head_before", kindStr}, {"head_after", kindStr}} {
		if _, err := require(step, f.key, []string{f.kind}, where, false); err != nil {
			return err
		}
	}
	for _, key := range []string{"commits", "unfixed"} {
		if err := requireStrings(step, key, where); err != nil {
			return err
		}
	}
	return nil
}

// checkEntryShape fails unless ledger entry n has every key the commands
// read.
func checkEntryShape(n int, raw any) error {
	where := fmt.Sprintf("entry %d", n)
	entry, ok := raw.(obj)
	if !ok {
		return fmt.Errorf("%s is a %s, not an object", where, kindOf(raw))
	}
	for _, f := range []struct {
		key      string
		kinds    []string
		optional bool
	}{
		{"fingerprint", []string{kindStr}, false},
		{"outcome", []string{kindStr}, false},
		{"dismissal_check", []string{kindStr, kindNone}, false},
		{"path", []string{kindStr, kindNone}, true},
	} {
		if _, err := require(entry, f.key, f.kinds, where, f.optional); err != nil {
			return err
		}
	}
	return nil
}

// require returns container[key] when it holds one of kinds, and fails naming
// where it is missing or ill-typed. A boolean is never an int.
func require(container obj, key string, kinds []string, where string, optional bool) (any, error) {
	value, present := container[key]
	if !present {
		if optional {
			return nil, nil
		}
		return nil, fmt.Errorf("%s has no %s", where, quote(key))
	}
	if !contains(kinds, kindOf(value)) {
		return nil, fmt.Errorf("%s %s is %s", where, quote(key), kindOf(value))
	}
	return value, nil
}

func requireStrings(container obj, key, where string) error {
	items, err := require(container, key, []string{kindList}, where, false)
	if err != nil {
		return err
	}
	for _, item := range asList(items) {
		if _, ok := item.(string); !ok {
			return fmt.Errorf("%s %s holds something that is not a string", where, quote(key))
		}
	}
	return nil
}

// load returns the ledger at path, or nil and the reason the stored ledger was
// set aside as lost. Both are empty when there is no ledger.
func (c *checker) load(path string) (obj, string, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, "", nil
	}
	data, err := os.ReadFile(path) // #nosec G304 -- the ledger at the path this package derives from the git common directory
	if err != nil {
		return nil, "unreadable: " + err.Error(), nil
	}
	doc, err := parseJSON(data)
	if err == nil {
		err = checkShape(doc)
	}
	if err != nil {
		return nil, "unreadable: " + err.Error(), nil
	}
	ledger := doc.(obj)
	if steps := asList(ledger["steps"]); len(steps) > 0 {
		last := asString(steps[len(steps)-1].(obj)["head_after"])
		if last != "" {
			head, err := c.head()
			if err != nil {
				return nil, "", err
			}
			if !c.isAncestor(last, head) {
				return nil, fmt.Sprintf("its last recorded head %s is not in this branch's history", prefix(last, 12)), nil
			}
		}
	}
	return ledger, "", nil
}

func save(path string, ledger obj) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	body, err := dumps(ledger)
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

// readDoc returns what path holds. A file that cannot be read or parsed is
// refused.
func (c *checker) readDoc(path string) (any, error) {
	full := path
	if !filepath.IsAbs(full) && c.Dir != "" {
		full = filepath.Join(c.Dir, full)
	}
	data, err := os.ReadFile(full) // #nosec G304 -- a review, report or verdicts document the invoker named on the command line
	if err == nil {
		var doc any
		if doc, err = parseJSON(data); err == nil {
			return doc, nil
		}
	}
	return nil, refuse("%s: %v", path, err)
}

// readJSON returns what path holds under key, of whatever type. A file that
// cannot be read or parsed is refused; what it holds is judged by shaped.
func (c *checker) readJSON(path, key string) (any, error) {
	doc, err := c.readDoc(path)
	if err != nil {
		return nil, err
	}
	if m, ok := doc.(obj); ok {
		return m[key], nil
	}
	return nil, nil
}

// supersede marks superseded every dismissal awaiting the check whose
// fingerprint has a later entry that ends fixed. The fix replaced it, so it no
// longer stands: a check of it would judge a decision nothing acts on, and an
// overturn would ask for a fix that has already landed.
func supersede(ledger obj) {
	entries := asList(ledger["entries"])
	for n, raw := range entries {
		entry := raw.(obj)
		if contains(checked, asString(entry["outcome"])) && entry["dismissal_check"] == nil &&
			fixedLater(entries[n+1:], entry["fingerprint"]) {
			entry["dismissal_check"] = "superseded"
		}
	}
}

// fixedLater reports whether an entry of later ends fixed under fingerprint.
func fixedLater(later []any, fingerprint any) bool {
	for _, raw := range later {
		if l := raw.(obj); l["fingerprint"] == fingerprint && l["outcome"] == "fixed" {
			return true
		}
	}
	return false
}

// awaitingCheck is the standing dismissals no check has judged yet.
func awaitingCheck(ledger obj) []obj {
	supersede(ledger)
	var out []obj
	for _, raw := range asList(ledger["entries"]) {
		e := raw.(obj)
		if contains(checked, asString(e["outcome"])) && e["dismissal_check"] == nil {
			out = append(out, e)
		}
	}
	return out
}

func passes(ledger obj) int64 {
	var n int64
	for _, s := range asList(ledger["steps"]) {
		if s.(obj)["step"] == "pass" {
			n++
		}
	}
	return n
}

// state is what the phase does next: review, check, clean, left, stalled,
// capped, unreliable or open.
//
// Left is clean but for findings left for a person: the phase has nothing
// more to do, and it is not clean while one of them stands.
//
// Clean holds for the head it was reached at. Commits past that head are
// unreviewed, and a later review of them can report findings the ledger has
// no entry for, so a clean phase whose HEAD has moved on reopens: the next
// pass reviews from the clean head to HEAD and counts against the cap.
func (c *checker) state(ledger obj) (obj, error) {
	if truthy(ledger["unreliable"]) {
		return obj{"next": "unreliable", "reason": ledger["unreliable"]}, nil
	}
	if open, ok := ledger["open"].(obj); ok {
		current, err := c.head()
		if err != nil {
			return nil, err
		}
		return obj{"next": "open", "step": open["step"], "began_at": open["head"],
			"head_moved": current != asString(open["head"])}, nil
	}
	steps := asList(ledger["steps"])
	if len(steps) == 0 {
		return obj{"next": "review", "base": nil}, nil
	}
	last := steps[len(steps)-1].(obj)
	max := asInt(ledger["max"])
	if truthy(last["unfixed"]) {
		return obj{"next": "stalled", "standing": last["unfixed"]}, nil
	}
	if truthy(last["commits"]) {
		if passes(ledger) >= max {
			return obj{"next": "capped", "unreviewed": last["commits"]}, nil
		}
		return obj{"next": "review", "base": last["head_before"], "head": last["head_after"]}, nil
	}
	if len(awaitingCheck(ledger)) > 0 {
		return obj{"next": "check"}, nil
	}
	current, err := c.head()
	if err != nil {
		return nil, err
	}
	cleanAt := asString(last["head_after"])
	if current != cleanAt {
		unreviewed, err := c.commitsBetween(cleanAt, current)
		if err != nil {
			return nil, err
		}
		if passes(ledger) >= max {
			return obj{"next": "capped", "unreviewed": strsToAny(unreviewed), "clean_at": cleanAt}, nil
		}
		return obj{"next": "review", "base": cleanAt, "head": current, "reopened": true, "clean_at": cleanAt}, nil
	}
	left := map[string]bool{}
	for _, raw := range asList(ledger["entries"]) {
		if e := raw.(obj); e["outcome"] == "left" {
			left[asString(e["fingerprint"])] = true
		}
	}
	if len(left) > 0 {
		return obj{"next": "left", "standing": strsToAny(sortedKeys(left))}, nil
	}
	return obj{"next": "clean"}, nil
}

func (c *checker) summary(ledger obj, path string, extra obj) (obj, error) {
	out := obj{
		"ledger":               path,
		"phase":                ledger["phase"],
		"branch":               ledger["branch"],
		"max":                  ledger["max"],
		"passes":               passes(ledger),
		"dismissals_unchecked": len(awaitingCheck(ledger)),
	}
	st, err := c.state(ledger)
	if err != nil {
		return nil, err
	}
	for k, v := range st {
		out[k] = v
	}
	if truthy(ledger["origin_base"]) {
		out["origin_base"] = ledger["origin_base"]
	}
	if truthy(ledger["raised"]) {
		out["raised"] = ledger["raised"]
	}
	var deferred []any
	for _, raw := range asList(ledger["entries"]) {
		if e := raw.(obj); e["outcome"] == "deferred" {
			deferred = append(deferred, obj{"fingerprint": e["fingerprint"], "issue": e["issue"]})
		}
	}
	if len(deferred) > 0 {
		out["deferred"] = deferred
	}
	for k, v := range extra {
		out[k] = v
	}
	return out, nil
}

// Path prints the phase's ledger path.
func Path(o Options, phase string) (int, error) {
	c := newChecker(o)
	return c.finish(func() error {
		path, _, err := c.ledgerPath(phase)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(c.Stdout, path)
		return err
	}())
}

// BeginOptions are what begin opens.
type BeginOptions struct {
	Phase string
	// Step is pass or check.
	Step string
	// Max is the most passes the phase may take; it is read only when the
	// ledger is created.
	Max int
	// Resume keeps an open step HEAD has moved past.
	Resume bool
}

// Begin snapshots HEAD and opens a step, or resumes the one that is open.
func Begin(o Options, b BeginOptions) (int, error) {
	c := newChecker(o)
	return c.finish(c.begin(b))
}

func (c *checker) begin(b BeginOptions) error {
	path, ledger, extra, err := c.beginLedger(b)
	if err != nil {
		return err
	}
	changed, untracked, err := c.worktree()
	if err != nil {
		return err
	}
	if len(changed) > 0 {
		return refuse("tracked files are modified: commit before a step begins, so every change in it is a commit")
	}
	current, err := c.state(ledger)
	if err != nil {
		return err
	}
	if current["next"] == "open" {
		return c.resumeStep(b, ledger, path, extra)
	}
	if err := canOpen(b, current); err != nil {
		return err
	}
	number := passes(ledger)
	if b.Step == "pass" {
		number++
	}
	head, err := c.head()
	if err != nil {
		return err
	}
	ledger["open"] = obj{"step": b.Step, "pass": number, "head": head, "started": now(),
		"untracked": strsToAny(untracked), "review_base": current["base"]}
	if err := save(path, ledger); err != nil {
		return err
	}
	extra["pass_number"] = number
	extra["step_state"] = "opened"
	extra["review_base"] = current["base"]
	extra["reopened"] = truthy(current["reopened"])
	return c.printSummary(ledger, path, extra)
}

// beginLedger is the phase's ledger path, its ledger and the ledger_state
// begin reports. A lost ledger is set aside, and a missing one is created
// with b.Max as its cap.
func (c *checker) beginLedger(b BeginOptions) (string, obj, obj, error) {
	path, branch, err := c.ledgerPath(b.Phase)
	if err != nil {
		return "", nil, nil, err
	}
	ledger, lost, err := c.load(path)
	if err != nil {
		return "", nil, nil, err
	}
	var extra obj
	switch {
	case lost != "":
		if err := setAside(path); err != nil {
			return "", nil, nil, err
		}
		extra = obj{"ledger_state": "lost", "lost_reason": lost}
	case ledger == nil:
		extra = obj{"ledger_state": "created"}
	default:
		extra = obj{"ledger_state": "resumed"}
	}
	if ledger == nil {
		if b.Max < 1 || b.Max > Cap {
			return "", nil, nil, refuse("--max must be between 1 and %d", Cap) // [lydite:exclude_from_mutation][callers read the ledger path only when err is nil]
		}
		ledger = obj{"version": Version, "phase": b.Phase, "branch": branch, "max": b.Max,
			"created": now(), "unreliable": nil, "open": nil, "steps": []any{}, "entries": []any{}}
	}
	return path, ledger, extra, nil
}

// resumeStep resumes the open step when b begins that step and HEAD is where
// it began, or has moved on from there and b resumes it.
func (c *checker) resumeStep(b BeginOptions, ledger obj, path string, extra obj) error {
	opened := ledger["open"].(obj)
	step := asString(opened["step"])
	start := asString(opened["head"])
	if step != b.Step {
		return refuse("a %s step is open and recorded nothing; begin that step, not a %s", step, b.Step)
	}
	head, err := c.head()
	if err != nil {
		return err
	}
	if start != head {
		if !b.Resume {
			return refuse("a %s step is open and HEAD has moved since it began at %s: "+
				"begin --step %s --resume to keep its start, so the commits made since "+
				"are accounted for when it is recorded", step, prefix(start, 12), step)
		}
		if !c.isAncestor(start, head) {
			return refuse("the open %s step began at %s, which is not in this branch's history; "+
				"the commits it made cannot be accounted for", step, prefix(start, 12))
		}
	}
	// Resuming keeps the step's start and the untracked files that existed
	// then, so whatever the step produced since is still checked at record.
	opened["resumed"] = now()
	if err := save(path, ledger); err != nil {
		return err
	}
	extra["pass_number"] = opened["pass"]
	extra["step_state"] = "resumed"
	extra["review_base"] = opened["review_base"]
	return c.printSummary(ledger, path, extra)
}

// canOpen refuses a step the phase's state does not open: a resume with no
// step open, a pass unless the phase is review, and the check unless it is
// check.
func canOpen(b BeginOptions, current obj) error {
	if b.Resume {
		return refuse("no step is open to resume; the phase is %s", str(current["next"]))
	}
	if b.Step == "pass" && current["next"] != "review" {
		return refuse("the phase is %s; a pass begins only when it is review", str(current["next"]))
	}
	if b.Step == "check" && current["next"] != "check" {
		return refuse("the phase is %s; the check begins only when it is check", str(current["next"]))
	}
	return nil
}

func (c *checker) printSummary(ledger obj, path string, extra obj) error {
	out, err := c.summary(ledger, path, extra)
	if err != nil {
		return err
	}
	return c.print(out)
}

// RecordOptions name a step's documents. A pass is recorded from Findings, the
// Dismissal check from Verdicts; exactly one is given.
type RecordOptions struct {
	Phase    string
	Findings string
	Verdicts string
	Report   string
}

// Record checks the open step's report against git and records it in the
// ledger. A report that does not hold together is refused with nothing
// recorded (exit 1, `refused:`); a step that contradicts git or the contract
// marks the ledger unreliable (exit 1, `triage unreliable:`).
func Record(o Options, r RecordOptions) (int, error) {
	c := newChecker(o)
	return c.finish(c.record(r))
}

func (c *checker) record(r RecordOptions) error {
	path, _, err := c.ledgerPath(r.Phase)
	if err != nil {
		return err
	}
	ledger, lost, err := c.load(path)
	if err != nil {
		return err
	}
	if ledger == nil {
		if lost == "" {
			lost = "absent"
		}
		return refuse("no ledger to record into (%s)", lost)
	}
	open, _ := ledger["open"].(obj)
	if len(open) == 0 {
		return refuse("no step is open: run begin first")
	}
	if (r.Findings != "") == (r.Verdicts != "") {
		return refuse("give exactly one of --findings (a pass) or --verdicts (the check)")
	}
	want := "check"
	if r.Findings != "" {
		want = "pass"
	}
	if open["step"] != want {
		return refuse("the open step is a %s, not a %s", str(open["step"]), want)
	}
	var errs []string
	if want == "pass" {
		errs, err = c.recordPass(ledger, r)
	} else {
		errs, err = c.recordCheck(ledger, r)
	}
	if err != nil {
		return err
	}
	if c.allForm(errs) {
		fmt.Fprintln(c.Stderr, "refused: the report does not hold together; nothing was recorded and the step is still open.")
		fmt.Fprintln(c.Stderr, "Correct the report and run record again:")
		for _, e := range errs {
			fmt.Fprintln(c.Stderr, "  - "+e)
		}
		return errReported
	}
	if len(errs) > 0 {
		ledger["unreliable"] = fmt.Sprintf("%s %d: %s", want, asInt(open["pass"]), strings.Join(errs, "; "))
		if err := save(path, ledger); err != nil {
			return err
		}
		fmt.Fprintln(c.Stderr, "triage unreliable:")
		for _, e := range errs {
			fmt.Fprintln(c.Stderr, "  - "+e)
		}
		return errReported
	}
	ledger["open"] = nil
	if err := save(path, ledger); err != nil {
		return err
	}
	for _, w := range c.warnings {
		fmt.Fprintln(c.Stderr, "warning: "+w)
	}
	var extra obj
	if len(c.warnings) > 0 {
		extra = obj{"warnings": strsToAny(c.warnings)}
	}
	return c.printSummary(ledger, path, extra)
}

// Status prints the ledger and what the phase does next.
func Status(o Options, phase string) (int, error) {
	c := newChecker(o)
	return c.finish(func() error {
		path, _, err := c.ledgerPath(phase)
		if err != nil {
			return err
		}
		ledger, lost, err := c.load(path)
		if err != nil {
			return err
		}
		if ledger == nil {
			state, reason := "absent", any(nil)
			if lost != "" {
				state, reason = "lost", lost
			}
			return c.print(obj{"ledger": path, "ledger_state": state, "lost_reason": reason,
				"next": "review", "base": nil, "passes": 0})
		}
		out, err := c.summary(ledger, path, nil)
		if err != nil {
			return err
		}
		out["entries"] = ledger["entries"]
		return c.print(out)
	}())
}

// RaiseOptions are the phase whose cap is raised and the cap it is raised to.
type RaiseOptions struct {
	Phase string
	// Max is the phase's new cap: above its current one, and at most
	// RaiseCeiling.
	Max int
}

// Raise lifts the cap of the phase's ledger to r.Max and records the raise in
// it. A phase with no ledger, or a lost one, has no cap to raise.
func Raise(o Options, r RaiseOptions) (int, error) {
	c := newChecker(o)
	return c.finish(c.raise(r))
}

func (c *checker) raise(r RaiseOptions) error {
	if r.Max > RaiseCeiling {
		return refuse("--max must be at most %d", RaiseCeiling)
	}
	path, _, err := c.ledgerPath(r.Phase)
	if err != nil {
		return err
	}
	ledger, lost, err := c.load(path)
	if err != nil {
		return err
	}
	if ledger == nil {
		if lost == "" {
			lost = "absent"
		}
		return refuse("no ledger whose cap to raise (%s): begin creates one", lost)
	}
	from := asInt(ledger["max"])
	if int64(r.Max) <= from {
		return refuse("--max must be above the current cap of %d", from)
	}
	ledger["max"] = r.Max
	ledger["raised"] = append(asList(ledger["raised"]), obj{"from": from, "to": r.Max, "at": now()})
	if err := save(path, ledger); err != nil {
		return err
	}
	return c.printSummary(ledger, path, obj{"raised_from": from})
}
