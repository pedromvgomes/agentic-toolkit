package reviewloop

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
)

// inPhase is a repository whose branch is on a remote, so either phase's loop
// runs in it.
type inPhase struct {
	*repo
	phase string
}

// eachPhase runs do in the local phase and in the pr phase.
func eachPhase(t *testing.T, do func(t *testing.T, r inPhase)) {
	t.Helper()
	for _, phase := range Phases {
		t.Run(phase, func(t *testing.T) {
			r := newRepo(t)
			r.share()
			do(t, inPhase{r, phase})
		})
	}
}

// amend rewords the last commit and publishes the branch, and returns the new head.
func (r inPhase) amend(message string) string {
	r.t.Helper()
	r.git("commit", "--quiet", "--amend", "-m", message)
	r.push()
	return r.head()
}

func (r inPhase) published(n int) string {
	r.t.Helper()
	sha := r.commit("a.go", n)
	r.push()
	return sha
}

func (r inPhase) beginStep(step string, resume bool) result {
	r.t.Helper()
	return r.begin(BeginOptions{Phase: r.phase, Step: step, Resume: resume})
}

func (r inPhase) loopRun() (Pass, result) {
	r.t.Helper()
	var p Pass
	return p, r.run(func(o Options) (int, error) {
		var code int
		var err error
		p, code, err = OpenReview(o, r.phase, nil)
		return code, err
	})
}

func (r inPhase) mustRun() Pass {
	r.t.Helper()
	p, res := r.loopRun()
	if res.code != 0 || res.stderr != "" {
		r.t.Fatalf("loop run exited %d:\n%s", res.code, res.stderr)
	}
	return p
}

func (r inPhase) phaseStatus() map[string]any {
	r.t.Helper()
	res := r.run(func(o Options) (int, error) { return Status(o, r.phase) })
	if res.code != 0 {
		r.t.Fatalf("status exited %d:\n%s", res.code, res.stderr)
	}
	return res.out(r.t)
}

func (r inPhase) edit(do func(*Ledger)) {
	r.t.Helper()
	l, lost, err := Load(r.dir, r.phase)
	if err != nil || l == nil {
		r.t.Fatalf("the ledger did not load: %v %q", err, lost)
	}
	defer l.Release()
	do(l)
	if err := l.Save(); err != nil {
		r.t.Fatal(err)
	}
}

func (r inPhase) answer(a Answer) {
	r.t.Helper()
	r.edit(func(l *Ledger) {
		if err := l.ApplyAnswer(a); err != nil {
			r.t.Fatal(err)
		}
	})
}

// recordOnePass records pass 1 with the commit it landed, and returns that commit.
func (r inPhase) recordOnePass() string {
	r.t.Helper()
	r.mustRun()
	fix := r.published(1)
	r.edit(func(l *Ledger) {
		l.AppendPass(Step{HeadAfter: fix, Commits: []string{fix}}, nil, "")
		l.ClearOpen()
	})
	return fix
}

func gone(sha string) string {
	return "began at " + ledgerdoc.Prefix(sha, 12) + ", which is not in this branch's history"
}

func strandedReason(step, sha string) string {
	return "the " + step + " " + gone(sha) + ", so the commits it made cannot be accounted for"
}

// wantStranded fails unless the phase is rejected for an open step whose start
// left the history, and neither begin nor loop run takes a step.
func (r inPhase) wantStranded(step, start string) {
	r.t.Helper()
	got := r.phaseStatus()
	wantFields(r.t, "status", got, map[string]any{"next": "rejected", "step": step, "began_at": start,
		"reason": strandedReason(step, start), "missing": []any{start}})
	if v, ok := got["violations"]; ok {
		r.t.Errorf("a step no report of which was refused has violations %v", v)
	}
	refusal := "refused: the phase is rejected: " + strandedReason(step, start) +
		". The owner decides what happens to the step: ask them\n"
	wantFailure(r.t, "begin", r.beginStep(step, false), refusal)
	wantFailure(r.t, "begin --resume", r.beginStep(step, true), refusal)
	_, res := r.loopRun()
	wantFailure(r.t, "loop run", res, refusal)
}

// stoppedOnPull7 is a pr phase its owner stopped on pull request 7, whose head is
// the branch's.
func stoppedOnPull7(t *testing.T) inPhase {
	t.Helper()
	r := newRepo(t)
	r.share()
	in := inPhase{r, "pr"}
	in.recordOnePass()
	in.pull7()
	in.answer(Answer{Question: "q", Option: AnswerStop, By: "owner", URL: "https://github.com/o/r/pull/7#discussion_r1", At: "then"})
	return in
}

// pull7 publishes HEAD as the head of pull request 7.
func (r inPhase) pull7() {
	r.t.Helper()
	r.git("push", "--quiet", "--force", "origin", "HEAD:refs/pull/7/head")
}

// The owner's stop is final, so a rewrite of the branch does not lose it.
func TestAStoppedPhaseStaysStoppedAfterTheBranchIsRewritten(t *testing.T) {
	r := stoppedOnPull7(t)
	r.amend("reworded")
	r.pull7()

	got := r.phaseStatus()
	wantFields(t, "status", got, map[string]any{"next": "stopped", "passes": 1.0})
	answer, _ := got["answer"].(map[string]any)
	wantFields(t, "the answer", answer, map[string]any{"option": "stop", "by": "owner"})
	for _, key := range []string{"ledger_state", "lost_reason"} {
		if v, ok := got[key]; ok {
			t.Errorf("a stopped phase reports %s %v", key, v)
		}
	}
	wantFailure(t, "begin", r.beginStep("pass", false), "refused: the phase is stopped; a pass begins only when it is review\n")
	_, res := r.loopRun()
	wantFailure(t, "loop run", res, "refused: the phase is stopped: its owner ended the loop\n")
	rep := r.run(func(o Options) (int, error) { return Report(o, ReportOptions{Phase: r.phase}) })
	if want := "## Review loop (pr): stopped\n"; rep.code != 0 || !strings.Contains(rep.stdout, want) {
		t.Errorf("the report exited %d:\n%s%s", rep.code, rep.stdout, rep.stderr)
	}
}

// A closed pull request keeps its head, so a branch made again under its name is
// another change, which its owner's stop says nothing about.
func TestAStopDoesNotReachAnotherChangeUnderTheSameBranchName(t *testing.T) {
	r := stoppedOnPull7(t)
	head := r.amend("another change")
	wantFields(t, "status", r.phaseStatus(), map[string]any{"next": "review", "ledger_state": "lost"})
	if p := r.mustRun(); p.Number != 1 || p.Head != head {
		t.Errorf("loop run opened %+v, want pass 1 at %s", p, head)
	}
}

// A phase whose first pass holds nothing to account for starts over when the
// commit the pass began at is rewritten, whoever opened it.
func TestAFirstPassWhoseStartIsGoneIsALostLedger(t *testing.T) {
	for name, open := range map[string]func(inPhase){
		"loop run": func(r inPhase) { r.mustRun() },
		"begin": func(r inPhase) {
			if res := r.beginStep("pass", false); res.code != 0 {
				r.t.Fatal(res.stderr)
			}
		},
	} {
		for _, next := range []string{"loop run", "begin"} {
			t.Run(name+" then "+next, func(t *testing.T) {
				eachPhase(t, func(t *testing.T, r inPhase) {
					start := r.published(1)
					open(r)
					head := r.amend("reworded")
					reason := "its open step " + gone(start)
					wantFields(t, "status", r.phaseStatus(), map[string]any{"next": "review", "ledger_state": "lost", "lost_reason": reason})
					if next == "begin" {
						res := r.beginStep("pass", false)
						if res.code != 0 || res.stderr != "" {
							t.Fatalf("begin exited %d:\n%s", res.code, res.stderr)
						}
						wantFields(t, "begin", res.out(t), map[string]any{"ledger_state": "lost", "lost_reason": reason, "pass_number": 1.0})
					} else if p := r.mustRun(); p.Number != 1 || p.Head != head || !p.Opened {
						t.Errorf("loop run opened %+v, want pass 1 at %s", p, head)
					}
					wantFields(t, "the new phase", r.phaseStatus(), map[string]any{"next": "open", "began_at": head, "passes": 0.0})
				})
			})
		}
	}
}

// A refused report's commits are the owner's to judge, and what it locked outlives
// the owner's `more`, so a first pass that holds either is rejected rather than lost.
func TestAFirstPassHoldingARefusedReportIsRejectedNotLost(t *testing.T) {
	for _, retried := range []bool{false, true} {
		t.Run(fmt.Sprint("retried: ", retried), func(t *testing.T) {
			eachPhase(t, func(t *testing.T, r inPhase) {
				start := r.published(1)
				r.mustRun()
				r.edit(func(l *Ledger) {
					l.RejectReport([]string{"wrong"}, start, Locks{"fp-1": {LockSeverity: "RED"}}, nil)
				})
				reason := "commits a rejected report covered are not in this branch's history: " + start[:12]
				if retried {
					r.answer(Answer{Question: "q", Option: AnswerMore, Step: "pass"})
					reason = strandedReason("pass", start)
				}
				r.amend("reworded")
				wantFields(t, "status", r.phaseStatus(), map[string]any{"next": "rejected", "missing": []any{start}, "reason": reason})
			})
		})
	}
}

// A pass loop run opened holds nothing until its review is recorded, so it
// begins again at HEAD with its number and review base.
func TestLoopRunRestartsAReviewlessLaterPassWhoseStartIsGone(t *testing.T) {
	eachPhase(t, func(t *testing.T, r inPhase) {
		r.recordOnePass()
		start := r.published(2)
		opened := r.mustRun()
		head := r.amend("reworded")

		wantFields(t, "status", r.phaseStatus(), map[string]any{"next": "open", "step": "pass", "began_at": start, "head_moved": true})
		refusal := "refused: a pass step is open, and the commit it " + gone(start) +
			": `agtk code-review loop run` restarts it at HEAD\n"
		wantFailure(t, "begin", r.beginStep("pass", false), refusal)
		wantFailure(t, "begin --resume", r.beginStep("pass", true), refusal)

		p := r.mustRun()
		want := opened
		want.Head, want.Opened = head, false
		if p != want {
			t.Errorf("loop run continued %+v, want %+v", p, want)
		}
		wantFields(t, "after the restart", r.phaseStatus(), map[string]any{"next": "open", "began_at": head, "head_moved": false, "passes": 1.0})
	})
}

// Any other open step holds work that cannot be accounted for once its start is
// gone, so it waits for the owner, whose `more` drops it.
func TestAnOpenStepWhoseStartIsGoneIsTheOwnersToDecide(t *testing.T) {
	// Each opens the step after a recorded first pass, with HEAD at the commit
	// the amend rewrites.
	for _, c := range []struct {
		name, step string
		open       func(r inPhase)
	}{
		{"a pass begin opened", "pass", func(r inPhase) { r.beginStep("pass", false) }},
		{"a resumed pass", "pass", func(r inPhase) {
			r.mustRun()
			r.beginStep("pass", false)
		}},
		{"a pass holding its review", "pass", func(r inPhase) {
			p := r.mustRun()
			r.run(func(o Options) (int, error) {
				return RecordReview(o, r.phase, p, Reviewed{Head: p.Head, Available: true})
			})
		}},
		{"a pass holding the locks of a retried report", "pass", func(r inPhase) {
			p := r.mustRun()
			r.edit(func(l *Ledger) {
				l.RejectReport([]string{"wrong"}, p.Head, Locks{"fp-1": {LockSeverity: "RED"}}, nil)
			})
			r.answer(Answer{Question: "q", Option: AnswerMore, Step: "pass"})
		}},
		{"a pass whose review base is gone", "pass", func(r inPhase) {
			r.mustRun()
			unrelated := r.git("commit-tree", "HEAD^{tree}", "-m", "unrelated")
			r.edit(func(l *Ledger) { l.doc["open"].(obj)["review_base"] = unrelated })
		}},
		{"a check", "check", func(r inPhase) {
			r.edit(func(l *Ledger) { l.openStep("check", 1, r.head(), nil, nil) })
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			eachPhase(t, func(t *testing.T, r inPhase) {
				r.recordOnePass()
				start := r.published(2)
				c.open(r)
				r.amend("reworded")
				r.wantStranded(c.step, start)

				rep := r.run(func(o Options) (int, error) { return Report(o, ReportOptions{Phase: r.phase}) })
				sentence := "its open " + c.step + " is not recorded: "
				if rep.code != 0 || !strings.Contains(rep.stdout, sentence) || strings.Contains(rep.stdout, "### Violations") {
					t.Errorf("the report exited %d:\n%s%s", rep.code, rep.stdout, rep.stderr)
				}

				r.answer(Answer{Question: "q", Option: AnswerMore, Step: c.step})
				got := r.phaseStatus()
				if got["next"] == "rejected" || got["next"] == "open" {
					t.Errorf("after `more` the phase is %v", got["next"])
				}
			})
		})
	}
}

// The local phase of a branch keeps no pull request waiting: what a stranded
// step's review reported is still what that phase leaves open.
func TestAStrandedLocalStepLeavesItsFindingsForThePullRequest(t *testing.T) {
	r := newRepo(t)
	r.share()
	in := inPhase{r, "local"}
	in.recordOnePass()
	start := in.published(2)
	p := in.mustRun()
	r.recordReview(p, Reviewed{Head: start, Available: true, Fingerprints: []string{"fp-1"}})
	head := in.amend("reworded")

	findings, lost, err := OpenFindings(r.dir, "feat", head, 7)
	want := []OpenFinding{{Fingerprint: "fp-1", Outcome: OpenUndecided}}
	if err != nil || lost != "" || !reflect.DeepEqual(findings, want) {
		t.Errorf("OpenFindings = %+v, %q, %v; want %+v", findings, lost, err, want)
	}
}

// Read for another head, a ledger with no recorded step is held to it by its
// open step, rejected or not.
func TestAFirstPassOfAnotherHistoryHandsNothingToAPullRequest(t *testing.T) {
	for _, refused := range []bool{false, true} {
		t.Run(fmt.Sprint("refused report: ", refused), func(t *testing.T) {
			r := newRepo(t)
			r.share()
			in := inPhase{r, "local"}
			start := in.published(1)
			in.mustRun()
			if refused {
				in.edit(func(l *Ledger) { l.RejectReport([]string{"wrong"}, start, nil, nil) })
			}
			head := in.amend("reworded")
			findings, lost, err := OpenFindings(r.dir, "feat", head, 7)
			if want := "its open step " + gone(start); err != nil || lost != want || findings != nil {
				t.Errorf("OpenFindings = %+v, %q, %v; want lost %q", findings, lost, err, want)
			}
		})
	}
}
