package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewgit"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewpost"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewrun"
)

const unlabelled = "delete /issues/7/labels/agtk:needs-human"

// asked is a phase whose question is on its pull request, with the thread of
// the finding it is about.
type asked struct {
	*askNet
	id string
}

func askedAfter(t *testing.T, drive func(prPhase) reviewrun.Finding) asked {
	t.Helper()
	p := newPRPhase(t)
	f := drive(p)
	n := newAskNet(p, askThread{path: "a.go", body: "a bug\n\n" + reviewrun.FingerprintMarker(f.Fingerprint()), root: appLogin, last: appLogin})
	n.perms = map[string]string{"owner": "admin", "agent": "write", "reader": "read"}
	if out, err := n.ask(); err != nil {
		t.Fatalf("ask failed: %v\n%s", err, out)
	}
	n.posts = nil
	return asked{n, n.questions()[0].ID}
}

func askedBug(t *testing.T) asked {
	t.Helper()
	return askedAfter(t, func(p prPhase) reviewrun.Finding {
		p.failedRedesign(bug(4, "three"))
		return bug(4, "three")
	})
}

// askedBugAt is askedBug with every commit made at the time given.
func askedBugAt(t *testing.T, at string) asked {
	t.Helper()
	landsAt(t, at)
	return askedBug(t)
}

func (a asked) reply(who, body string, minute int) {
	q := &a.threads[len(a.threads)-1]
	q.replies = append(q.replies, askReply{who: who, body: body, minute: minute, bot: who == appLogin})
	q.last = who
}

func (a asked) answersWith(apply bool, seam clientSeam) (string, error) {
	a.t.Helper()
	var out bytes.Buffer
	env := &Env{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out, WorkDir: a.p.work}
	err := codeReviewAnswers(context.Background(), env, 7, apply, seam)
	return out.String(), err
}

func (a asked) seam() clientSeam {
	return clientSeam{dir: registration(a.t), doer: a, getenv: environment(map[string]string{"GH_TOKEN": ownerToken})}
}

func (a asked) tokenSeam() clientSeam {
	return clientSeam{dir: unregistered(a.t), doer: a, getenv: environment(map[string]string{"GH_TOKEN": ownerToken})}
}

func (a asked) apply() string {
	a.t.Helper()
	out, err := a.answersWith(true, a.seam())
	if err != nil {
		a.t.Fatalf("answers failed: %v\n%s", err, out)
	}
	return out
}

// phase is the phase's status and the answers its ledger holds.
func (a asked) phase() (map[string]any, []reviewloop.Answer) {
	a.t.Helper()
	ledger, lost, err := reviewloop.Load(a.p.work, "pr")
	if err != nil || ledger == nil {
		a.t.Fatalf("no ledger: %v %q", err, lost)
	}
	defer ledger.Release()
	status, err := ledger.Summary(nil)
	if err != nil {
		a.t.Fatal(err)
	}
	return status, ledger.Answers()
}

func (a asked) ledgerPath() string {
	a.t.Helper()
	found, err := filepath.Glob(filepath.Join(loopGit(a.t, a.p.work, "rev-parse", "--path-format=absolute", "--git-common-dir"), "agtk-review-ledger", "*", "*", "pr.json"))
	if err != nil || len(found) != 1 {
		a.t.Fatalf("the pr ledger is not at one place: %v %v", found, err)
	}
	return found[0]
}

func (a asked) wantUntouched(why, out string) {
	a.t.Helper()
	if _, answers := a.phase(); len(answers) != 0 || len(a.posts) != 0 {
		a.t.Errorf("%s: applied %+v and wrote %v:\n%s", why, answers, a.posts, out)
	}
}

func TestADeferralIsCarriedOutByTheNextPass(t *testing.T) {
	a := askedBug(t)
	a.reply("owner", "agtk: defer\nnot worth it now", 1)
	out := a.apply()
	status, answers := a.phase()
	if status["next"] != "review" || len(answers) != 1 {
		t.Fatalf("after a deferral the phase is %v with %+v\n%s", status["next"], answers, out)
	}
	f := bug(4, "three")
	want := reviewloop.Answer{Question: a.id, Option: "defer", Finding: f.Fingerprint(), How: "not worth it now", By: "owner",
		URL: "https://github.test/c/owner-1", At: "2020-01-02T03:01:00Z", Passes: 3}
	if answers[0] != want {
		t.Errorf("the ledger holds %+v, want %+v", answers[0], want)
	}
	if !slices.Equal(a.posts, []string{unlabelled}) {
		t.Errorf("answers wrote %v, want the label's removal alone", a.posts)
	}
	a.p.begin(5)
	if code := a.p.record(nil); code != 1 {
		t.Errorf("a pass that leaves the deferred finding out was recorded: %d", code)
	}
	if code := a.p.record([]reviewrun.Finding{f}, decided(f, map[string]any{"outcome": "asked", "redesign": true})); code != 1 {
		t.Errorf("a pass that asks about the deferred finding again was recorded: %d", code)
	}
}

func TestADirectionGivesOneAttemptAndTheReviewOfIt(t *testing.T) {
	a := askedAfter(t, func(p prPhase) reviewrun.Finding {
		f := bug(4, "stuck")
		p.pass(1, []reviewrun.Finding{f}, decided(f, nil))
		return f
	})
	a.reply("agent", "agtk: direct hold the lock\nacross both writes", 1)
	if out := a.apply(); !strings.Contains(out, ` direct "hold the lock across both writes", by agent`) {
		t.Errorf("the direction is not repeated:\n%s", out)
	}
	status, answers := a.phase()
	if status["next"] != "review" || ledgerdoc.AsInt(status["max"]) != 3 || answers[0].How != "hold the lock\nacross both writes" || answers[0].By != "agent" {
		t.Errorf("after a direction at a cap of 1 the phase is %v of %v with %+v", status["next"], status["max"], answers)
	}
	f := bug(4, "stuck")
	a.p.pass(3, []reviewrun.Finding{f}, decided(f, nil))
	if status, _ := a.phase(); status["next"] != "stalled" {
		t.Errorf("a direction that did not work leaves %v, want stalled so the owner is asked again", status["next"])
	}
	if _, err := a.ask(); err != nil || len(a.questions()) != 2 || a.questions()[1].ID == a.id {
		t.Errorf("the finding is not asked about again: %v %+v", err, a.questions())
	}
}

// A directed fix is the owner's, so it is no redesign and needs none.
func TestADirectedFixInARedesignedChainIsAPlainFix(t *testing.T) {
	a := askedBug(t)
	a.reply("owner", "agtk: direct drop the cache", 1)
	a.apply()
	a.p.fix(5, 3, bug(4, "three"))
	if status, _ := a.phase(); status["next"] != "review" || status["asked"] != nil {
		t.Errorf("the directed fix leaves %v with %v asked", status["next"], status["asked"])
	}
}

func rejectedStep(p prPhase) reviewrun.Finding {
	f := bug(4, "stuck")
	p.begin(5)
	for range reviewloop.MaxViolations {
		p.record([]reviewrun.Finding{f}, decided(f, map[string]any{"decision": "dismiss", "outcome": "dismissed", "evidence": []string{"a.go:99"}, "reason": "no"}))
	}
	return f
}

func TestMoreHasTheRejectedStepReportAgain(t *testing.T) {
	a := askedAfter(t, rejectedStep)
	a.reply("owner", "agtk: more", 1)
	a.apply()
	if status, _ := a.phase(); status["next"] != "open" || status["violations"] != nil {
		t.Errorf("after more the phase is %v with %v", status["next"], status["violations"])
	}
	f := bug(4, "stuck")
	if code := a.p.record([]reviewrun.Finding{f}, decided(f, nil)); code != 0 {
		t.Errorf("the step takes no report: %d", code)
	}
}

func askedInjection(p prPhase) reviewrun.Finding {
	f, entry := injection()
	p.pass(5, []reviewrun.Finding{f}, entry)
	return f
}

func TestAClearedInjectionFindingLeavesThePhaseClean(t *testing.T) {
	a := askedAfter(t, askedInjection)
	a.reply("owner", "AGTK: Cleared.", 1)
	a.apply()
	if status, _ := a.phase(); status["next"] != "clean" {
		t.Errorf("after the finding is cleared the phase is %v", status["next"])
	}
	a.p.commit(1)
	f, entry := injection()
	a.p.pass(5, []reviewrun.Finding{f}, entry)
	if status, _ := a.phase(); status["next"] != "clean" {
		t.Errorf("a later pass that lists the cleared finding leaves %v", status["next"])
	}
	if out, err := a.ask(); err != nil || len(a.questions()) != 1 {
		t.Errorf("a cleared finding is asked about again: %v\n%s", err, out)
	}
}

func TestAStopEndsTheLoop(t *testing.T) {
	a := askedBug(t)
	a.reply("owner", "agtk: stop", 1)
	out := a.apply()
	if status, _ := a.phase(); status["next"] != "stopped" || !strings.Contains(out, "agtk:failed") {
		t.Errorf("after a stop the phase is %v:\n%s", status["next"], out)
	}
	var errOut bytes.Buffer
	if code, _ := reviewloop.Begin(reviewloop.Options{Dir: a.p.work, Stderr: &errOut}, reviewloop.BeginOptions{Phase: "pr", Step: "pass", Max: 5}); code == 0 {
		t.Error("a stopped phase opened another pass")
	}
	if out, err := a.ask(); err != nil || !strings.Contains(out, "Nothing to ask") {
		t.Errorf("a stopped phase asks again: %v\n%s", err, out)
	}
}

func TestWithoutApplyNothingIsWritten(t *testing.T) {
	a := askedBug(t)
	a.reply("owner", "agtk: direct say \x1b[31m<!-- hidden --> this", 1)
	out, err := a.answersWith(false, a.seam())
	if err != nil || !strings.Contains(out, "would apply: "+a.id+" direct") {
		t.Errorf("a dry run says: %v\n%s", err, out)
	}
	if strings.Contains(out, "\x1b") || strings.Contains(out, "<!--") {
		t.Errorf("the direction is printed as it was written:\n%q", out)
	}
	a.wantUntouched("a dry run", out)
}

func TestRepliesThatDecideNothing(t *testing.T) {
	for name, c := range map[string]struct{ who, body, says string }{
		"the App":              {appLogin, "agtk: defer", "may not answer"},
		"a reader":             {"reader", "agtk: defer", "cannot push"},
		"an outsider":          {"stranger", "agtk: defer", "cannot push"},
		"an option not asked":  {"owner", "agtk: cleared", "not \"cleared\""},
		"an empty direction":   {"owner", "agtk: direct", "how to fix"},
		"not written as one":   {"owner", "I would defer this", "no answer yet"},
		"nothing after prefix": {"owner", "agtk:", "no answer yet"},
	} {
		a := askedBug(t)
		a.reply(c.who, c.body, 1)
		for _, seam := range []clientSeam{a.seam(), a.tokenSeam()} {
			out, err := a.answersWith(true, seam)
			if err != nil || !strings.Contains(out, c.says) {
				t.Errorf("%s: %v, want %q:\n%s", name, err, c.says, out)
			}
			a.wantUntouched(name, out)
		}
	}
}

// Another App with write access is no owner.
func TestAnotherAppsReplyDecidesNothing(t *testing.T) {
	a := askedBug(t)
	a.perms["helper"] = "write"
	q := &a.threads[len(a.threads)-1]
	q.replies = append(q.replies, askReply{who: "helper", body: "agtk: defer", minute: 1, bot: true})
	a.wantUntouched("another App", a.apply())
}

func TestAPermissionThatCannotBeReadIsNotPermission(t *testing.T) {
	a := askedBug(t)
	a.reply("owner", "agtk: defer", 1)
	a.reply("agent", "agtk: stop", 2)
	a.unreadable = map[string]bool{"agent": true}
	out, err := a.answersWith(true, a.seam())
	if err == nil {
		t.Errorf("an unreadable permission is not an error:\n%s", out)
	}
	a.wantUntouched("an unreadable permission", out)
}

// A resolved question whose reply could not be judged may hold the owner's answer:
// with no ledger to say otherwise, the label stays and the command fails.
func TestWithNoLedgerAReplyThatCannotBeJudgedKeepsTheLabel(t *testing.T) {
	a := askedBug(t)
	a.reply("owner", "agtk: stop", 1)
	a.threads[len(a.threads)-1].resolved = true
	a.unreadable, a.unlabelled = map[string]bool{"owner": true}, false
	if err := os.Remove(a.ledgerPath()); err != nil {
		t.Fatal(err)
	}
	for _, apply := range []bool{false, true} {
		out, err := a.answersWith(apply, a.tokenSeam())
		if err == nil || !strings.Contains(err.Error(), "was not judged") || len(a.posts) != 0 {
			t.Errorf("apply %v: %v, wrote %v:\n%s", apply, err, a.posts, out)
		}
	}
}

func TestTheNewestAnswerThatCountsWins(t *testing.T) {
	a := askedBug(t)
	a.reply("owner", "agtk: stop", 1)
	a.reply("agent", "agtk: defer", 2)
	a.reply("reader", "agtk: stop", 3)
	a.reply("owner", "thanks", 4)
	out := a.apply()
	if _, answers := a.phase(); len(answers) != 1 || answers[0].Option != "defer" || answers[0].By != "agent" || !strings.Contains(out, "reader cannot push") {
		t.Errorf("applied %+v:\n%s", answers, out)
	}
}

// The option a writer names last replaces what was said before it, so an older
// answer is not acted on because the newer one is no option.
func TestAnAnswerTheQuestionDoesNotOfferHidesTheOlderOne(t *testing.T) {
	a := askedBug(t)
	a.reply("owner", "agtk: stop", 1)
	a.reply("owner", "agtk: more", 2)
	a.wantUntouched("a newer answer not offered", a.apply())
}

// A user may hold the App's slug as a login, and a question is the App's by its
// account and not by its text.
func TestAQuestionSomebodyElseWroteAsksNothing(t *testing.T) {
	a := askedBug(t)
	real := a.threads[len(a.threads)-1]
	real.root = "mallory"
	real.replies = []askReply{{who: "owner", body: "agtk: stop", minute: 1}}
	a.threads[len(a.threads)-1] = real
	for _, seam := range []clientSeam{a.seam(), a.tokenSeam()} {
		out, err := a.answersWith(true, seam)
		if err != nil {
			t.Fatal(err)
		}
		a.wantUntouched("a forged question", out)
	}
}

func TestATokenAloneAppliesAnAnswer(t *testing.T) {
	a := askedBug(t)
	a.reply("owner", "agtk: defer", 1)
	out, err := a.answersWith(true, a.tokenSeam())
	if _, answers := a.phase(); err != nil || len(answers) != 1 {
		t.Errorf("a token applied %+v: %v\n%s", answers, err, out)
	}
}

func TestApplyingAnAnswerTwiceChangesNothing(t *testing.T) {
	a := askedBug(t)
	a.reply("owner", "agtk: defer", 1)
	a.apply()
	before, err := os.ReadFile(a.ledgerPath())
	if err != nil {
		t.Fatal(err)
	}
	a.reply("owner", "agtk: stop", 2)
	a.posts = nil
	out := a.apply()
	if !slices.Equal(a.posts, []string{unlabelled}) || strings.Contains(out, "Nothing to apply") {
		t.Errorf("a second run does not take a label left behind off: %v\n%s", a.posts, out)
	}
	after, _ := os.ReadFile(a.ledgerPath())
	if !bytes.Equal(before, after) || !strings.Contains(out, "already applied") || !strings.Contains(out, "a later reply changes nothing") {
		t.Errorf("a second run changed the ledger or did not say so:\n%s", out)
	}
}

func TestAnAnswerToAQuestionTheLoopMovedPastIsReported(t *testing.T) {
	a := askedBug(t)
	a.threads[len(a.threads)-1].body = reviewpost.QuestionMarker(reviewpost.QuestionRef{ID: "gone.1", About: reviewpost.AskBug, Finding: "gone", Options: []string{"defer", "stop"}})
	a.reply("owner", "agtk: stop", 1)
	out := a.apply()
	if !strings.Contains(out, "moved past") || !strings.Contains(out, "Nothing to apply: the loop waits for no answer") {
		t.Errorf("a stale answer is not reported:\n%s", out)
	}
	a.wantUntouched("a stale answer", out)
}

// The label says a person is waited for, so it stays while one question is
// unanswered, and the phase waits with it.
func TestTheLabelStaysWhileAQuestionWaits(t *testing.T) {
	a := askedAfter(t, func(p prPhase) reviewrun.Finding {
		p.failedRedesign(bug(4, "three"), bug(4, "four"))
		return bug(4, "three")
	})
	a.reply("owner", "agtk: defer", 1)
	if out := a.apply(); strings.Contains(out, "Nothing to apply") || !strings.Contains(out, " defer, by owner at ") {
		t.Errorf("one answer of two is reported as:\n%s", out)
	}
	if status, answers := a.phase(); status["next"] != "asked" || len(answers) != 1 || len(a.posts) != 0 {
		t.Errorf("one answer of two leaves %v with %d applied, and wrote %v", status["next"], len(answers), a.posts)
	}
	a.threads[1].replies = []askReply{{who: "owner", body: "agtk: defer", minute: 2}}
	if out := a.apply(); !strings.Contains(out, "agtk:needs-human is off acme/widgets#7") {
		t.Errorf("the label's removal is not reported:\n%s", out)
	}
	if status, _ := a.phase(); status["next"] != "review" || !slices.Equal(a.posts, []string{unlabelled}) {
		t.Errorf("both answers leave %v, and wrote %v", status["next"], a.posts)
	}
}

// A question the loop leaves no decision on waits for nobody, so its label comes
// off, and one somebody put on a pull request with no question is theirs.
func TestTheLabelComesOffWhenTheLoopMovedPastEveryQuestion(t *testing.T) {
	for posted, want := range map[bool][]string{true: {unlabelled}, false: nil} {
		p := newPRPhase(t)
		p.pass(5, nil)
		n := newAskNet(p)
		n.unlabelled = false
		if posted {
			n.threads = []askThread{{path: "a.go", root: appLogin, last: appLogin, body: reviewpost.QuestionMarker(reviewpost.QuestionRef{ID: "111111111111.1",
				About: reviewpost.AskBug, Finding: "111111111111", Options: []string{"defer", "stop"}})}}
		}
		if out, err := (asked{n, ""}).answersWith(true, clientSeam{dir: registration(t), doer: n, getenv: environment(map[string]string{"GH_TOKEN": ownerToken})}); err != nil || !slices.Equal(n.posts, want) {
			t.Errorf("a question asked: %v: wrote %v, want %v: %v\n%s", posted, n.posts, want, err, out)
		}
	}
}

func TestAnswersRefusesAnotherBranch(t *testing.T) {
	a := askedBug(t)
	loopGit(t, a.p.work, "checkout", "--quiet", "-b", "other")
	if out, err := a.answersWith(true, a.seam()); err == nil || !strings.Contains(err.Error(), "feature/x") {
		t.Errorf("answers ran on another branch: %v\n%s", err, out)
	}
}

// A second clone has the pull request and no ledger.
func TestAnswersRebuildsTheLedgerFromThePullRequest(t *testing.T) {
	for name, c := range map[string]struct {
		drive  func(prPhase) reviewrun.Finding
		answer string
		next   string
	}{
		"a bug deferred":       {func(p prPhase) reviewrun.Finding { p.failedRedesign(bug(4, "three")); return bug(4, "three") }, "agtk: defer", "review"},
		"a bug directed":       {func(p prPhase) reviewrun.Finding { p.failedRedesign(bug(4, "three")); return bug(4, "three") }, "agtk: direct so", "review"},
		"an injection cleared": {askedInjection, "agtk: cleared", "clean"},
		"a step tried again":   {rejectedStep, "agtk: more", "open"},
		"a stop":               {askedInjection, "agtk: stop", "stopped"},
	} {
		t.Run(name, func(t *testing.T) {
			a := askedAfter(t, c.drive)
			before, _ := a.phase()
			path := a.ledgerPath()
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			a.reply("owner", c.answer, 5)
			if out, err := a.answersWith(false, a.tokenSeam()); err != nil || !strings.Contains(out, "Not rebuilt") {
				t.Errorf("a dry run says: %v\n%s", err, out)
			}
			if _, err := os.Stat(path); err == nil {
				t.Error("a dry run wrote a ledger")
			}
			out, err := a.answersWith(true, a.tokenSeam())
			if err != nil {
				t.Fatalf("answers failed: %v\n%s", err, out)
			}
			status, answers := a.phase()
			if status["next"] != c.next || status["passes"] != before["passes"] || len(answers) != 1 || answers[0].Question != a.id {
				t.Errorf("the rebuilt phase is %v after %v passes with %+v, want %v after %v", status["next"], status["passes"], answers, c.next, before["passes"])
			}
			if out := a.apply(); !strings.Contains(out, "already applied") {
				t.Errorf("a second run on the rebuilt ledger says:\n%s", out)
			}
			if name == "a bug directed" {
				a.p.fix(5, 3, bug(4, "three"))
				if status, _ := a.phase(); status["next"] != "review" {
					t.Errorf("the directed fix on a rebuilt ledger leaves %v", status["next"])
				}
			}
		})
	}
}

// The unanswered question keeps the id it was asked under, so asking again on
// the rebuilt ledger posts nothing.
func TestARebuiltLedgerAsksTheSameQuestions(t *testing.T) {
	for name, drive := range map[string]func(prPhase) reviewrun.Finding{
		"a bug":     func(p prPhase) reviewrun.Finding { p.failedRedesign(bug(4, "three")); return bug(4, "three") },
		"a step":    rejectedStep,
		"injection": askedInjection,
	} {
		a := askedAfter(t, drive)
		if err := os.Remove(a.ledgerPath()); err != nil {
			t.Fatal(err)
		}
		if out := a.apply(); !strings.Contains(out, "no answer yet: "+a.id) {
			t.Errorf("%s: the question is not waited on:\n%s", name, out)
		}
		if out, err := a.ask(); err != nil || len(a.questions()) != 1 {
			t.Errorf("%s: asking again posted %d questions: %v\n%s", name, len(a.questions()), err, out)
		}
	}
}

// An owner answers and takes the label off to say so, and a machine that has no
// ledger starts because of it.
func TestWithNoLedgerAnAnswerCountsWithTheLabelTakenOffByHand(t *testing.T) {
	for option, drive := range map[string]func(prPhase) reviewrun.Finding{
		"defer":  func(p prPhase) reviewrun.Finding { p.failedRedesign(bug(4, "three")); return bug(4, "three") },
		"direct": func(p prPhase) reviewrun.Finding { p.failedRedesign(bug(4, "three")); return bug(4, "three") },
		"more":   rejectedStep,
	} {
		a := askedAfter(t, drive)
		a.reply("owner", "agtk: "+option+" so", 1)
		a.unlabelled = true
		if err := os.Remove(a.ledgerPath()); err != nil {
			t.Fatal(err)
		}
		out := a.apply()
		if _, answers := a.phase(); len(answers) != 1 || answers[0].Option != option {
			t.Errorf("%s with the label off: applied %+v\n%s", option, answers, out)
		}
	}
}

// landsAt has the next commits made by a clock that says at.
func landsAt(t *testing.T, at string) {
	t.Helper()
	t.Setenv("GIT_AUTHOR_DATE", at)
	t.Setenv("GIT_COMMITTER_DATE", at)
}

// Carrying an answer out lands a commit, on whichever machine, and what a stranger
// writes lands none.
func TestWithNoLedgerAnAnswerOlderThanACommitIsReported(t *testing.T) {
	const before, after = "2020-01-02T03:05:00Z", "2020-01-02T03:15:00Z"
	mergeBase := func(a asked) {
		loopGit(t, a.p.work, "checkout", "--quiet", "--detach", a.p.base)
		writeTestFile(t, a.p.work, "base.go", "package a\n")
		loopGit(t, a.p.work, "add", "base.go")
		loopGit(t, a.p.work, "commit", "--quiet", "-m", "feat: on the base")
		a.p.base = loopGit(t, a.p.work, "rev-parse", "HEAD")
		loopGit(t, a.p.work, "checkout", "--quiet", "feature/x")
		loopGit(t, a.p.work, "merge", "--quiet", "--no-edit", a.p.base)
		a.p.headSHA = loopGit(t, a.p.work, "rev-parse", "HEAD")
		loopGit(t, a.p.work, "push", "--quiet", "--force", "origin", "HEAD:refs/pull/7/head")
	}
	for name, c := range map[string]struct {
		push    func(asked)
		applied bool
	}{
		"nothing pushed":                  {func(asked) {}, true},
		"a push before the answer":        {func(a asked) { landsAt(t, before); a.p.commit(3) }, true},
		"a push after the answer":         {func(a asked) { landsAt(t, after); a.p.commit(3) }, false},
		"a push in the same second":       {func(a asked) { landsAt(t, "2020-01-02T03:10:00Z"); a.p.commit(3) }, false},
		"the base merged after it":        {func(a asked) { landsAt(t, before); a.p.commit(3); landsAt(t, after); mergeBase(a) }, true},
		"a push, then the base merged in": {func(a asked) { landsAt(t, after); a.p.commit(3); mergeBase(a) }, false},
	} {
		a := askedBugAt(t, "2020-01-02T03:00:00Z")
		a.reply("owner", "agtk: defer", 10)
		if err := os.Remove(a.ledgerPath()); err != nil {
			t.Fatal(err)
		}
		c.push(a)
		out := a.apply()
		if !c.applied {
			if !strings.Contains(out, "not applied: "+a.id+" defer: a commit landed") || !strings.Contains(out, "Nothing to apply") || len(a.posts) != 0 {
				t.Errorf("%s: wrote %v\n%s", name, a.posts, out)
			}
			a.reply("owner", "agtk: defer", 20)
			out = a.apply()
		}
		if _, answers := a.phase(); len(answers) != 1 {
			t.Errorf("%s: applied %+v\n%s", name, answers, out)
		}
	}
}

// One of two questions can be answered and carried out before the other is
// answered.
func TestWithNoLedgerOnlyTheAnswerNotCarriedOutIsApplied(t *testing.T) {
	landsAt(t, "2020-01-02T03:00:00Z")
	a := askedAfter(t, func(p prPhase) reviewrun.Finding {
		p.failedRedesign(bug(4, "three"), bug(4, "four"))
		return bug(4, "three")
	})
	a.threads[1].replies = []askReply{{who: "owner", body: "agtk: defer", minute: 1}}
	landsAt(t, "2020-01-02T03:05:00Z")
	a.p.commit(3)
	a.reply("owner", "agtk: defer", 10)
	if err := os.Remove(a.ledgerPath()); err != nil {
		t.Fatal(err)
	}
	out := a.apply()
	carried, due := a.questions()[0].ID, a.questions()[1].ID
	if _, answers := a.phase(); len(answers) != 1 || answers[0].Question != due || !strings.Contains(out, "not applied: "+carried+" defer: a commit landed") {
		t.Errorf("applied %+v, want the answer to %s alone:\n%s", answers, due, out)
	}
}

// A clone that lacks the commits cannot tell, and says what to fetch.
func TestWithNoLedgerACommitThatCannotBeReadIsReported(t *testing.T) {
	a := askedBug(t)
	a.reply("owner", "agtk: defer", 1)
	if err := os.Remove(a.ledgerPath()); err != nil {
		t.Fatal(err)
	}
	a.p.headSHA = strings.Repeat("9", 40)
	if out, err := a.answersWith(true, a.seam()); err == nil || !strings.Contains(err.Error(), "whether the answer to "+a.id+" was carried out is not known: check out the pull request's head") {
		t.Errorf("answers says %v\n%s", err, out)
	}
}

// One question nobody can judge holds back no other answer.
func TestAThreadNotReadWholeHoldsBackNoOtherAnswer(t *testing.T) {
	a := askedAfter(t, func(p prPhase) reviewrun.Finding {
		p.failedRedesign(bug(4, "three"), bug(4, "four"))
		return bug(4, "three")
	})
	a.reply("owner", "agtk: defer", 1)
	a.threads[1].long = true
	out := a.apply()
	if _, answers := a.phase(); len(answers) != 1 || !strings.Contains(out, "refused: ") || len(a.posts) != 0 {
		t.Errorf("applied %+v and wrote %v\n%s", answers, a.posts, out)
	}
}

// Comments on a finding's own thread, however many and whoever wrote them, say
// nothing about an answer.
func TestWithNoLedgerAFindingsThreadTakesNoAnswerBack(t *testing.T) {
	for _, drive := range []func(prPhase) reviewrun.Finding{
		func(p prPhase) reviewrun.Finding { p.failedRedesign(bug(4, "three")); return bug(4, "three") }, rejectedStep,
	} {
		for _, who := range []string{"reader", "agent", appLogin, "x"} {
			a := askedAfter(t, drive)
			option := reviewpost.OptionDefer
			if q := a.questions()[0]; q.Step != "" {
				option = reviewpost.OptionMore
			}
			a.reply("owner", "agtk: "+option, 1)
			a.unreadable = map[string]bool{"x": true}
			for n := range githubapp.CommentsPerThread {
				a.threads[0].replies = append(a.threads[0].replies, askReply{who: who, body: "noted", minute: 2 + n, bot: who == appLogin})
			}
			a.threads[0].long = true
			if err := os.Remove(a.ledgerPath()); err != nil {
				t.Fatal(err)
			}
			out := a.apply()
			if _, answers := a.phase(); len(answers) != 1 || answers[0].Option != option {
				t.Errorf("after comments by %s on the finding's thread %s is not applied: %+v\n%s", who, option, answers, out)
			}
		}
	}
}

func TestAnswersWithNoQuestionAndNoLedgerSaysSo(t *testing.T) {
	p := newPRPhase(t)
	a := asked{newAskNet(p), ""}
	a.unlabelled = false
	if out := a.apply(); !strings.Contains(out, "Nothing to apply") || len(a.posts) != 0 {
		t.Errorf("answers wrote %v, and a label on a pull request with no question is its owner's:\n%s", a.posts, out)
	}
}

// `ask` leaves an unanswered question standing when a later pass leaves its
// finding open again, so the answer on that thread is the answer to the finding.
func TestAnAnswerCountsAfterALaterPassLeftTheFindingAgain(t *testing.T) {
	for _, repliedFirst := range []bool{false, true} {
		a := askedAfter(t, askedInjection)
		if repliedFirst {
			a.reply("owner", "agtk: cleared", 1)
		}
		f, left := injection()
		a.p.commit(3)
		a.p.pass(5, []reviewrun.Finding{f}, left)
		if out, err := a.ask(); err != nil || len(a.questions()) != 1 {
			t.Fatalf("the finding was asked about twice: %v\n%s", err, out)
		}
		if !repliedFirst {
			a.reply("owner", "agtk: cleared", 1)
		}
		out := a.apply()
		if _, answers := a.phase(); len(answers) != 1 || answers[0].Option != "cleared" || answers[0].Question != a.id {
			t.Errorf("replied first: %v: applied %+v:\n%s", repliedFirst, answers, out)
		}
	}
}

// The answers stand when the label cannot be taken off, and the command says so.
func TestALabelThatCannotBeRemovedIsAnError(t *testing.T) {
	a := askedBug(t)
	a.reply("owner", "agtk: defer", 1)
	a.refused = []string{"DELETE /issues/7/labels"}
	out, err := a.answersWith(true, a.seam())
	if err == nil || !strings.Contains(err.Error(), "no question waits for an answer, and agtk:needs-human is still on acme/widgets#7") {
		t.Errorf("a label left on gave %v:\n%s", err, out)
	}
	if _, answers := a.phase(); len(answers) != 1 {
		t.Errorf("the answer was lost: %+v", answers)
	}
}

func TestTheLoopTakesOnlyAPullRequestNumber(t *testing.T) {
	p := newPRPhase(t)
	for number, refused := range map[int]bool{0: true, -1: true, 1: false} {
		env := &Env{Stdin: strings.NewReader(""), Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}, WorkDir: p.work}
		seam := clientSeam{dir: unregistered(t), doer: newAskNet(p), getenv: environment(nil)}
		for name, err := range map[string]error{
			"ask": codeReviewAsk(context.Background(), env, number, seam), "answers": codeReviewAnswers(context.Background(), env, number, true, seam),
		} {
			if err == nil || strings.Contains(err.Error(), "is not a pull request number") != refused {
				t.Errorf("%s of %d gave %v", name, number, err)
			}
		}
	}
}

func TestAQuestionAskedLaterSupersedesAnEarlierOne(t *testing.T) {
	const early, late = "2026-01-02T03:00:00Z", "2026-01-02T04:00:00Z"
	bugAt := func(at, finding string, passes int64) postedQuestion {
		return postedQuestion{ref: reviewpost.QuestionRef{ID: finding + ".1", Finding: finding, Pass: passes, Passes: passes}, thread: githubapp.AnsweredThread{CreatedAt: at}}
	}
	step := func(at, id string, passes int64) postedQuestion {
		return postedQuestion{ref: reviewpost.QuestionRef{ID: id, Step: "pass", Pass: passes + 1, Passes: passes}, thread: githubapp.AnsweredThread{CreatedAt: at}}
	}
	for name, c := range map[string]struct {
		other, asked postedQuestion
		want         bool
	}{
		"the same finding, later":                  {bugAt(late, "a", 3), bugAt(early, "a", 2), true},
		"the same finding, later in a ledger anew": {bugAt(late, "a", 1), bugAt(early, "a", 3), true},
		"the same finding, earlier":                {bugAt(early, "a", 2), bugAt(late, "a", 3), false},
		"another finding, later":                   {bugAt(late, "b", 3), bugAt(early, "a", 2), false},
		"a finding, after a pass more":             {bugAt(late, "a", 3), step(early, "s.1", 2), true},
		"a finding asked beside the step":          {bugAt(late, "a", 2), step(early, "s.1", 2), false},
		"a finding asked before the step":          {bugAt(early, "a", 1), step(late, "s.1", 2), false},
		"a step of a later pass":                   {step(late, "s.2", 3), step(early, "s.1", 2), true},
		"the same step rejected again":             {step(late, "s.2", 2), step(early, "s.1", 2), true},
		"the same step's earlier rejection":        {step(early, "s.1", 2), step(late, "s.2", 2), false},
		"an older step a lost ledger took further": {step(early, "s.1", 3), step(late, "s.2", 0), false},
		"a finding asked in the same second":       {bugAt(early, "a", 3), step(early, "s.1", 2), false},
		"the question itself":                      {step(early, "s.1", 2), step(early, "s.1", 2), false},
	} {
		if got := supersedes(c.other, c.asked); got != c.want {
			t.Errorf("%s: supersedes = %v, want %v", name, got, c.want)
		}
	}
}

// stale is a thread of a question asked before the ledger was begun, under one a
// rewritten history lost.
func stale(ref reviewpost.QuestionRef, reply string) askThread {
	return askThread{path: "a.go", body: reviewpost.QuestionMarker(ref), root: appLogin, last: "owner", at: "2019-01-02T03:00:00Z",
		replies: []askReply{{who: "owner", body: reply, minute: 1}}}
}

// An answer given under a ledger since lost was carried out then or never will
// be: it is not applied to the ledger begun after it, and the owner is asked.
func TestAnAnswerGivenUnderALostLedgerIsNotAppliedAgain(t *testing.T) {
	p := newPRPhase(t)
	f := bug(4, "three")
	p.failedRedesign(f)
	n := newAskNet(p, stale(reviewpost.QuestionRef{ID: f.Fingerprint() + ".9", About: reviewpost.AskBug, Finding: f.Fingerprint(),
		Pass: 9, Passes: 9, Options: []string{"defer", "direct", "stop"}}, "agtk: stop"))
	n.perms = map[string]string{"owner": "admin"}
	if out, err := n.ask(); err != nil || len(n.questions()) != 2 {
		t.Fatalf("an answer from before the ledger silenced the question: %v\n%s", err, out)
	}
	a := asked{n, n.questions()[1].ID}
	if out := a.apply(); !strings.Contains(out, "moved past") {
		t.Errorf("the older answer is not reported:\n%s", out)
	}
	if _, answers := a.phase(); len(answers) != 0 {
		t.Errorf("an answer from before the ledger was applied: %+v", answers)
	}
	a.reply("owner", "agtk: defer", 2)
	a.apply()
	if _, answers := a.phase(); len(answers) != 1 || answers[0].Option != "defer" {
		t.Errorf("the answer to the question asked now was not applied: %+v", answers)
	}
}

// A ledger begun anew counts its passes from 1, so an older question holds more
// of them than the one the owner is asked now.
func TestAStepsAnswerCountsBesideAnOlderQuestionOfMorePasses(t *testing.T) {
	a := askedAfter(t, rejectedStep)
	a.threads = append([]askThread{stale(reviewpost.QuestionRef{ID: "aaaaaaaaaaaa.3", About: reviewpost.AskBug, Finding: "aaaaaaaaaaaa",
		Pass: 3, Passes: 3, Options: []string{"defer", "stop"}}, "thanks")}, a.threads...)
	a.reply("owner", "agtk: more", 2)
	out := a.apply()
	if status, answers := a.phase(); status["next"] != "open" || len(answers) != 1 {
		t.Errorf("the step is %v with %+v:\n%s", status["next"], answers, out)
	}
}

// tenPasses is a question asked after four passes, in a phase whose owner went
// on pushing until it had taken ten.
func tenPasses(t *testing.T) asked {
	t.Helper()
	a := askedAfter(t, func(p prPhase) reviewrun.Finding {
		p.pass(10, nil)
		p.commit(20)
		p.failedRedesign(bug(4, "three"))
		return bug(4, "three")
	})
	for n := range 6 {
		a.p.commit(30 + n)
		a.p.pass(10, nil)
	}
	return a
}

// What a question offers is what the loop can do now, not what it could when it
// was posted: a direction taken with no pass left to carry it out would leave the
// bug and end the loop clean.
func TestAnAnswerIsHeldToWhatTheLoopCanStillDo(t *testing.T) {
	for reply, applied := range map[string]bool{"agtk: direct hold the lock": false, "agtk: defer": true, "": false} {
		a := tenPasses(t)
		if reply != "" {
			a.reply("owner", reply, 1)
		}
		out := a.apply()
		if _, answers := a.phase(); (len(answers) == 1) != applied {
			t.Errorf("%q at ten passes applied %+v:\n%s", reply, answers, out)
		}
		if reply == "agtk: direct hold the lock" && !strings.Contains(out, "the question offers defer, stop, not") {
			t.Errorf("the refusal does not say what is left:\n%s", out)
		}
		if applied {
			continue
		}
		if out, err := a.ask(); err != nil || len(a.questions()) != 2 || !slices.Equal(a.questions()[1].Options, []string{"defer", "stop"}) {
			t.Errorf("%q: the question is not asked again with what is left: %v %+v\n%s", reply, err, a.questions(), out)
		}
	}
}

// An answer the loop can still act on is left for `answers`, though the question
// it is on offers more than the loop can do now.
func TestAReplyTheLoopCanActOnIsNotAskedAgain(t *testing.T) {
	a := tenPasses(t)
	a.reply("owner", "agtk: direct hold the lock", 1)
	a.reply("owner", "agtk: stop", 2)
	if out, err := a.ask(); err != nil || len(a.questions()) != 1 {
		t.Errorf("an answer waiting to be applied was asked for again: %v\n%s", err, out)
	}
}

// A step can be rejected before any finding is recorded, so the App is known by
// the question it posted too, where a token reads the threads.
func TestTheAppIsKnownByItsQuestionWhenNoFindingNamesIt(t *testing.T) {
	a := askedAfter(t, rejectedStep)
	a.threads = a.threads[len(a.threads)-1:]
	a.reply("owner", "agtk: more", 1)
	net := &relayNet{conclusion: "success", next: a.askNet}
	if out, err := askWith(a.p, clientSeam{dir: unregistered(t), doer: net, getenv: environment(relayed())}); err != nil || net.dispatched != "" {
		t.Errorf("the question was asked again: %v\n%s", err, out)
	}
	out, err := a.answersWith(true, a.tokenSeam())
	if status, answers := a.phase(); err != nil || status["next"] != "open" || len(answers) != 1 {
		t.Errorf("the answer left the step %v with %+v: %v\n%s", status["next"], answers, err, out)
	}
}

func TestAnswersSaysWhatFailed(t *testing.T) {
	a := askedBug(t)
	a.reply("owner", "agtk: defer", 1)
	for name, c := range map[string]struct {
		net  askNet
		want string
	}{
		"a merged pull request":   {askNet{state: "closed"}, "acme/widgets#7 is closed: no answer was read"},
		"no pull request":         {askNet{refused: []string{"GET /pulls/7"}}, "403"},
		"threads nobody can read": {askNet{refused: []string{"POST /graphql"}}, "read the answers on acme/widgets#7"},
	} {
		a.state, a.refused = c.net.state, c.net.refused
		if out, err := a.answersWith(true, a.seam()); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s gave %v, want an error that says %q\n%s", name, err, c.want, out)
		}
	}
	a.state, a.refused = "", nil
	a.wantUntouched("a failed read", "")
	if err := codeReviewAnswers(context.Background(), &Env{WorkDir: t.TempDir()}, 7, true, a.seam()); err == nil || !strings.Contains(err.Error(), "locate the repository") {
		t.Errorf("answers outside a repository gave %v", err)
	}
	seam := a.seam()
	seam.getenv, seam.ghToken = environment(nil), func(context.Context) (string, error) { return "", errors.New("no gh") }
	if _, err := a.answersWith(true, seam); err == nil || !strings.Contains(err.Error(), "no question waits for an answer, and agtk:needs-human is still on acme/widgets#7: there is no token to remove it with") {
		t.Errorf("no token to unlabel with gave %v", err)
	}
}

// Past the comments that are read a newer answer may follow, so the ones read
// decide nothing and the question waits.
func TestAThreadNotReadWholeAnswersNothing(t *testing.T) {
	a := askedBug(t)
	for n := range githubapp.CommentsPerThread {
		a.reply("owner", "agtk: defer", n+1)
	}
	a.longThreads = true
	out := a.apply()
	if !strings.Contains(out, "its thread holds more than the 20 comments that are read") {
		t.Errorf("a thread cut short is not reported:\n%s", out)
	}
	a.wantUntouched("a thread cut short", out)
	if out, err := a.ask(); err == nil || len(a.questions()) != 1 {
		t.Errorf("a thread cut short was asked again, or passes for judged: %v\n%s", err, out)
	}
}

// With no ledger to name a finding, two Apps that post findings leave nothing to
// tell the review App by.
func TestWithNoLedgerTwoAppsLeaveNoneToTrust(t *testing.T) {
	post := func(who string) githubapp.AnsweredThread {
		return githubapp.AnsweredThread{ReviewThread: githubapp.ReviewThread{RootBot: true, RootAuthor: who, Body: reviewrun.FingerprintMarker("111111111111")}}
	}
	for want, threads := range map[string][]githubapp.AnsweredThread{
		appLogin: {post(appLogin + "[bot]"), post(appLogin)}, "": {post(appLogin), post("other-app")},
	} {
		if got := loginOfApp(threads, nil); got != want {
			t.Errorf("of %d threads the App is %q, want %q", len(threads), got, want)
		}
	}
	if got := loginOfApp([]githubapp.AnsweredThread{post("other-app")}, map[string]bool{"222222222222": true}); got != "" {
		t.Errorf("an App whose finding the ledger does not hold is taken for the review App: %q", got)
	}
}

func TestWithNoLedgerOnlyTheQuestionAskedLastIsLive(t *testing.T) {
	a := askedBug(t)
	if err := os.Remove(a.ledgerPath()); err != nil {
		t.Fatal(err)
	}
	a.reply("owner", "agtk: stop", 1)
	again := a.threads[len(a.threads)-1]
	again.replies, again.last = nil, appLogin
	again.body = strings.Replace(again.body, "id="+a.id, "id="+a.id+"9", 1)
	other, _ := reviewpost.ParseQuestionMarker(again.body)
	other.ID, other.Finding = "x.1", "222222222222"
	resolved := again
	resolved.resolved, resolved.body = true, reviewpost.QuestionMarker(other)
	a.threads = append(a.threads, again, resolved)
	out := a.apply()
	if !strings.Contains(out, "the loop has asked again since") || !strings.Contains(out, "no answer yet: "+a.id+"9") || strings.Contains(out, "x.1") {
		t.Errorf("answers says:\n%s", out)
	}
	if _, answers := a.phase(); len(answers) != 0 {
		t.Errorf("an answer to a question asked again was applied: %+v", answers)
	}
}

// A clone that has not fetched the commit the questions were asked after has no
// phase to put back.
func TestALedgerIsNotRebuiltOnAnotherHistory(t *testing.T) {
	a := askedBug(t)
	if err := os.Remove(a.ledgerPath()); err != nil {
		t.Fatal(err)
	}
	a.reply("owner", "agtk: stop", 1)
	loopGit(t, a.p.work, "reset", "--quiet", "--hard", a.p.base)
	if out, err := a.answersWith(true, a.seam()); err == nil || !strings.Contains(err.Error(), "the ledger is not rebuilt: ") || !strings.Contains(err.Error(), "check out the pull request's head") {
		t.Errorf("a ledger was rebuilt on another history: %v\n%s", err, out)
	}
}

// With no ledger the options are what the rebuilt one offers, as they are with
// one: the passes taken since the older question count.
func TestAnAnswerIsHeldToWhatTheLoopCanStillDoWithNoLedger(t *testing.T) {
	landsAt(t, "2020-01-02T02:00:00Z")
	a := tenPasses(t)
	first, _ := reviewpost.ParseQuestionMarker(a.threads[1].body)
	later := first
	later.ID, later.Finding, later.Pass, later.Passes, later.Options, later.Chain = "222222222222.10", "222222222222", 10, 10, []string{"defer", "stop"}, nil
	a.reply("owner", "agtk: direct hold the lock", 1)
	a.threads = append(a.threads, askThread{path: "a.go", body: reviewpost.QuestionMarker(later), root: appLogin, last: appLogin})
	if err := os.Remove(a.ledgerPath()); err != nil {
		t.Fatal(err)
	}
	out := a.apply()
	if _, answers := a.phase(); len(answers) != 0 || !strings.Contains(out, "the question offers defer, stop, not") {
		t.Errorf("a direction with no pass left was applied: %+v\n%s", answers, out)
	}
}

// An owner resolves the threads they are done with, and an answer on one is still
// to be applied.
func TestAnAnswerOnAResolvedQuestionIsNotAskedForAgain(t *testing.T) {
	a := askedBug(t)
	a.reply("owner", "agtk: defer", 1)
	a.threads[len(a.threads)-1].resolved = true
	if out, err := a.ask(); err != nil || len(a.questions()) != 1 {
		t.Fatalf("an answered question was asked again: %v\n%s", err, out)
	}
	a.apply()
	if _, answers := a.phase(); len(answers) != 1 {
		t.Errorf("the answer was not applied: %+v", answers)
	}
}

// Anybody can reply on a public pull request. Whoever cannot push neither answers
// for the owner nor takes their answer back.
func TestAReplyFromWhoeverCannotPushChangesNoQuestion(t *testing.T) {
	for name, c := range map[string]struct {
		owner, reader string
		questions     int
		option        string
	}{
		"a refused answer is still asked again": {"agtk: direct hold the lock", "agtk: stop", 2, ""},
		"an answer is not asked for again":      {"agtk: stop", "agtk: direct x", 1, "stop"},
		"a comment is no answer":                {"", "agtk: defer", 2, ""},
	} {
		a := tenPasses(t)
		if c.owner != "" {
			a.reply("owner", c.owner, 1)
		}
		a.reply("reader", c.reader, 2)
		if out, err := a.ask(); err != nil || len(a.questions()) != c.questions {
			t.Errorf("%s: %d questions, want %d: %v\n%s", name, len(a.questions()), c.questions, err, out)
		}
		a.apply()
		if _, answers := a.phase(); (len(answers) == 1) != (c.option != "") || len(answers) == 1 && answers[0].Option != c.option {
			t.Errorf("%s: applied %+v", name, answers)
		}
	}
}

// Without a ledger the questions of one lost to a rewritten history neither end
// the loop begun after it nor stand in its way.
func TestWithNoLedgerOnlyTheNewestLedgersQuestionsAreLive(t *testing.T) {
	for passes, oldLast := range map[int64]bool{1: false, 9: false, 2: true} {
		a := askedBug(t)
		a.reply("owner", "agtk: defer", 2)
		old := stale(reviewpost.QuestionRef{ID: "111111111111.9", About: reviewpost.AskBug, Ledger: "old", Finding: "111111111111", Pass: passes, Passes: passes,
			Reviewed: strings.Repeat("1", 40), Recorded: strings.Repeat("1", 40), Options: []string{"defer", "stop"}}, "agtk: stop")
		// GitHub orders the threads by where they are, not by when they were posted.
		if oldLast {
			a.threads = append(a.threads, old)
		} else {
			a.threads = append([]askThread{old}, a.threads...)
		}
		if err := os.Remove(a.ledgerPath()); err != nil {
			t.Fatal(err)
		}
		out := a.apply()
		if _, answers := a.phase(); len(answers) != 1 || answers[0].Option != "defer" || !strings.Contains(out, "not applied: 111111111111.9 stop: it was asked before") {
			t.Errorf("an old question of %d passes: applied %+v\n%s", passes, answers, out)
		}
	}
}

// The branch was rewritten and no loop has asked since, so there is nothing to
// apply, no question waits, and the loop may start over.
func TestWithNoLedgerNoQuestionOfARewrittenHistoryIsLive(t *testing.T) {
	for _, answered := range []bool{true, false} {
		a := askedBug(t)
		if answered {
			a.reply("owner", "agtk: stop", 1)
		}
		if err := os.Remove(a.ledgerPath()); err != nil {
			t.Fatal(err)
		}
		loopGit(t, a.p.work, "commit", "--quiet", "--amend", "-m", "fix: reworded")
		a.p.headSHA = loopGit(t, a.p.work, "rev-parse", "HEAD")
		loopGit(t, a.p.work, "push", "--quiet", "--force", "origin", "HEAD:refs/pull/7/head")
		n := *a.askNet
		n.p, n.posts, n.unlabelled = a.p, nil, false
		q := asked{&n, a.id}
		if out, err := q.answersWith(false, q.seam()); err != nil || len(n.posts) != 0 {
			t.Errorf("answered: %v: without --apply it wrote %v: %v\n%s", answered, n.posts, err, out)
		}
		out := q.apply()
		if strings.Contains(out, "before the branch's history was rewritten") != answered || !strings.Contains(out, "Nothing to apply") {
			t.Errorf("answered: %v: answers says:\n%s", answered, out)
		}
		if !slices.Equal(n.posts, []string{unlabelled}) {
			t.Errorf("answered: %v: wrote %v, want the label off", answered, n.posts)
		}
	}
}

// The commit a rejected pass began at may be reworded before the owner is asked.
// What was recorded before it still holds, and so does their answer.
func TestWithNoLedgerARejectedPassWhoseStartWasRewordedTakesItsAnswer(t *testing.T) {
	for _, c := range []struct{ option, next string }{{"more", "review"}, {"stop", "stopped"}, {"more, dropped", "review"}} {
		option, dropped := strings.CutSuffix(c.option, ", dropped")
		p := newPRPhase(t)
		p.fix(5, 3, bug(4, "three"))
		writeTestFile(t, p.work, "c.go", "package a\n")
		loopGit(t, p.work, "add", "c.go")
		loopGit(t, p.work, "commit", "--quiet", "-m", "docs: another file")
		rejectedStep(p)
		if dropped {
			loopGit(t, p.work, "reset", "--quiet", "--hard", "HEAD~1")
		} else {
			loopGit(t, p.work, "commit", "--quiet", "--amend", "-m", "fix: reworded")
		}
		p.headSHA = loopGit(t, p.work, "rev-parse", "HEAD")
		loopGit(t, p.work, "push", "--quiet", "--force", "origin", "HEAD:refs/pull/7/head")
		n := newAskNet(p)
		n.perms = map[string]string{"owner": "admin"}
		q, _ := n.asks()
		a := asked{n, q.ID}
		a.reply("owner", "agtk: "+option, 1)
		if err := os.Remove(a.ledgerPath()); err != nil {
			t.Fatal(err)
		}
		out := a.apply()
		status, answers := a.phase()
		if len(answers) != 1 || answers[0].Option != option || status["next"] != c.next {
			t.Errorf("%s was not applied, or leaves %v: %+v\n%s", c.option, status["next"], answers, out)
		}
		// What the pass before it fixed was for the rejected one to read.
		if option == "more" && status["base"] != p.base {
			t.Errorf("after %s the next review reads from %v, want %s", c.option, status["base"], p.base)
		}
	}
}

// A checkout behind the pull request holds what was recorded and not where the
// rejected pass began, which is not a rewritten history.
func TestALedgerIsNotRebuiltBehindThePullRequest(t *testing.T) {
	a := askedAfter(t, func(p prPhase) reviewrun.Finding {
		p.fix(5, 3, bug(4, "three"))
		writeTestFile(t, p.work, "c.go", "package a\n")
		loopGit(t, p.work, "add", "c.go")
		loopGit(t, p.work, "commit", "--quiet", "-m", "docs: another file")
		return rejectedStep(p)
	})
	a.p.headSHA = loopGit(t, a.p.work, "rev-parse", "HEAD")
	loopGit(t, a.p.work, "push", "--quiet", "--force", "origin", "HEAD:refs/pull/7/head")
	n := *a.askNet
	n.p = a.p
	a = asked{&n, a.id}
	a.reply("owner", "agtk: stop", 1)
	if err := os.Remove(a.ledgerPath()); err != nil {
		t.Fatal(err)
	}
	loopGit(t, a.p.work, "reset", "--quiet", "--hard", "HEAD~1")
	if out, err := a.answersWith(true, a.seam()); err == nil || !strings.Contains(err.Error(), "check out the pull request's head") {
		t.Errorf("a ledger was rebuilt behind the pull request: %v\n%s", err, out)
	}
}

// A question GitHub does not let be judged is neither answered nor asked again:
// the owner is still waited on, and the run says it could not tell.
func TestAskSaysWhichQuestionItCouldNotJudge(t *testing.T) {
	for reason, spoil := range map[string]func(asked){
		"whether who replied can push could not be read": func(a asked) { a.unreadable = map[string]bool{"owner": true} },
		"comments that are read":                         func(a asked) { a.longThreads = true },
	} {
		a := askedBug(t)
		a.reply("owner", "agtk: defer", 1)
		spoil(a)
		out, err := a.ask()
		if err == nil || !strings.Contains(err.Error(), a.id) || !strings.Contains(err.Error(), reason) {
			t.Errorf("%s: ask ends with %v", reason, err)
		}
		if !strings.Contains(out, "not judged: "+a.id) || strings.Contains(out, "Nothing to ask") || len(a.questions()) != 1 {
			t.Errorf("%s: %d questions are asked, and ask says:\n%s", reason, len(a.questions()), out)
		}
		if !slices.Contains(a.posts, "token /issues/7/labels") {
			t.Errorf("%s: the pull request is not labelled: %v", reason, a.posts)
		}
	}
}

// One question with no answer and one that cannot be judged both still wait.
func TestAskKeepsTheLabelForAWaitingQuestionBesideOneItCouldNotJudge(t *testing.T) {
	a := askedAfter(t, func(p prPhase) reviewrun.Finding {
		p.failedRedesign(bug(4, "three"), bug(4, "four"))
		return bug(4, "three")
	})
	a.threads[1].long = true
	a.unlabelled = true
	out, err := a.ask()
	if err == nil || !strings.Contains(out, "not judged: ") || !strings.Contains(out, "already asked, no answer yet: ") || strings.Contains(out, "Nothing to ask") {
		t.Errorf("ask ends with %v and says:\n%s", err, out)
	}
	if !slices.Equal(a.posts, []string{"token /issues/7/labels"}) {
		t.Errorf("ask wrote %v, want the label alone", a.posts)
	}
}

// A branch that holds only merges has no commit of its own to carry an answer out.
func TestNoCommitLandedOnABranchWithNoneOfItsOwn(t *testing.T) {
	p := newPRPhase(t)
	landed, err := landedSince(reviewgit.Repo{Dir: p.work}, githubapp.PullRequest{HeadSHA: p.base, BaseSHA: p.base}, "2020-01-02T03:00:00Z")
	if landed || err != nil {
		t.Errorf("landedSince = %v, %v", landed, err)
	}
}

func TestAResolvedThreadTooLongToReadIsAskedAgain(t *testing.T) {
	a := askedBug(t)
	a.reply("owner", "agtk: defer", 1)
	a.longThreads = true
	a.threads[len(a.threads)-1].resolved = true
	if out, err := a.ask(); err != nil || len(a.questions()) != 2 {
		t.Errorf("%d questions are asked: %v\n%s", len(a.questions()), err, out)
	}
}

// The first pass may be rejected and the commit it began at reworded, which loses
// no pass: the owner's answer counts where there is no ledger too.
func TestWithNoLedgerARejectedFirstPassWhoseStartWasRewordedTakesItsAnswer(t *testing.T) {
	for option, next := range map[string]string{"more": "review", "stop": "stopped"} {
		p := newPRPhase(t)
		rejectedStep(p)
		loopGit(t, p.work, "commit", "--quiet", "--amend", "-m", "feat: reworded")
		p.headSHA = loopGit(t, p.work, "rev-parse", "HEAD")
		loopGit(t, p.work, "push", "--quiet", "--force", "origin", "HEAD:refs/pull/7/head")
		n := newAskNet(p)
		n.perms = map[string]string{"owner": "admin"}
		q, body := n.asks()
		if strings.Contains(body, "recorded=") {
			t.Errorf("the question names a commit no pass recorded:\n%s", body)
		}
		a := asked{n, q.ID}
		a.reply("owner", "agtk: "+option, 1)
		if err := os.Remove(a.ledgerPath()); err != nil {
			t.Fatal(err)
		}
		out := a.apply()
		if status, answers := a.phase(); len(answers) != 1 || answers[0].Option != option || status["next"] != next {
			t.Errorf("after %s the phase answers %v with %+v\n%s", option, status["next"], answers, out)
		}
	}
}
