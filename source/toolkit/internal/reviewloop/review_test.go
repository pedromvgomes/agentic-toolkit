package reviewloop

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
)

// openReview opens or continues the local phase's pass for a review, with
// ready run before anything is written.
func (r *repo) openReview(ready func(branch, head string) error) (Pass, result) {
	r.t.Helper()
	var p Pass
	res := r.run(func(o Options) (int, error) {
		var code int
		var err error
		p, code, err = OpenReview(o, "local", ready)
		return code, err
	})
	return p, res
}

// mustOpenReview opens or continues the local phase's pass and fails the test
// unless it did, silently.
func (r *repo) mustOpenReview() Pass {
	r.t.Helper()
	p, res := r.openReview(nil)
	if res.code != 0 || res.stdout != "" || res.stderr != "" {
		r.t.Fatalf("the review's pass did not open (exit %d):\n%s%s", res.code, res.stdout, res.stderr)
	}
	return p
}

func (r *repo) recordReview(p Pass, rv Reviewed) result {
	r.t.Helper()
	return r.run(func(o Options) (int, error) { return RecordReview(o, "local", p, rv) })
}

// recordPass records the open pass as a step that landed commits and left
// nothing standing, with originBase as the phase's origin base.
func (r *repo) recordPass(commits []string, originBase string) {
	r.t.Helper()
	ledger, lost, err := Load(r.dir, "local")
	if err != nil || ledger == nil {
		r.t.Fatalf("the ledger did not load: %v %q", err, lost)
	}
	defer ledger.Release()
	ledger.AppendPass(Step{HeadAfter: r.head(), Commits: commits}, nil, originBase)
	ledger.ClearOpen()
	if err := ledger.Save(); err != nil {
		r.t.Fatal(err)
	}
}

// A phase with no ledger is due its first review: the pass opens with the
// default cap and no review base, so the review reads the whole branch, and
// nothing is printed on stdout.
func TestOpenReviewOpensTheFirstPassOfAPhaseWithNoLedger(t *testing.T) {
	r := newRepo(t)
	var readyFor, readyAt string
	p, res := r.openReview(func(branch, head string) error { readyFor, readyAt = branch, head; return nil })
	if res.code != 0 || res.stdout != "" || res.stderr != "" {
		t.Fatalf("the first review's pass did not open (exit %d):\n%s%s", res.code, res.stdout, res.stderr)
	}
	want := Pass{Branch: "feat", Number: 1, Max: DefaultMax, Head: r.head(), Opened: true}
	if p != want {
		t.Errorf("the first pass is %+v, want %+v", p, want)
	}
	if readyFor != "feat" {
		t.Errorf("ready was handed %q, want the ledger's branch", readyFor)
	}
	if readyAt != r.head() {
		t.Errorf("ready was handed head %q, want HEAD %s", readyAt, r.head())
	}
	wantFields(t, "status", r.status(), map[string]any{"next": "open", "step": "pass", "max": float64(DefaultMax), "passes": 0.0})
}

// A pass opened for a review that reached no verdict holds no review, so the
// next review continues it: the same pass, with nothing written and nothing of
// the cap spent.
func TestOpenReviewContinuesAnOpenPassThatHoldsNoReview(t *testing.T) {
	r := newRepo(t)
	first := r.mustOpenReview()
	before, err := os.ReadFile(r.ledgerFile())
	if err != nil {
		t.Fatal(err)
	}
	var readyAt string
	again, res := r.openReview(func(_, head string) error { readyAt = head; return nil })
	if res.code != 0 || res.stdout != "" || res.stderr != "" {
		t.Fatalf("the pass was not continued (exit %d):\n%s%s", res.code, res.stdout, res.stderr)
	}
	first.Opened = false
	if again != first {
		t.Errorf("the continued pass is %+v, want %+v", again, first)
	}
	if readyAt != first.Head {
		t.Errorf("ready was handed head %q, want the commit the pass began at, %s", readyAt, first.Head)
	}
	after, err := os.ReadFile(r.ledgerFile())
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Errorf("continuing the pass changed the ledger:\n%s\nwant:\n%s", after, before)
	}
}

// A review recorded in its pass says which head it read, what it reached and
// what it cost; status shows it, and the pass takes no second review.
func TestRecordReviewKeepsTheReviewInItsPass(t *testing.T) {
	r := newRepo(t)
	p := r.mustOpenReview()
	if res := r.recordReview(p, Reviewed{Head: p.Head, Available: true, CostUSD: 0.25, Scope: "whole"}); res.code != 0 || res.stderr != "" {
		t.Fatalf("the review was not recorded (exit %d):\n%s", res.code, res.stderr)
	}
	reviewed, _ := r.ledger()["open"].(map[string]any)["reviewed"].(map[string]any)
	wantFields(t, "the recorded review", reviewed, map[string]any{"head": p.Head, "available": true,
		"already_reviewed": false, "cost_usd": 0.25, "scope": "whole"})
	if at, _ := reviewed["at"].(string); at == "" {
		t.Errorf("the recorded review says not when it was recorded: %v", reviewed)
	}
	if got, _ := r.status()["reviewed"].(map[string]any); got["head"] != p.Head {
		t.Errorf("status does not show the open pass's review: %v", r.status())
	}
	const held = "refused: this pass already holds its review; triage it and record it with `agtk code-review triage record`\n"
	_, res := r.openReview(nil)
	wantFailure(t, "a second review in the pass", res, held)
	wantFailure(t, "a second record in the pass", r.recordReview(p, Reviewed{Head: p.Head, Available: true}), held)
}

// A review is recorded into the ledger as it is when the review ends, so a
// raise of the cap made while it ran is kept.
func TestRecordReviewKeepsARaiseMadeWhileTheReviewRan(t *testing.T) {
	r := newRepo(t)
	p := r.mustOpenReview()
	if res := r.raise(DefaultMax + 2); res.code != 0 {
		t.Fatalf("the raise exited %d:\n%s", res.code, res.stderr)
	}
	if res := r.recordReview(p, Reviewed{Head: p.Head, AlreadyReviewed: true}); res.code != 0 {
		t.Fatalf("the review was not recorded (exit %d):\n%s", res.code, res.stderr)
	}
	ledger := r.ledger()
	if ledger["max"] != float64(DefaultMax+2) {
		t.Errorf("recording the review lost the raise: max is %v", ledger["max"])
	}
	if reviewed, ok := ledger["open"].(map[string]any)["reviewed"].(map[string]any); !ok || reviewed["already_reviewed"] != true {
		t.Errorf("the review was not recorded beside the raise: %v", ledger["open"])
	}
}

// A review whose pass is no longer the one open is refused, and nothing is
// recorded.
func TestRecordReviewRefusesAPassNoLongerOpen(t *testing.T) {
	r := newRepo(t)
	wantFailure(t, "a record with no ledger", r.recordReview(Pass{Number: 1}, Reviewed{}),
		"refused: no ledger to record the review into (absent); nothing was recorded\n")
	p := r.mustOpenReview()
	r.recordPass(nil, "")
	wantFailure(t, "a record after the pass was recorded", r.recordReview(p, Reviewed{Head: p.Head, Available: true}),
		"refused: pass 1 is no longer open; nothing was recorded\n")
}

// The review a pass held is kept with the pass when the pass is recorded.
func TestARecordedPassKeepsItsReview(t *testing.T) {
	r := newRepo(t)
	p := r.mustOpenReview()
	if res := r.recordReview(p, Reviewed{Head: p.Head, Available: true, CostUSD: 1.5}); res.code != 0 {
		t.Fatalf("the review was not recorded (exit %d):\n%s", res.code, res.stderr)
	}
	r.recordPass(nil, "")
	steps, _ := r.ledger()["steps"].([]any)
	if len(steps) != 1 {
		t.Fatalf("the ledger holds %d steps, want 1", len(steps))
	}
	reviewed, _ := steps[0].(map[string]any)["reviewed"].(map[string]any)
	wantFields(t, "the recorded pass's review", reviewed, map[string]any{"head": p.Head, "cost_usd": 1.5})
	if _, ok := r.status()["reviewed"]; ok {
		t.Error("status shows a review with no pass open")
	}
}

// A pass after the first reviews from the pass before it to where it began,
// and is judged against the origin base the first pass recorded.
func TestOpenReviewGivesALaterPassItsRangeAndOriginBase(t *testing.T) {
	r := newRepo(t)
	origin := r.head()
	first := r.mustOpenReview()
	fix := r.commit("a.go", 1)
	r.recordPass([]string{fix}, origin)
	p := r.mustOpenReview()
	want := Pass{Branch: "feat", Number: 2, Max: DefaultMax, Head: fix, ReviewBase: first.Head, OriginBase: origin, Opened: true}
	if p != want {
		t.Errorf("the second pass is %+v, want %+v", p, want)
	}
}

// A review runs only in a pass: a phase whose next step is anything else is
// refused, naming that step, and the ledger is left as it was.
func TestOpenReviewRefusesAPhaseThatIsNotDueAReview(t *testing.T) {
	t.Run("capped", func(t *testing.T) {
		r := newRepo(t)
		if res := r.begin(BeginOptions{Max: 1}); res.code != 0 {
			t.Fatalf("begin exited %d:\n%s", res.code, res.stderr)
		}
		r.recordPass([]string{r.commit("a.go", 1)}, "")
		_, res := r.openReview(nil)
		wantFailure(t, "a review past the cap", res,
			"refused: the phase is capped: it has taken all 1 of its passes. A person decides whether it runs past "+
				"its cap, by running `agtk code-review loop raise --phase local --max <n>` in a terminal\n")
	})
	t.Run("check", func(t *testing.T) {
		r := newRepo(t)
		r.mustOpenReview()
		ledger, _, err := Load(r.dir, "local")
		if err != nil {
			t.Fatal(err)
		}
		ledger.AppendPass(Step{HeadAfter: r.head()},
			[]obj{{"fingerprint": "fp-1", "outcome": "dismissed", "dismissal_check": nil}}, "")
		ledger.ClearOpen()
		err = ledger.Save()
		ledger.Release()
		if err != nil {
			t.Fatal(err)
		}
		_, res := r.openReview(nil)
		wantFailure(t, "a review with a check due", res,
			"refused: the phase is check: a Dismissal check is due, opened with `agtk code-review loop begin --phase local --step check`\n")
	})
	t.Run("check before the phase ends capped", func(t *testing.T) {
		r := newRepo(t)
		if res := r.begin(BeginOptions{Max: 1}); res.code != 0 {
			t.Fatalf("begin exited %d:\n%s", res.code, res.stderr)
		}
		fix := r.commit("a.go", 1)
		ledger, _, err := Load(r.dir, "local")
		if err != nil {
			t.Fatal(err)
		}
		ledger.AppendPass(Step{HeadAfter: fix, Commits: []string{fix}},
			[]obj{{"fingerprint": "fp-1", "outcome": "dismissed", "dismissal_check": nil}}, "")
		ledger.ClearOpen()
		err = ledger.Save()
		ledger.Release()
		if err != nil {
			t.Fatal(err)
		}
		_, res := r.openReview(nil)
		wantFailure(t, "a review with a check due at the cap", res,
			"refused: the phase is check: a Dismissal check is due, opened with `agtk code-review loop begin --phase local --step check`, "+
				"and once it is recorded the phase is capped\n")
	})
	t.Run("clean", func(t *testing.T) {
		r := newRepo(t)
		r.mustOpenReview()
		r.recordPass(nil, "")
		before, err := os.ReadFile(r.ledgerFile())
		if err != nil {
			t.Fatal(err)
		}
		_, res := r.openReview(nil)
		wantFailure(t, "a review of a clean phase", res, "refused: the phase is clean: nothing is left to review\n")
		if after, _ := os.ReadFile(r.ledgerFile()); string(after) != string(before) {
			t.Errorf("a refused review changed the ledger:\n%s", after)
		}
	})
	t.Run("check open", func(t *testing.T) {
		r := newRepo(t)
		r.writeFile(".git/agtk-review-ledger/feat/local.json", `{"version": 1, "phase": "local", "branch": "feat", "max": 5,
  "unreliable": null, "steps": [], "entries": [], "open": {"step": "check", "pass": 0, "head": "`+r.head()+`"}}`)
		_, res := r.openReview(nil)
		wantFailure(t, "a review while the check is open", res,
			"refused: a check step is open: record it with `agtk code-review triage record` before a pass reviews\n")
	})
}

// A pass that holds no review has no findings for commits made since it began
// to fix, so when HEAD has moved on from its start the pass continues at HEAD:
// the same number and review base, nothing of the cap spent, and ready judges
// the new head.
func TestOpenReviewContinuesAReviewlessPassAtAHEADThatMovedOnFromItsStart(t *testing.T) {
	r := newRepo(t)
	origin := r.head()
	first := r.mustOpenReview()
	fix := r.commit("a.go", 1)
	r.recordPass([]string{fix}, origin)
	opened := r.mustOpenReview()
	moved := r.commit("a.go", 2)
	var readyAt string
	p, res := r.openReview(func(_, head string) error { readyAt = head; return nil })
	if res.code != 0 || res.stdout != "" || res.stderr != "" {
		t.Fatalf("the pass was not continued at the moved HEAD (exit %d):\n%s%s", res.code, res.stdout, res.stderr)
	}
	want := Pass{Branch: "feat", Number: 2, Max: DefaultMax, Head: moved, ReviewBase: first.Head, OriginBase: origin}
	if p != want {
		t.Errorf("the continued pass is %+v, want %+v", p, want)
	}
	if opened.Number != p.Number || opened.ReviewBase != p.ReviewBase {
		t.Errorf("continuing moved the pass from %+v to %+v", opened, p)
	}
	if readyAt != moved {
		t.Errorf("ready was handed head %q, want the moved HEAD %s", readyAt, moved)
	}
	open, _ := r.ledger()["open"].(map[string]any)
	wantFields(t, "the continued pass", open, map[string]any{"head": moved, "pass": 2.0, "review_base": first.Head})
	wantFields(t, "status", r.status(), map[string]any{"next": "open", "step": "pass", "passes": 1.0})
	if res := r.recordReview(p, Reviewed{Head: moved, Available: true}); res.code != 0 || res.stderr != "" {
		t.Errorf("the review of the continued pass was not recorded (exit %d):\n%s", res.code, res.stderr)
	}
}

// A pass `begin` opened may have been reviewed without `loop run` and had fixes
// committed on top, so a review is refused rather than restarting the pass at
// HEAD, and the pass keeps its start.
func TestOpenReviewRefusesABeginOpenedPassWithCommitsOnTop(t *testing.T) {
	r := newRepo(t)
	r.writeFile("notes.txt", "scratch\n")
	r.mustBegin("pass")
	start := r.head()
	r.commit("a.go", 1)
	before, err := os.ReadFile(r.ledgerFile())
	if err != nil {
		t.Fatal(err)
	}
	_, res := r.openReview(nil)
	wantFailure(t, "a review of a begin-opened pass with commits on top", res, "refused: the open pass began at "+start[:12]+
		", was opened by `begin`, and HEAD has moved since: its start is kept so the commits since count as its fixes. "+
		"Continue it with `agtk code-review loop begin --phase local --step pass --resume` and record it with "+
		"`agtk code-review triage record --phase local`\n")
	open, _ := r.ledger()["open"].(map[string]any)
	if open["head"] != start {
		t.Errorf("the refused review moved the pass's head to %v, want %s", open["head"], start)
	}
	got, _ := open["untracked"].([]any)
	if len(got) != 1 || got[0] != "notes.txt" {
		t.Errorf("the refused review changed the pass's untracked files to %v", open["untracked"])
	}
	if after, _ := os.ReadFile(r.ledgerFile()); string(after) != string(before) {
		t.Errorf("a refused review changed the ledger:\n%s", after)
	}
}

// A pass `loop run` opened and `begin` then resumed is owned by `begin`, so
// commits made on top are refused a review and the pass keeps its start.
func TestOpenReviewRefusesAResumedPassWithCommitsOnTop(t *testing.T) {
	r := newRepo(t)
	start := r.mustOpenReview().Head
	r.mustBegin("pass")
	if open, _ := r.ledger()["open"].(map[string]any); open["opened_by"] != nil {
		t.Fatalf("the resumed pass still carries the opened_by mark: %v", open["opened_by"])
	}
	r.commit("a.go", 1)
	_, res := r.openReview(nil)
	if res.code == 0 || !strings.Contains(res.stderr, "was opened by `begin`") {
		t.Errorf("the review of a resumed pass with commits on top was not refused (exit %d):\n%s", res.code, res.stderr)
	}
	if open, _ := r.ledger()["open"].(map[string]any); open["head"] != start {
		t.Errorf("the refused review moved the pass's head to %v, want %s", open["head"], start)
	}
}

// The untracked files a pass records are those present when it continues at the
// moved HEAD, so a file added before the pass restarted is not left out of its
// untracked list.
func TestOpenReviewRecordsTheUntrackedFilesPresentWhenAPassContinuesAtAMovedHEAD(t *testing.T) {
	r := newRepo(t)
	r.mustOpenReview()
	r.commit("a.go", 1)
	r.writeFile("notes.txt", "scratch\n")
	r.mustOpenReview()
	open, _ := r.ledger()["open"].(map[string]any)
	got, _ := open["untracked"].([]any)
	if len(got) != 1 || got[0] != "notes.txt" {
		t.Errorf("the continued pass records untracked %v, want [notes.txt]", open["untracked"])
	}
}

// A pass whose start is not in HEAD's history, after a rebase or a reset, is
// refused whether or not it holds a review, and the ledger is left as it was.
func TestOpenReviewRefusesAReviewlessPassWhoseStartHEADNoLongerHolds(t *testing.T) {
	r := newRepo(t)
	r.commit("a.go", 1)
	p := r.mustOpenReview()
	r.git("reset", "--quiet", "--hard", "HEAD~1")
	r.commit("a.go", 2)
	before, err := os.ReadFile(r.ledgerFile())
	if err != nil {
		t.Fatal(err)
	}
	_, res := r.openReview(nil)
	wantFailure(t, "a review after HEAD was rewritten", res, "refused: the open pass began at "+p.Head[:12]+
		" and HEAD has moved since: its review would read commits the pass then counts as its fixes\n")
	if after, _ := os.ReadFile(r.ledgerFile()); string(after) != string(before) {
		t.Errorf("a refused review changed the ledger:\n%s", after)
	}
}

// A pass that holds its review is triaged and recorded where it is; a review
// at a HEAD that moved on is refused rather than taking the pass's place.
func TestOpenReviewRefusesAPassHoldingItsReviewAfterHEADMoved(t *testing.T) {
	r := newRepo(t)
	p := r.mustOpenReview()
	if res := r.recordReview(p, Reviewed{Head: p.Head, Available: true}); res.code != 0 {
		t.Fatalf("the review was not recorded (exit %d):\n%s", res.code, res.stderr)
	}
	r.commit("a.go", 1)
	_, res := r.openReview(nil)
	wantFailure(t, "a second review after HEAD moved", res,
		"refused: this pass already holds its review; triage it and record it with `agtk code-review triage record`\n")
	if head := r.ledger()["open"].(map[string]any)["head"]; head != p.Head {
		t.Errorf("the refused review moved the pass's head to %v, want %s", head, p.Head)
	}
}

// A moved HEAD that ready refuses leaves the pass where it began.
func TestOpenReviewKeepsAReviewlessPassWhereItBeganWhenReadyRefusesTheMovedHEAD(t *testing.T) {
	r := newRepo(t)
	p := r.mustOpenReview()
	r.commit("a.go", 1)
	_, res := r.openReview(func(string, string) error { return ledgerdoc.Refuse("the pull request is elsewhere") })
	wantFailure(t, "a moved HEAD ready refused", res, "refused: the pull request is elsewhere\n")
	if head := r.ledger()["open"].(map[string]any)["head"]; head != p.Head {
		t.Errorf("a refused review moved the pass's head to %v, want %s", head, p.Head)
	}
}

// What ready refuses is refused before the ledger is written, and a modified
// tracked file is refused as begin refuses it.
func TestOpenReviewWritesNothingItRefuses(t *testing.T) {
	r := newRepo(t)
	_, res := r.openReview(func(string, string) error { return ledgerdoc.Refuse("the pull request is elsewhere") })
	wantFailure(t, "a review ready refused", res, "refused: the pull request is elsewhere\n")
	if _, err := os.Stat(r.ledgerFile()); !os.IsNotExist(err) {
		t.Errorf("a review ready refused wrote a ledger: %v", err)
	}
	r.writeFile("a.go", "changed\n")
	_, res = r.openReview(nil)
	if res.code != 1 || !strings.HasPrefix(res.stderr, "refused: tracked files are modified") {
		t.Errorf("a review over a modified file exited %d:\n%s", res.code, res.stderr)
	}
}

// A review a step holds has every field `loop run` writes, each of its type;
// a ledger whose review does not is lost.
func TestALedgerWhoseReviewIsMalformedIsLost(t *testing.T) {
	r := newRepo(t)
	r.writeFile(".git/agtk-review-ledger/feat/local.json", `{"version": 1, "phase": "local", "branch": "feat", "max": 5,
  "unreliable": null, "steps": [], "entries": [], "open": {"step": "pass", "pass": 1, "head": "`+r.head()+`",
  "reviewed": {"head": "x", "at": "t", "available": "yes", "already_reviewed": false, "cost_usd": 0, "scope": ""}}}`)
	wantFields(t, "status", r.status(), map[string]any{"ledger_state": "lost",
		"lost_reason": "unreadable: the open step review 'available' is str"})
}

// A ledger that loads reports nothing lost.
func TestLoadReportsNothingLostForALedgerThatLoads(t *testing.T) {
	r := newRepo(t)
	r.openReview(func(string, string) error { return nil })
	r.recordPass(nil, "")
	ledger, lost, err := Load(r.dir, "local")
	if err != nil || ledger == nil || lost != "" {
		t.Errorf("Load = %v, %q, %v; want a ledger and nothing lost", ledger, lost, err)
	}
	ledger.Release()
}

// A review that reported findings records their fingerprints, sorted, in its
// pass, and status shows them; a review that ran no panel records none.
func TestRecordReviewKeepsTheFingerprintsItReported(t *testing.T) {
	r := newRepo(t)
	p := r.mustOpenReview()
	if res := r.recordReview(p, Reviewed{Head: p.Head, Available: true, Fingerprints: []string{"fp-b", "fp-a"}}); res.code != 0 || res.stderr != "" {
		t.Fatalf("the review was not recorded (exit %d):\n%s", res.code, res.stderr)
	}
	reviewed, _ := r.ledger()["open"].(map[string]any)["reviewed"].(map[string]any)
	if got, want := fmt.Sprint(reviewed["fingerprints"]), "[fp-a fp-b]"; got != want {
		t.Errorf("the pass holds fingerprints %s, want %s", got, want)
	}
	ledger, lost, err := Load(r.dir, "local")
	if err != nil || ledger == nil {
		t.Fatalf("the ledger did not load: %v %q", err, lost)
	}
	defer ledger.Release()
	if open, _ := ledger.Open(); !open.ReviewedFingerprints || fmt.Sprint(open.Reviewed) != "[fp-a fp-b]" {
		t.Errorf("the open step reads fingerprints %v (held %v), want [fp-a fp-b]", open.Reviewed, open.ReviewedFingerprints)
	}
}

func TestRecordReviewWithNoFingerprintsRecordsNoneForTheStep(t *testing.T) {
	r := newRepo(t)
	p := r.mustOpenReview()
	if res := r.recordReview(p, Reviewed{Head: p.Head, AlreadyReviewed: true}); res.code != 0 {
		t.Fatalf("the review was not recorded (exit %d):\n%s", res.code, res.stderr)
	}
	reviewed, _ := r.ledger()["open"].(map[string]any)["reviewed"].(map[string]any)
	if _, ok := reviewed["fingerprints"]; ok {
		t.Errorf("a review that ran no panel records fingerprints: %v", reviewed)
	}
}
