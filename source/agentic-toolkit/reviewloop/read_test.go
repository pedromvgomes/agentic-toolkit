package reviewloop

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"go.pedromvgomes.dev/agentic-toolkit/ledgerdoc"
)

// commitAt is the full id of the nth commit of a made-up history.
func commitAt(n int) string { return strings.Repeat(string(rune('a'+n)), 40) }

var errUnreachable = errors.New("the history cannot be reached")

// asked is a History of the commits of line, oldest first, whose pull requests are
// at the heads pulls gives. It fails the question named fails, from the nth time it
// is asked when after is n, and counts what it was asked.
type asked struct {
	line  []string
	pulls map[int]string
	fails string
	after int
	count map[string]int
}

func (h *asked) ask(question string) error {
	if h.count == nil {
		h.count = map[string]int{}
	}
	h.count[question]++
	if question == h.fails && h.count[question] > h.after {
		return errUnreachable
	}
	return nil
}

func (h *asked) Head() (string, error) { return h.line[len(h.line)-1], h.ask("Head") }

func (h *asked) IsAncestor(a, b string) (bool, error) {
	from, to := slices.Index(h.line, a), slices.Index(h.line, b)
	return from >= 0 && from <= to, h.ask("IsAncestor")
}

func (h *asked) CommitsBetween(before, after string) ([]string, error) {
	return h.line[slices.Index(h.line, before)+1 : slices.Index(h.line, after)+1], h.ask("CommitsBetween")
}

func (h *asked) ResolveCommit(ref string) (string, error) {
	if !slices.Contains(h.line, ref) {
		ref = ""
	}
	return ref, h.ask("ResolveCommit")
}

func (h *asked) PullRequestHead(number int) (string, error) {
	return h.pulls[number], h.ask("PullRequestHead")
}

// passedAt is a ledger whose one pass was recorded at head, with the changes edit
// makes to it, as it is kept.
func passedAt(t *testing.T, head string, edit func(l obj)) []byte {
	t.Helper()
	l := validLedger()
	l["open"] = nil
	l["steps"] = []any{obj{"step": "pass", "pass": 1, "head_before": head, "head_after": head, "commits": []any{}, "unfixed": []any{}}}
	if edit != nil {
		edit(l)
	}
	data, err := Encode(l)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// openAt leaves a pass open at head, and no step recorded when first is true.
func openAt(head string, first bool, more obj) func(l obj) {
	return func(l obj) {
		open := obj{"step": "pass", "pass": 2, "head": head, "review_base": nil}
		for k, v := range more {
			open[k] = v
		}
		l["open"] = open
		if first {
			l["steps"] = []any{}
		}
	}
}

// A phase is clean only when its ledger was read and the head its last pass
// reviewed is the branch's head. Any other answer names what is left.
func TestAPhaseIsCleanOnlyAtTheHeadItsLedgerReviewed(t *testing.T) {
	one, two := commitAt(0), commitAt(1)
	for _, c := range []struct {
		name       string
		data       []byte
		line       []string
		next, lost string
	}{
		{"no ledger", nil, []string{one}, "review", ""},
		{"an empty ledger", []byte{}, []string{one}, "review", "unreadable: EOF"},
		{"what is no ledger", []byte(`{"version": 1}`), []string{one}, "review", "unreadable: the ledger has no 'phase'"},
		{"a ledger of another history", passedAt(t, one, nil), []string{two}, "review",
			"its last recorded head " + one[:12] + " is not in this branch's history"},
		{"an unreviewed commit", passedAt(t, one, nil), []string{one, two}, "review", ""},
		{"the reviewed head", passedAt(t, one, nil), []string{one}, "clean", ""},
	} {
		l, lost, err := Read(c.data, &asked{line: c.line})
		if err != nil || lost != c.lost {
			t.Errorf("%s: lost %q, %v; want %q", c.name, lost, err, c.lost)
		}
		out := NoLedger(lost)
		if l != nil {
			if out, err = l.Status(); err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
		}
		if out["next"] != c.next {
			t.Errorf("%s: the phase is %v, want %s", c.name, out["next"], c.next)
		}
	}
}

// Only a capped phase names its unreviewed commits, so below the cap they are not
// asked for: a history may be unable to list them.
func TestAPhaseBelowItsCapReviewsAMovedHeadWithoutListingItsCommits(t *testing.T) {
	one, two := commitAt(0), commitAt(1)
	h := &asked{line: []string{one, two}}
	l, _, err := Read(passedAt(t, one, nil), h)
	if err != nil {
		t.Fatal(err)
	}
	out, err := l.Status()
	if err != nil {
		t.Fatal(err)
	}
	if out["next"] != "review" || h.count["CommitsBetween"] != 0 {
		t.Errorf("the phase is %v, and the commits were asked for %d times", out["next"], h.count["CommitsBetween"])
	}
}

// A history that cannot answer is an error wherever it is asked. Taken for an
// answer, each of these would have the phase lost, rejected or reviewed anew.
func TestAQuestionTheHistoryCannotAnswerIsAnErrorAndNoState(t *testing.T) {
	one, two, gone := commitAt(0), commitAt(1), commitAt(2)
	rejected := func(head string) obj {
		return obj{"violations": []any{obj{"at": "t", "head": head, "errors": []any{"wrong"}}}}
	}
	stop := func(l obj) {
		l["answers"] = []any{obj{"question": "q", "option": AnswerStop, "by": "o", "at": "t", "passes": 1, "url": "https://x/pull/7#r1"}}
	}
	for _, c := range []struct {
		name, fails string
		data        []byte
	}{
		{"the head", "Head", passedAt(t, one, nil)},
		{"the recorded head", "IsAncestor", passedAt(t, one, nil)},
		{"a first pass's start", "IsAncestor", passedAt(t, one, openAt(one, true, nil))},
		{"an open step's start", "IsAncestor", passedAt(t, one, openAt(gone, false, obj{OpenedByKey: OpenedByRun, "review_base": one}))},
		{"an unreliable step's start", "IsAncestor", passedAt(t, one, func(l obj) {
			openAt(one, true, nil)(l)
			l["unreliable"] = "why"
		})},
		{"a rejected report's head", "ResolveCommit", passedAt(t, one, openAt(one, false, rejected(one)))},
		{"a rejected report's history", "IsAncestor", passedAt(t, one, openAt(one, false, rejected(one)))},
		{"an open step's head", "Head", passedAt(t, one, openAt(one, false, nil))},
		{"a rejected step's head", "Head", passedAt(t, one, openAt(one, false, rejected(one)))},
		{"a commit that left", "ResolveCommit", passedAt(t, one, openAt(gone, false, rejected(gone)))},
		{"the unreviewed commits", "CommitsBetween", passedAt(t, one, func(l obj) { l["max"] = 1 })},
		{"the stopped pull request", "PullRequestHead", passedAt(t, gone, stop)},
	} {
		decide := func(h *asked) (obj, string, error) {
			l, lost, err := Read(c.data, h)
			if l == nil {
				return nil, lost, err
			}
			out, err := l.Status()
			return out, lost, err
		}
		h := &asked{line: []string{one, two}}
		if _, _, err := decide(h); err != nil {
			t.Fatalf("%s: a history that answers gave %v", c.name, err)
		}
		if h.count[c.fails] == 0 {
			t.Fatalf("%s: %s is never asked", c.name, c.fails)
		}
		for after := range h.count[c.fails] {
			out, lost, err := decide(&asked{line: []string{one, two}, fails: c.fails, after: after})
			if !errors.Is(err, errUnreachable) || out != nil || lost != "" {
				t.Errorf("%s: with %s failing after %d, the phase is %v, lost %q, %v", c.name, c.fails, after, out, lost, err)
			}
		}
	}
}

// Trying a rejected step again asks where it began, and changes nothing when that
// cannot be answered.
func TestMoreLeavesTheLedgerAsItWasWhenTheHistoryCannotAnswer(t *testing.T) {
	one := commitAt(0)
	for _, fails := range []string{"Head", "IsAncestor"} {
		doc, err := Parse(passedAt(t, one, func(l obj) {
			openAt(one, false, obj{"violations": []any{}})(l)
			l["unreliable"] = "why"
		}))
		if err != nil {
			t.Fatal(err)
		}
		before, _ := ledgerdoc.Dumps(doc)
		err = New(doc, &asked{line: []string{one}, fails: fails}).ApplyAnswer(Answer{Question: "q", Option: AnswerMore, Step: "pass"})
		if after, _ := ledgerdoc.Dumps(doc); !errors.Is(err, errUnreachable) || string(after) != string(before) {
			t.Errorf("with %s failing, more gave %v and left\n%s\nwant\n%s", fails, err, after, before)
		}
	}
}

// A stop outlives a rewrite only on the pull request its URL names, and only digits
// are a number: the URL is the ledger's, and the number goes into a path.
func TestAStopStandsOnlyOnThePullRequestItsURLNumbers(t *testing.T) {
	gone, head := commitAt(2), commitAt(0)
	for url, number := range map[string]int{
		"https://github.com/o/r/pull/7#discussion_r1": 7,
		"https://github.com/o/r/pull/7":               7,
		"https://github.com/o/r/pull/8#discussion_r1": 0,
		"https://github.com/o/r/issues/7":             0,
		"https://x/pull/#r1":                          0,
		"https://x/pull/+7#r1":                        0,
		"https://x/pull/-7#r1":                        0,
		"https://x/pull/7/../../other#r1":             0,
		"https://x/pull/7?x=1#r1":                     0,
		"https://x/pull/ 7#r1":                        0,
		"https://x/pull/0x7#r1":                       0,
		"https://x/pull/7_0#r1":                       0,
		"https://x/pull/٧#r1":                         0,
		"https://x/pull/99999999999999999999#r1":      0,
	} {
		h := &asked{line: []string{head}, pulls: map[int]string{7: head, 8: gone}}
		l, lost, err := Read(passedAt(t, gone, func(l obj) {
			l["answers"] = []any{obj{"question": "q", "option": AnswerStop, "by": "o", "at": "t", "passes": 1, "url": url}}
		}), h)
		if err != nil {
			t.Fatalf("%s: %v", url, err)
		}
		if stands := l != nil && lost == ""; stands != (number == 7) {
			t.Errorf("%s: the stop stands: %v, lost %q", url, stands, lost)
		}
		if asksOne := strings.Contains(url, "/8#") || number == 7; (h.count["PullRequestHead"] > 0) != asksOne {
			t.Errorf("%s: a pull request was asked about %d times", url, h.count["PullRequestHead"])
		}
	}
}

// What the owner accepted is listed with the commit whose code it describes. What
// changed since takes a diff, which is the caller's.
func TestAcceptedFindingsNameTheirCommitAndNoChange(t *testing.T) {
	one := commitAt(0)
	l, _, err := Read(passedAt(t, one, func(l obj) {
		l["entries"] = []any{obj{"pass": 1, "fingerprint": "fp", "outcome": "accepted", "dismissal_check": nil, "severity": "RED", "decision": "accept",
			"finding": obj{"path": "a.go", "issue": "x"}}}
	}), &asked{line: []string{one}})
	if err != nil {
		t.Fatal(err)
	}
	out, err := l.Status()
	if err != nil {
		t.Fatal(err)
	}
	got, _ := ledgerdoc.Dumps(out["accepted_findings"])
	want, _ := ledgerdoc.Dumps([]any{obj{"path": "a.go", "issue": "x", "accepted_head": one, "stands": true}})
	if string(got) != string(want) {
		t.Errorf("the accepted findings are\n%s\nwant\n%s", got, want)
	}
}

// With no step recorded, the open step's start stands for the history. A start that left
// it loses the ledger, unless the step holds a rejected report or what one locked, which
// only its owner drops.
func TestALedgerOfAnUnrecordedFirstStepIsLostWithItsStart(t *testing.T) {
	one, gone := commitAt(0), commitAt(2)
	left := "its open step began at " + gone[:12] + ", which is not in this branch's history"
	for _, c := range []struct {
		name string
		data []byte
		lost string
	}{
		{"a start in the history", passedAt(t, one, openAt(one, true, nil)), ""},
		{"a start that left", passedAt(t, one, openAt(gone, true, nil)), left},
		{"a start that left, with a rejected report", passedAt(t, one, openAt(gone, true, obj{
			"violations": []any{obj{"at": "t", "head": gone, "errors": []any{"wrong"}}}})), ""},
		{"a start that left, with a lock", passedAt(t, one, openAt(gone, true, obj{"locks": obj{"fp": obj{LockFinding: LockSet}}})), ""},
		{"no step at all", passedAt(t, one, func(l obj) { l["steps"] = []any{} }), ""},
		{"a start that left after a recorded pass", passedAt(t, one, openAt(gone, false, nil)), ""},
	} {
		l, lost, err := Read(c.data, &asked{line: []string{one}})
		if err != nil || lost != c.lost || (l == nil) != (c.lost != "") {
			t.Errorf("%s: lost %q, %v; want %q", c.name, lost, err, c.lost)
		}
	}
}

// A step marked unreliable is open again from its start, and loses the mark that lets
// `loop run` restart it past the commits made since. One whose start left the history
// stays unreliable.
func TestAnUnreliableStepIsReopenedOnlyFromAStartInTheHistory(t *testing.T) {
	one, gone := commitAt(0), commitAt(2)
	for start, reopened := range map[string]bool{one: true, gone: false} {
		l, _, err := Read(passedAt(t, one, func(l obj) {
			openAt(start, false, obj{OpenedByKey: OpenedByRun})(l)
			l["unreliable"] = "why"
		}), &asked{line: []string{one}})
		if err != nil {
			t.Fatal(err)
		}
		_, byRun := l.Doc()["open"].(obj)[OpenedByKey]
		if marked := l.Doc()["unreliable"] != nil; marked == reopened || byRun == reopened {
			t.Errorf("a step begun at %.1s: marked %v, opened by run %v; want it reopened: %v", start, marked, byRun, reopened)
		}
	}
}

// A step whose start left the history goes on only when `loop run` restarts it: a pass
// it opened, holding no review and no lock, whose review starts in the history.
func TestAStepWhoseStartLeftIsRejectedUnlessRunRestartsIt(t *testing.T) {
	one, gone := commitAt(0), commitAt(2)
	for _, c := range []struct {
		name, start string
		change      obj
		next        string
	}{
		{"a start in the history", one, obj{OpenedByKey: nil}, "open"},
		{"a pass run restarts", gone, nil, "open"},
		{"a pass begin opened", gone, obj{OpenedByKey: nil}, "rejected"},
		{"a pass that holds a review", gone, obj{"reviewed": obj{}}, "rejected"},
		{"a pass that holds a lock", gone, obj{"locks": obj{"fp": obj{LockFinding: LockSet}}}, "rejected"},
		{"a pass with no review base", gone, obj{"review_base": nil}, "rejected"},
		{"a pass whose review base left", gone, obj{"review_base": gone}, "rejected"},
	} {
		open := obj{"step": "pass", "pass": int64(2), "head": c.start, OpenedByKey: OpenedByRun, "review_base": one}
		for k, v := range c.change {
			open[k] = v
		}
		st, err := New(obj{"max": int64(5), "open": open}, &asked{line: []string{one}}).State()
		if err != nil || st["next"] != c.next {
			t.Errorf("%s: the phase is %v, %v; want %s", c.name, st, err, c.next)
		}
	}
}

// reset is a history whose branch went back to head, and that still holds the later
// commits of its line.
type reset struct {
	*asked
	head string
}

func (h reset) Head() (string, error) { return h.head, nil }

// A rejected report covers the commits from the step's start to its head. Those outside
// the branch are missing, and a report of another history covers none.
func TestTheCommitsARejectedReportCoveredAreMissingOnceTheyLeave(t *testing.T) {
	one, two, three, gone := commitAt(0), commitAt(1), commitAt(2), commitAt(3)
	for _, c := range []struct {
		name, start, report string
		next                string
		missing             []string
	}{
		{"a report at the head", one, two, "open", nil},
		{"a report of a commit taken off the branch", one, three, "rejected", []string{three}},
		{"a report of a commit nobody holds", one, gone, "rejected", []string{gone}},
		{"a report at a commit before the start", two, one, "open", nil},
	} {
		h := reset{&asked{line: []string{one, two, three}}, two}
		open := obj{"step": "pass", "pass": int64(1), "head": c.start,
			"violations": []any{obj{"head": c.report, "errors": []any{"wrong"}}}}
		st, err := New(obj{"max": int64(5), "open": open}, h).State()
		if missing := ledgerdoc.AsStrings(st["missing"]); err != nil || st["next"] != c.next || !slices.Equal(missing, c.missing) {
			t.Errorf("%s: the phase is %v, %v; want %s, missing %v", c.name, st, err, c.next, c.missing)
		}
	}
}

// Only a dismissal or deferral nobody judged awaits the Dismissal check: neither the
// check's own verdict nor an owner's answer is judged again.
func TestOnlyADismissalNobodyJudgedAwaitsTheCheck(t *testing.T) {
	for _, c := range []struct {
		name  string
		entry obj
		want  bool
	}{
		{"a dismissal", obj{"outcome": "dismissed"}, true},
		{"a deferral", obj{"outcome": "deferred"}, true},
		{"a fix", obj{"outcome": "fixed"}, false},
		{"a dismissal the check judged", obj{"outcome": "dismissed", "dismissal_check": "upheld"}, false},
		{"a deferral the owner chose", obj{"outcome": "deferred", "owner_answer": "q"}, false},
	} {
		if got := Awaits(c.entry); got != c.want {
			t.Errorf("%s: Awaits = %v, want %v", c.name, got, c.want)
		}
	}
}

// A ledger that holds only what the local phase left open is unbegun, and any step or
// raise of its own begins it.
func TestAPhaseIsUnbegunWhileItHoldsOnlyWhatWasCarriedIn(t *testing.T) {
	for _, c := range []struct {
		name   string
		change obj
		want   bool
	}{
		{"findings carried in", nil, true},
		{"nothing carried in", obj{"carried_in": nil}, false},
		{"an open step", obj{"open": obj{"step": "pass"}}, false},
		{"a recorded step", obj{"steps": []any{obj{"step": "pass"}}}, false},
		{"a raised cap", obj{"raised": []any{obj{"from": int64(5), "to": int64(6)}}}, false},
	} {
		doc := obj{"carried_in": []any{obj{"fingerprint": "fp"}}, "open": nil, "steps": []any{}}
		for k, v := range c.change {
			doc[k] = v
		}
		if got := New(doc, nil).Unbegun(); got != c.want {
			t.Errorf("%s: Unbegun = %v, want %v", c.name, got, c.want)
		}
	}
}

// Status names accepted and carried findings only when there are some: a reader takes the
// field's presence for one.
func TestStatusNamesCarriedAndAcceptedFindingsOnlyWhenItHoldsSome(t *testing.T) {
	one := commitAt(0)
	status := func(edit func(l obj)) obj {
		l, _, err := Read(passedAt(t, one, edit), &asked{line: []string{one}})
		if err != nil {
			t.Fatal(err)
		}
		out, err := l.Status()
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	none := status(nil)
	for _, key := range []string{"accepted_findings", "carried_in"} {
		if v, ok := none[key]; ok {
			t.Errorf("a phase with none has %s %v", key, v)
		}
	}
	carried := status(func(l obj) { l["carried_in"] = []any{obj{"fingerprint": "fp"}} })
	if got := ledgerdoc.AsList(carried["carried_in"]); len(got) != 1 {
		t.Errorf("the carried findings are %v, want the one carried in", carried["carried_in"])
	}
}

// The commits that left are listed from the history, and one that cannot list them
// rejects no step for it.
func TestCommitsThatLeftAndCannotBeListedAreAnError(t *testing.T) {
	one, two, three := commitAt(0), commitAt(1), commitAt(2)
	h := reset{&asked{line: []string{one, two, three}, fails: "CommitsBetween"}, two}
	open := obj{"step": "pass", "pass": int64(1), "head": one, "violations": []any{obj{"head": three, "errors": []any{"wrong"}}}}
	if st, err := New(obj{"max": int64(5), "open": open}, h).State(); !errors.Is(err, errUnreachable) || st != nil {
		t.Errorf("the phase is %v, %v; want an error", st, err)
	}
}

// A phase not begun says so, since its cap is still to be set.
func TestStatusSaysThatAPhaseIsUnbegun(t *testing.T) {
	for begun, want := range map[bool]any{false: "unbegun", true: nil} {
		doc := obj{"max": int64(5), "carried_in": []any{obj{"fingerprint": "fp"}}}
		if begun {
			doc["steps"] = []any{step("pass", 1, "h", "h")}
		}
		out, err := New(doc, &asked{line: []string{"h"}}).Status()
		if err != nil || out["ledger_state"] != want {
			t.Errorf("a phase begun %v is %v, %v; want %v", begun, out["ledger_state"], err, want)
		}
	}
}
