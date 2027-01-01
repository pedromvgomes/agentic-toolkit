package reviewloop

import (
	"fmt"
	"regexp"
	"slices"

	"go.pedromvgomes.dev/agentic-toolkit/ledgerdoc"
)

// commitID is a commit's full object id as git prints it, SHA-1 or SHA-256.
var commitID = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// questionID is a question's id as Ask draws it, in lower-case base32.
var questionID = regexp.MustCompile(`^[a-z2-7]{12}$`)

// fingerprint is a finding's fingerprint as a review writes it.
var fingerprint = regexp.MustCompile(`^[0-9a-f]{12}$`)

// answerOptions is every option a question may offer.
var answerOptions = []string{AnswerDefer, AnswerDirect, AnswerMore, AnswerCleared, AnswerStop}

// maxEntries is the most entries a ledger holds, and the most findings a
// review's lands_on names. What judges a ledger compares them pair by pair, and
// a ledger is text others can write.
const maxEntries = 1000

// requireCommits fails unless each of keys in container is a commit's full
// object id. An optional one may also be absent or null, which is how a ledger
// stores that there is no commit. A ledger is text others can write, and its
// commits are handed to git, which reads one that starts with a dash as an option.
func requireCommits(container obj, where string, optional bool, keys ...string) error {
	kinds := []string{ledgerdoc.KindStr}
	if optional {
		kinds = append(kinds, ledgerdoc.KindNone)
	}
	for _, key := range keys {
		value, err := ledgerdoc.Require(container, key, kinds, where, optional)
		if err != nil {
			return err
		}
		if value != nil && !commitID.MatchString(value.(string)) {
			return fmt.Errorf("%s %s is %s, not a full commit id", where, ledgerdoc.Quote(key), ledgerdoc.Repr(value))
		}
	}
	return nil
}

// checkShape fails unless ledger has every key, of the type, that the commands
// read. A ledger that parses as JSON with the right version and the wrong
// shape is as unreadable as one that does not parse: reading it would stop
// the command partway instead of setting it aside.
func checkShape(doc any) error {
	ledger, ok := doc.(obj)
	if !ok {
		return fmt.Errorf("the ledger is a %s, not an object", ledgerdoc.KindOf(doc))
	}
	if v := ledger["version"]; ledgerdoc.KindOf(v) != ledgerdoc.KindInt || ledgerdoc.AsInt(v) != Version {
		return fmt.Errorf("version %s", ledgerdoc.Repr(v))
	}
	for _, f := range []struct {
		key      string
		kinds    []string
		optional bool
	}{
		{"phase", []string{ledgerdoc.KindStr}, false},
		{"branch", []string{ledgerdoc.KindStr}, false},
		{"max", []string{ledgerdoc.KindInt}, false},
		{"unreliable", []string{ledgerdoc.KindStr, ledgerdoc.KindNone}, false},
	} {
		if _, err := ledgerdoc.Require(ledger, f.key, f.kinds, "the ledger", f.optional); err != nil {
			return err
		}
	}
	if err := requireCommits(ledger, "the ledger", true, "origin_base", "rules_base"); err != nil {
		return err
	}
	if err := checkRaisedShape(ledger); err != nil {
		return err
	}
	// A ledger none of whose findings was handed to a pull request has no handed_over.
	handed, err := ledgerdoc.Require(ledger, "handed_over", []string{ledgerdoc.KindDict}, "the ledger", true)
	if err != nil {
		return err
	}
	if handed != nil {
		if _, err := ledgerdoc.Require(handed.(obj), "pull_request", []string{ledgerdoc.KindInt}, "handed_over", false); err != nil {
			return err
		}
		if err := ledgerdoc.RequireStrings(handed.(obj), "fingerprints", "handed_over"); err != nil {
			return err
		}
	}
	opened, err := ledgerdoc.Require(ledger, "open", []string{ledgerdoc.KindDict, ledgerdoc.KindNone}, "the ledger", false)
	if err != nil {
		return err
	}
	if open, ok := opened.(obj); ok {
		if err := checkOpenShape(open); err != nil {
			return err
		}
	}
	steps, err := ledgerdoc.Require(ledger, "steps", []string{ledgerdoc.KindList}, "the ledger", false)
	if err != nil {
		return err
	}
	for n, raw := range steps.([]any) {
		if err := checkStepShape(n, raw); err != nil {
			return err
		}
	}
	entries, err := ledgerdoc.Require(ledger, "entries", []string{ledgerdoc.KindList}, "the ledger", false)
	if err != nil {
		return err
	}
	if count := len(entries.([]any)); count > maxEntries {
		return fmt.Errorf("the ledger 'entries' holds %d, more than %d", count, maxEntries)
	}
	for n, raw := range entries.([]any) {
		if err := checkEntryShape(n, raw); err != nil {
			return err
		}
		if err := checkAskedFingerprint(ledger, n, raw.(obj)); err != nil {
			return err
		}
	}
	// Each of these lists is absent from a ledger that holds nothing for it: no
	// finding its owner accepted, no question asked or answered, and no acceptance
	// a pass claimed that the owner had not recorded.
	for _, list := range []struct {
		key   string
		check func(int, any) error
	}{
		{"acceptances", checkAcceptanceShape},
		{"answers", checkAnswerShape},
		{"questions", checkQuestionShape},
		{"refused_acceptances", checkRefusedAcceptanceShape},
	} {
		if err := checkListShape(ledger, list.key, list.check); err != nil {
			return err
		}
	}
	return checkCarriedShape(ledger)
}

// checkListShape fails unless ledger's list under key, when there is one, passes
// check item by item.
func checkListShape(ledger obj, key string, check func(int, any) error) error {
	items, err := ledgerdoc.Require(ledger, key, []string{ledgerdoc.KindList}, "the ledger", true)
	if err != nil {
		return err
	}
	for n, raw := range ledgerdoc.AsList(items) {
		if err := check(n, raw); err != nil {
			return err
		}
	}
	return nil
}

// checkCarriedShape fails unless each finding the ledger says was carried from the
// local phase is named, and its chain when it gives one. A ledger none was carried
// into has no carried_in.
func checkCarriedShape(ledger obj) error {
	carried, err := ledgerdoc.Require(ledger, "carried_in", []string{ledgerdoc.KindList}, "the ledger", true)
	if err != nil {
		return err
	}
	for n, raw := range ledgerdoc.AsList(carried) {
		where := fmt.Sprintf("carried finding %d", n)
		finding, ok := raw.(obj)
		if !ok {
			return fmt.Errorf("%s is a %s, not an object", where, ledgerdoc.KindOf(raw))
		}
		if _, err := ledgerdoc.Require(finding, "fingerprint", []string{ledgerdoc.KindStr}, where, false); err != nil {
			return err
		}
		if _, err := ledgerdoc.Require(finding, "redesigned_chain", []string{ledgerdoc.KindStr}, where, true); err != nil {
			return err
		}
		tried, err := ledgerdoc.Require(finding, "tried", []string{ledgerdoc.KindList}, where, true)
		if err != nil {
			return err
		}
		for i, raw := range ledgerdoc.AsList(tried) {
			at := fmt.Sprintf("%s attempt %d", where, i)
			attempt, ok := raw.(obj)
			if !ok {
				return fmt.Errorf("%s is a %s, not an object", at, ledgerdoc.KindOf(raw))
			}
			if err := checkEntryCommits(attempt, at); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkAnswerShape fails unless the owner's answer n has every key the
// commands read.
func checkAnswerShape(n int, raw any) error {
	where := fmt.Sprintf("answer %d", n)
	answer, ok := raw.(obj)
	if !ok {
		return fmt.Errorf("%s is a %s, not an object", where, ledgerdoc.KindOf(raw))
	}
	for _, key := range []string{"question", "option", "by", "url", "at"} {
		if _, err := ledgerdoc.Require(answer, key, []string{ledgerdoc.KindStr}, where, false); err != nil {
			return err
		}
	}
	for _, key := range []string{"finding", "step", "how"} {
		if _, err := ledgerdoc.Require(answer, key, []string{ledgerdoc.KindStr}, where, true); err != nil {
			return err
		}
	}
	_, err := ledgerdoc.Require(answer, "passes", []string{ledgerdoc.KindInt}, where, false)
	return err
}

// checkQuestionShape fails unless question n has every key the commands read.
func checkQuestionShape(n int, raw any) error {
	where := fmt.Sprintf("question %d", n)
	question, ok := raw.(obj)
	if !ok {
		return fmt.Errorf("%s is a %s, not an object", where, ledgerdoc.KindOf(raw))
	}
	for _, f := range []struct {
		key, kind string
		optional  bool
	}{
		{"id", ledgerdoc.KindStr, false},
		{"pass", ledgerdoc.KindInt, false},
		{"options", ledgerdoc.KindList, false},
		{"closed", ledgerdoc.KindBool, false},
		{"finding", ledgerdoc.KindStr, true},
		{"step", ledgerdoc.KindStr, true},
		{"bot", ledgerdoc.KindStr, true},
		{"thread", ledgerdoc.KindInt, true},
		{"relay_run", ledgerdoc.KindInt, true},
	} {
		if _, err := ledgerdoc.Require(question, f.key, []string{f.kind}, where, f.optional); err != nil {
			return err
		}
	}
	return checkQuestionMarkerFields(question, where)
}

// checkQuestionMarkerFields fails unless what question's marker is written from is
// as agtk writes it. A ledger is text others can write, and the App posts the
// marker: text that closes it could open another one in the App's name. A question
// about a step has no finding.
func checkQuestionMarkerFields(question obj, where string) error {
	if id := question["id"].(string); !questionID.MatchString(id) {
		return fmt.Errorf("%s 'id' is %s, not a question's id", where, ledgerdoc.Repr(id))
	}
	if fp, about := question["finding"].(string); about && !fingerprint.MatchString(fp) {
		return fmt.Errorf("%s 'finding' is %s, not a fingerprint", where, ledgerdoc.Repr(fp))
	}
	if err := ledgerdoc.RequireStrings(question, "options", where); err != nil {
		return err
	}
	for _, option := range ledgerdoc.AsStrings(question["options"]) {
		if !slices.Contains(answerOptions, option) {
			return fmt.Errorf("%s offers %s, which is no option", where, ledgerdoc.Repr(option))
		}
	}
	return nil
}

// checkRefusedAcceptanceShape fails unless refused acceptance n has every key
// the commands read.
func checkRefusedAcceptanceShape(n int, raw any) error {
	where := fmt.Sprintf("refused acceptance %d", n)
	refused, ok := raw.(obj)
	if !ok {
		return fmt.Errorf("%s is a %s, not an object", where, ledgerdoc.KindOf(raw))
	}
	for _, key := range []string{"fingerprint", "time"} {
		if _, err := ledgerdoc.Require(refused, key, []string{ledgerdoc.KindStr}, where, false); err != nil {
			return err
		}
	}
	if err := requireCommits(refused, where, false, "head"); err != nil {
		return err
	}
	_, err := ledgerdoc.Require(refused, "pass", []string{ledgerdoc.KindInt}, where, false)
	return err
}

// checkAcceptanceShape fails unless the owner's acceptance n has every key
// the commands read.
func checkAcceptanceShape(n int, raw any) error {
	where := fmt.Sprintf("acceptance %d", n)
	accepted, ok := raw.(obj)
	if !ok {
		return fmt.Errorf("%s is a %s, not an object", where, ledgerdoc.KindOf(raw))
	}
	for _, key := range []string{"fingerprint", "time"} {
		if _, err := ledgerdoc.Require(accepted, key, []string{ledgerdoc.KindStr}, where, false); err != nil {
			return err
		}
	}
	if err := requireCommits(accepted, where, false, "head"); err != nil {
		return err
	}
	// An acceptance recorded while no step was open names none.
	if _, err := ledgerdoc.Require(accepted, "step", []string{ledgerdoc.KindStr}, where, true); err != nil {
		return err
	}
	_, err := ledgerdoc.Require(accepted, "pass", []string{ledgerdoc.KindInt}, where, true)
	return err
}

// checkRaisedShape fails unless every raise the ledger records has its from,
// to and at, each raise starts at the cap the one before it reached, lifts it,
// and the last reaches the ledger's max. The first raise starts within 1..Cap,
// the caps begin accepts, and no raise reaches past RaiseCeiling; a ledger
// that records no raise has a max within 1..Cap. A ledger that records no
// raise has no raised key. Nothing authenticates the file, so these bounds are
// all the code can hold a hand-edited ledger to.
func checkRaisedShape(ledger obj) error {
	raised, err := ledgerdoc.Require(ledger, "raised", []string{ledgerdoc.KindList}, "the ledger", true)
	if err != nil {
		return err
	}
	if raised == nil || len(raised.([]any)) == 0 {
		if max := ledgerdoc.AsInt(ledger["max"]); max < 1 || max > Cap {
			return fmt.Errorf("the ledger 'max' is %d, outside 1..%d with no raise recorded", max, Cap)
		}
		return nil
	}
	var reached int64
	for n, raw := range raised.([]any) {
		where := fmt.Sprintf("raise %d", n)
		raise, ok := raw.(obj)
		if !ok {
			return fmt.Errorf("%s is a %s, not an object", where, ledgerdoc.KindOf(raw))
		}
		for _, f := range []struct{ key, kind string }{{"from", ledgerdoc.KindInt}, {"to", ledgerdoc.KindInt}, {"at", ledgerdoc.KindStr}} {
			if _, err := ledgerdoc.Require(raise, f.key, []string{f.kind}, where, false); err != nil {
				return err
			}
		}
		from, to := ledgerdoc.AsInt(raise["from"]), ledgerdoc.AsInt(raise["to"])
		if to <= from {
			return fmt.Errorf("%s lowers the cap from %d to %d", where, from, to)
		}
		if n > 0 && from != reached {
			return fmt.Errorf("%s starts from %d, not the %d the raise before it reached", where, from, reached)
		}
		if n == 0 && (from < 1 || from > Cap) {
			return fmt.Errorf("%s starts from %d, outside 1..%d", where, from, Cap)
		}
		if to > RaiseCeiling {
			return fmt.Errorf("%s reaches %d, above %d", where, to, RaiseCeiling)
		}
		reached = to
	}
	if reached != ledgerdoc.AsInt(ledger["max"]) {
		return fmt.Errorf("the ledger 'max' is %d, not the %d its last raise reached", ledgerdoc.AsInt(ledger["max"]), reached)
	}
	return nil
}

// checkOpenShape fails unless the open step has every key the commands read.
func checkOpenShape(open obj) error {
	step, err := ledgerdoc.Require(open, "step", []string{ledgerdoc.KindStr}, "the open step", false)
	if err != nil {
		return err
	}
	if !slices.Contains(Steps, step.(string)) {
		return fmt.Errorf("the open step is a %s", ledgerdoc.Repr(step))
	}
	if _, err := ledgerdoc.Require(open, "pass", []string{ledgerdoc.KindInt}, "the open step", false); err != nil {
		return err
	}
	if err := requireCommits(open, "the open step", false, "head"); err != nil {
		return err
	}
	if err := requireCommits(open, "the open step", true, "review_base"); err != nil {
		return err
	}
	if _, present := open["untracked"]; present {
		if err := ledgerdoc.RequireStrings(open, "untracked", "the open step"); err != nil {
			return err
		}
	}
	if err := checkRejectedShape(open); err != nil {
		return err
	}
	return checkReviewedShape(open, "the open step")
}

// checkRejectedShape fails unless the rejected reports the open step holds are
// at most MaxViolations, each with its head, time and errors, its locks are
// strings by name by fingerprint, and its findings objects by fingerprint. A
// step none of whose reports was rejected has none of these keys. The bound
// matters because reading a ledger's status can cost requests per rejected
// report, and a ledger is text others can write.
func checkRejectedShape(open obj) error {
	violations, err := ledgerdoc.Require(open, "violations", []string{ledgerdoc.KindList}, "the open step", true)
	if err != nil {
		return err
	}
	if count := len(ledgerdoc.AsList(violations)); count > MaxViolations {
		return fmt.Errorf("the open step 'violations' holds %d, more than %d", count, MaxViolations)
	}
	for n, raw := range ledgerdoc.AsList(violations) {
		where := fmt.Sprintf("violation %d", n)
		violation, ok := raw.(obj)
		if !ok {
			return fmt.Errorf("%s is a %s, not an object", where, ledgerdoc.KindOf(raw))
		}
		if _, err := ledgerdoc.Require(violation, "at", []string{ledgerdoc.KindStr}, where, false); err != nil {
			return err
		}
		if err := requireCommits(violation, where, false, "head"); err != nil {
			return err
		}
		if err := ledgerdoc.RequireStrings(violation, "errors", where); err != nil {
			return err
		}
	}
	if _, err := ledgerdoc.Require(open, "findings", []string{ledgerdoc.KindDict}, "the open step", true); err != nil {
		return err
	}
	locks, err := ledgerdoc.Require(open, "locks", []string{ledgerdoc.KindDict}, "the open step", true)
	if err != nil || locks == nil {
		return err
	}
	for fp, raw := range locks.(obj) {
		where := "the lock of " + ledgerdoc.Repr(fp)
		values, ok := raw.(obj)
		if !ok {
			return fmt.Errorf("%s is a %s, not an object", where, ledgerdoc.KindOf(raw))
		}
		for name := range values {
			if _, err := ledgerdoc.Require(values, name, []string{ledgerdoc.KindStr}, where, false); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkReviewedShape fails unless the review a step holds, when it holds one,
// has every key `loop run` writes, each of its type. A step that ran no review
// through `loop run` has no reviewed key.
func checkReviewedShape(step obj, where string) error {
	raw, err := ledgerdoc.Require(step, "reviewed", []string{ledgerdoc.KindDict}, where, true)
	if err != nil || raw == nil {
		return err
	}
	reviewed := raw.(obj)
	where += " review"
	if _, present := reviewed["fingerprints"]; present {
		if err := ledgerdoc.RequireStrings(reviewed, "fingerprints", where); err != nil {
			return err
		}
	}
	for _, f := range []struct {
		key   string
		kinds []string
	}{
		{"at", []string{ledgerdoc.KindStr}},
		{"available", []string{ledgerdoc.KindBool}},
		{"already_reviewed", []string{ledgerdoc.KindBool}},
		{"cost_usd", []string{ledgerdoc.KindInt, ledgerdoc.KindFloat}},
		{"scope", []string{ledgerdoc.KindStr}},
	} {
		if _, err := ledgerdoc.Require(reviewed, f.key, f.kinds, where, false); err != nil {
			return err
		}
	}
	if err := requireCommits(reviewed, where, false, "head"); err != nil {
		return err
	}
	// A local review records no docs_base, and a review of a change that is not
	// stacked no rules_base.
	if err := requireCommits(reviewed, where, true, "docs_base", "rules_base"); err != nil {
		return err
	}
	// A review none of whose findings lands on an earlier fix has no lands_on.
	lands, err := ledgerdoc.Require(reviewed, "lands_on", []string{ledgerdoc.KindDict}, where, true)
	if err != nil || lands == nil {
		return err
	}
	if count := len(lands.(obj)); count > maxEntries {
		return fmt.Errorf("%s 'lands_on' holds %d, more than %d", where, count, maxEntries)
	}
	for fp := range lands.(obj) {
		if err := checkLandingShape(lands.(obj), fp, where); err != nil {
			return err
		}
	}
	return nil
}

// checkLandingShape fails unless the fix container's key says a finding lands
// on, when it says one, names its commit and the fingerprints it fixed.
func checkLandingShape(container obj, key, where string) error {
	raw, err := ledgerdoc.Require(container, key, []string{ledgerdoc.KindDict}, where, true)
	if err != nil || raw == nil {
		return err
	}
	where += " " + ledgerdoc.Repr(key)
	if err := requireCommits(raw.(obj), where, false, "commit"); err != nil {
		return err
	}
	return ledgerdoc.RequireStrings(raw.(obj), "fingerprints", where)
}

// checkStepShape fails unless recorded step n has every key the commands
// read.
func checkStepShape(n int, raw any) error {
	where := fmt.Sprintf("step %d", n)
	step, ok := raw.(obj)
	if !ok {
		return fmt.Errorf("%s is a %s, not an object", where, ledgerdoc.KindOf(raw))
	}
	name, err := ledgerdoc.Require(step, "step", []string{ledgerdoc.KindStr}, where, false)
	if err != nil {
		return err
	}
	if !slices.Contains(Steps, name.(string)) {
		return fmt.Errorf("%s is a %s", where, ledgerdoc.Repr(name))
	}
	if _, err := ledgerdoc.Require(step, "pass", []string{ledgerdoc.KindInt}, where, false); err != nil {
		return err
	}
	if err := requireCommits(step, where, false, "head_before", "head_after"); err != nil {
		return err
	}
	for _, key := range []string{"commits", "unfixed"} {
		if err := ledgerdoc.RequireStrings(step, key, where); err != nil {
			return err
		}
	}
	for i, sha := range ledgerdoc.AsStrings(step["commits"]) {
		if err := requireCommits(obj{"commit": sha}, fmt.Sprintf("%s landed commit %d", where, i), false, "commit"); err != nil {
			return err
		}
	}
	// A step whose every commit is a finding's fix has no other_commits.
	others, err := ledgerdoc.Require(step, "other_commits", []string{ledgerdoc.KindList}, where, true)
	if err != nil {
		return err
	}
	for i, raw := range ledgerdoc.AsList(others) {
		at := fmt.Sprintf("%s other commit %d", where, i)
		other, ok := raw.(obj)
		if !ok {
			return fmt.Errorf("%s is a %s, not an object", at, ledgerdoc.KindOf(raw))
		}
		if err := requireCommits(other, at, false, "commit"); err != nil {
			return err
		}
		if _, err := ledgerdoc.Require(other, "reason", []string{ledgerdoc.KindStr}, at, false); err != nil {
			return err
		}
	}
	return checkReviewedShape(step, where)
}

// checkEntryShape fails unless ledger entry n has every key the commands
// read.
func checkEntryShape(n int, raw any) error {
	where := fmt.Sprintf("entry %d", n)
	entry, ok := raw.(obj)
	if !ok {
		return fmt.Errorf("%s is a %s, not an object", where, ledgerdoc.KindOf(raw))
	}
	for _, f := range []struct {
		key      string
		kinds    []string
		optional bool
	}{
		{"fingerprint", []string{ledgerdoc.KindStr}, false},
		{"outcome", []string{ledgerdoc.KindStr}, false},
		{"dismissal_check", []string{ledgerdoc.KindStr, ledgerdoc.KindNone}, false},
		{"path", []string{ledgerdoc.KindStr, ledgerdoc.KindNone}, true},
		{"redesign", []string{ledgerdoc.KindBool}, true},
		{"redesigned_chain", []string{ledgerdoc.KindStr}, true},
		{"owner_answer", []string{ledgerdoc.KindDict}, true},
		{"same_as", []string{ledgerdoc.KindStr}, true},
		// An entry of a ledger written without its finding's own words has none.
		{"finding", []string{ledgerdoc.KindDict}, true},
	} {
		if _, err := ledgerdoc.Require(entry, f.key, f.kinds, where, f.optional); err != nil {
			return err
		}
	}
	// An entry that says nothing of how unlikely its scenario is has no needs.
	needs, err := ledgerdoc.Require(entry, "needs", []string{ledgerdoc.KindList, ledgerdoc.KindNone}, where, true)
	if err != nil {
		return err
	}
	for i, raw := range ledgerdoc.AsList(needs) {
		at := fmt.Sprintf("%s need %d", where, i)
		need, ok := raw.(obj)
		if !ok {
			return fmt.Errorf("%s is a %s, not an object", at, ledgerdoc.KindOf(raw))
		}
		for _, key := range []string{"condition", "line"} {
			if _, err := ledgerdoc.Require(need, key, []string{ledgerdoc.KindStr}, at, false); err != nil {
				return err
			}
		}
	}
	return checkEntryCommits(entry, where)
}

// checkAskedFingerprint fails unless entry n, when the pr phase can ask its owner
// about it, has a fingerprint as a review writes it: the question's marker carries
// it. The other entries' fingerprints reach no marker.
func checkAskedFingerprint(ledger obj, n int, entry obj) error {
	outcome, fp := entry["outcome"].(string), entry["fingerprint"].(string)
	if ledger["phase"] != "pr" || !slices.Contains([]string{"asked", "unfixed", "left"}, outcome) || fingerprint.MatchString(fp) {
		return nil
	}
	return fmt.Errorf("entry %d 'fingerprint' is %s, not a fingerprint", n, ledgerdoc.Repr(fp))
}

// checkEntryCommits fails unless every commit entry names is one: the fix of
// it, the fix it lands on and the head its owner accepted it at.
func checkEntryCommits(entry obj, where string) error {
	if err := requireCommits(entry, where, true, "commit"); err != nil {
		return err
	}
	accepted, err := ledgerdoc.Require(entry, "acceptance", []string{ledgerdoc.KindDict, ledgerdoc.KindNone}, where, true)
	if err != nil {
		return err
	}
	if accepted, ok := accepted.(obj); ok {
		if err := requireCommits(accepted, where+" acceptance", false, "head"); err != nil {
			return err
		}
	}
	return checkLandingShape(entry, "lands_on", where)
}
