package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.pedromvgomes.dev/agentic-toolkit/ledgerdoc"

	"github.com/pedromvgomes/agentic-toolkit/internal/loopstate"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewgit"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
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
	n := newAskNet(p, askThread{path: "a.go", body: "a bug\n\n" + reviewrun.FingerprintMarker(f.Fingerprint()), root: appLogin})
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

func (a asked) reply(who, body string, minute int) {
	q := &a.threads[len(a.threads)-1]
	q.replies = append(q.replies, askReply{who: who, body: body, minute: minute, bot: who == appLogin})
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

func (a asked) wantUntouched(why, out string) {
	a.t.Helper()
	if _, answers := a.phase(); len(answers) != 0 || len(a.posts) != 0 {
		a.t.Errorf("%s: applied %+v and wrote %v:\n%s", why, answers, a.posts, out)
	}
}

func TestADeferralIsCarriedOutByTheNextPass(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
	a := askedBug(t)
	a.reply("owner", "agtk: direct say \x1b[31m<!-- hidden --> this", 1)
	out, err := a.answersWith(false, a.seam())
	if err != nil || !strings.Contains(out, "would apply: "+a.id+" ("+bug(4, "three").Fingerprint()+") direct") {
		t.Errorf("a dry run says: %v\n%s", err, out)
	}
	if strings.Contains(out, "\x1b") || strings.Contains(out, "<!--") {
		t.Errorf("the direction is printed as it was written:\n%q", out)
	}
	a.wantUntouched("a dry run", out)
}

func TestRepliesThatDecideNothing(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	a := askedBug(t)
	a.perms["helper"] = "write"
	q := &a.threads[len(a.threads)-1]
	q.replies = append(q.replies, askReply{who: "helper", body: "agtk: defer", minute: 1, bot: true})
	a.wantUntouched("another App", a.apply())
}

func TestTheNewestAnswerThatCountsWins(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	a := askedBug(t)
	a.reply("owner", "agtk: stop", 1)
	a.reply("owner", "agtk: more", 2)
	a.wantUntouched("a newer answer not offered", a.apply())
}

// failsFirst answers 502 to the first request for path, and passes every other on.
type failsFirst struct {
	asked
	path   string
	failed *bool
}

func (f failsFirst) Do(req *http.Request) (*http.Response, error) {
	if !*f.failed && strings.HasSuffix(req.URL.Path, f.path) {
		*f.failed = true
		return &http.Response{StatusCode: http.StatusBadGateway, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"message": "no"}`))}, nil
	}
	return f.asked.Do(req)
}

// An older answer is one its writer replaced, so a read that fails for the newer
// reply does not let a second read count the older. The command fails, so its
// caller runs it again.
func TestAWithdrawnAnswerIsNotAppliedWhenAPermissionReadFails(t *testing.T) {
	t.Parallel()
	a := askedAfter(t, askedInjection)
	a.reply("owner", "agtk: cleared", 1)
	a.reply("owner", "agtk: stop", 2)
	seam := a.seam()
	failed := false
	seam.doer = failsFirst{a, "/collaborators/owner/permission", &failed}
	out, err := a.answersWith(true, seam)
	if err == nil || !strings.Contains(err.Error(), a.id) || !failed || !strings.Contains(out, "no answer yet: "+a.id) {
		t.Errorf("failed %v, %v:\n%s", failed, err, out)
	}
	a.wantUntouched("a failed permission read", out)
}

func TestATokenAloneAppliesAnAnswer(t *testing.T) {
	t.Parallel()
	a := askedBug(t)
	a.reply("owner", "agtk: defer", 1)
	out, err := a.answersWith(true, a.tokenSeam())
	if _, answers := a.phase(); err != nil || len(answers) != 1 {
		t.Errorf("a token applied %+v: %v\n%s", answers, err, out)
	}
}

func TestApplyingAnAnswerTwiceChangesNothing(t *testing.T) {
	t.Parallel()
	a := askedBug(t)
	a.reply("owner", "agtk: defer", 1)
	a.apply()
	before := storedLedger(t, a.p.work, "pr")
	a.reply("owner", "agtk: stop", 2)
	a.posts = nil
	out := a.apply()
	if !slices.Equal(a.posts, []string{unlabelled}) || strings.Contains(out, "Nothing to apply") {
		t.Errorf("a second run does not take a label left behind off: %v\n%s", a.posts, out)
	}
	if !reflect.DeepEqual(before, storedLedger(t, a.p.work, "pr")) || !strings.Contains(out, "already applied") {
		t.Errorf("a second run changed the ledger or did not say so:\n%s", out)
	}
}

// The label says a person is waited for, so it stays while one question is
// unanswered, and the phase waits with it.
func TestTheLabelStaysWhileAQuestionWaits(t *testing.T) {
	t.Parallel()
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

// Anybody can write any number of replies, so a command reads an account's access
// once however many of them it wrote, and the next command reads it again.
func TestAnswersReadsEachAccountsAccessOnce(t *testing.T) {
	t.Parallel()
	a := askedAfter(t, func(p prPhase) reviewrun.Finding {
		p.failedRedesign(bug(4, "three"), bug(4, "four"))
		return bug(4, "three")
	})
	for _, n := range []int{1, len(a.threads) - 1} {
		a.threads[n].replies = []askReply{{who: "reader", body: "agtk: stop", minute: 1}, {who: "reader", body: "agtk: stop", minute: 2}}
	}
	reads := 0
	a.after = func(call string) {
		if call == "GET /collaborators/reader/permission" {
			reads++
		}
	}
	if out := a.apply(); reads != 1 || strings.Count(out, "reader cannot push") != 4 {
		t.Errorf("four replies on two questions cost %d reads:\n%s", reads, out)
	}
	a.perms["reader"] = "write"
	if out := a.apply(); reads != 2 || !strings.Contains(out, "stop, by reader") {
		t.Errorf("the next command made %d reads in all and does not see the access given since:\n%s", reads, out)
	}
}

func TestAnswersRefusesAnotherBranch(t *testing.T) {
	t.Parallel()
	a := askedBug(t)
	loopGit(t, a.p.work, "checkout", "--quiet", "-b", "other")
	if out, err := a.answersWith(true, a.seam()); err == nil || !strings.Contains(err.Error(), "feature/x") {
		t.Errorf("answers ran on another branch: %v\n%s", err, out)
	}
}

// `ask` leaves an unanswered question standing when a later pass leaves its
// finding open again, so the answer on that thread is the answer to the finding.
func TestAnAnswerCountsAfterALaterPassLeftTheFindingAgain(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
		if out, err := a.ask(); err != nil || len(a.questions()) != 1 {
			t.Errorf("%q: a question that waits is asked again: %v %+v\n%s", reply, err, a.questions(), out)
		}
	}
}

func TestAnswersSaysWhatFailed(t *testing.T) {
	t.Parallel()
	a := askedBug(t)
	a.reply("owner", "agtk: defer", 1)
	for name, c := range map[string]struct {
		net  askNet
		want string
	}{
		"a merged pull request":   {askNet{state: "closed"}, "acme/widgets#7 is closed: no answer was read"},
		"no pull request":         {askNet{refused: []string{"GET /pulls/7"}}, "403"},
		"threads nobody can read": {askNet{refused: []string{"GET /pulls/7/comments"}}, "read the answers on acme/widgets#7"},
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

// A reply whose author's access GitHub does not give is listed, and may be the
// owner's newest decision. Its question waits and the command fails until that access
// is read or a newer reply decides.
func TestAReplyThatCannotBeConfirmedKeepsItsQuestionWaiting(t *testing.T) {
	t.Parallel()
	a := askedBug(t)
	a.unreadable = map[string]bool{"agent": true}
	a.reply("owner", "agtk: defer", 1)
	a.reply("agent", "agtk: stop", 2)
	const listed = "whether agent can push to the repository could not be read: https://github.test/c/agent-"
	for _, apply := range []bool{false, true} {
		out, err := a.answersWith(apply, a.seam())
		if err == nil || !strings.Contains(err.Error(), a.id) || !strings.Contains(out, listed+"2") || !strings.Contains(out, "no answer yet: "+a.id) {
			t.Errorf("apply %v: answers says %v:\n%s", apply, err, out)
		}
	}
	a.wantUntouched("an unconfirmed reply", "")
	a.unreadable = nil
	out := a.apply()
	if _, answers := a.phase(); len(answers) != 1 || answers[0].Option != "stop" || answers[0].By != "agent" {
		t.Errorf("once the access is read, applied %+v:\n%s", answers, out)
	}

	b := askedBug(t)
	b.unreadable = map[string]bool{"agent": true}
	b.reply("agent", "agtk: stop", 1)
	b.reply("owner", "agtk: defer", 2)
	out = b.apply()
	if _, answers := b.phase(); len(answers) != 1 || answers[0].Option != "defer" {
		t.Errorf("a newer answer applied %+v:\n%s", answers, out)
	}
}

// A question that cannot be judged does not hold back the answer to another.
func TestAnAnswerIsAppliedBesideAReplyThatCannotBeConfirmed(t *testing.T) {
	t.Parallel()
	a := askedAfter(t, func(p prPhase) reviewrun.Finding {
		p.failedRedesign(bug(4, "three"), bug(4, "four"))
		return bug(4, "three")
	})
	a.unreadable = map[string]bool{"agent": true}
	a.threads[1].replies = []askReply{{who: "owner", body: "agtk: defer", minute: 1}}
	a.threads[2].replies = []askReply{{who: "agent", body: "agtk: defer", minute: 2}}
	out, err := a.answersWith(true, a.seam())
	if err == nil || !strings.Contains(err.Error(), a.questions()[1].ID) {
		t.Errorf("answers gave %v:\n%s", err, out)
	}
	if _, answers := a.phase(); len(answers) != 1 || answers[0].Question != a.id || len(a.posts) != 0 {
		t.Errorf("applied %+v and wrote %v:\n%s", answers, a.posts, out)
	}
}

// A ledger that is not saved does not hide the access that could not be read, which
// fails the next run as well.
func TestALedgerThatIsNotSavedStillReportsTheUnreadAccess(t *testing.T) {
	t.Parallel()
	a := askedAfter(t, func(p prPhase) reviewrun.Finding {
		p.failedRedesign(bug(4, "three"), bug(4, "four"))
		return bug(4, "three")
	})
	a.unreadable = map[string]bool{"agent": true}
	a.threads[1].replies = []askReply{{who: "owner", body: "agtk: defer", minute: 1}}
	a.threads[2].replies = []askReply{{who: "agent", body: "agtk: defer", minute: 2}}
	store := loopstate.Open(reviewgit.Repo{Dir: a.p.otherMachine()})
	a.after = func(call string) {
		if call != "GET /pulls/7/comments" {
			return
		}
		a.after = nil
		data, _, err := store.Read("feature/x")
		if err == nil {
			err = store.Write("feature/x", append(data, '\n'))
		}
		if err != nil {
			t.Error(err)
		}
	}
	out, err := a.answersWith(true, a.seam())
	if err == nil || !strings.Contains(err.Error(), "no answer was applied: ") || !strings.Contains(err.Error(), "whether agent can push") {
		t.Errorf("answers gave %v:\n%s", err, out)
	}
	a.wantUntouched("a ledger that is not saved", out)
}

// Anybody can talk on a public pull request, so an answer may be far down its
// thread and past the first page of comments.
func TestAnAnswerIsFoundHoweverLongItsThread(t *testing.T) {
	t.Parallel()
	a := askedBug(t)
	for n := range 120 {
		a.reply("stranger", "agtk: stop, says number "+strings.Repeat("i", n), n%60)
	}
	a.reply("owner", "agtk: defer", 59)
	a.reply("stranger", "noted", 59)
	out := a.apply()
	if _, answers := a.phase(); len(answers) != 1 || answers[0].Option != "defer" || answers[0].By != "owner" {
		t.Errorf("applied %+v:\n%s", answers, out)
	}
}

// The ledger names the question's thread, so a thread that quotes the question
// answers nothing, whoever wrote it.
func TestAThreadTheLedgerDoesNotNameAnswersNothing(t *testing.T) {
	t.Parallel()
	a := askedBug(t)
	copied := a.threads[len(a.threads)-1]
	copied.id, copied.replies = 0, []askReply{{who: "owner", body: "agtk: stop", minute: 1}}
	forged := copied
	forged.root = "mallory"
	a.threads = append(a.threads, forged, copied)
	for _, seam := range []clientSeam{a.seam(), a.tokenSeam()} {
		out, err := a.answersWith(true, seam)
		if err != nil || !strings.Contains(out, "no answer yet: "+a.id) {
			t.Errorf("answers says %v:\n%s", err, out)
		}
		a.wantUntouched("a copied question", out)
	}
}

// Every clone reads the question another one asked, and the answer it applied.
func TestOneCloneAsksAndAnotherAppliesTheAnswer(t *testing.T) {
	t.Parallel()
	a := askedBug(t)
	a.reply("owner", "agtk: defer", 1)
	here, other := a.p.work, *a.p.localPhase
	other.work = a.p.otherMachine()
	a.p = prPhase{&other}
	a.apply()
	a.p.work = here
	if status, answers := a.phase(); status["next"] != "review" || len(answers) != 1 || answers[0].URL != "https://github.test/c/owner-1" {
		t.Errorf("the clone that asked reads %v with %+v", status["next"], answers)
	}
	if out := a.apply(); !strings.Contains(out, "already applied: "+a.id) {
		t.Errorf("the clone that asked applies it again:\n%s", out)
	}
}

// The label is a signal to people: a pull request nobody labelled, or whose label
// somebody took off, asks and answers the same.
func TestNothingReadsTheLabelToKnowWhatWaits(t *testing.T) {
	t.Parallel()
	a := askedBug(t)
	var read []string
	a.after = func(call string) {
		if strings.Contains(call, "/labels") && strings.HasPrefix(call, "GET") || strings.Contains(call, "/issues/7") && !strings.HasPrefix(call, "DELETE") {
			read = append(read, call)
		}
	}
	if out := a.apply(); !strings.Contains(out, "no answer yet: ") {
		t.Errorf("the question no longer waits:\n%s", out)
	}
	a.reply("owner", "agtk: defer", 1)
	a.apply()
	if _, answers := a.phase(); len(answers) != 1 || len(read) != 0 {
		t.Errorf("applied %+v and read %v", answers, read)
	}
}

// A question the loop leaves no decision on waits for nobody, answered or not.
func TestAQuestionTheLoopMovedPastIsClosed(t *testing.T) {
	t.Parallel()
	for name, run := range map[string]func(asked) (string, error){
		"answers": func(a asked) (string, error) { return a.answersWith(true, a.seam()) },
		"ask":     func(a asked) (string, error) { return a.ask() },
	} {
		p := newPRPhase(t)
		p.pass(5, nil)
		n := newAskNet(p)
		ledger, _, err := reviewloop.Load(p.work, "pr")
		if err != nil {
			t.Fatal(err)
		}
		ledger.Ask(reviewloop.Question{Finding: "111111111111", Pass: 1, Options: []string{"defer", "stop"}})
		if err := ledger.Save(); err != nil {
			t.Fatal(err)
		}
		out, err := run(asked{n, ""})
		if got := storedQuestions(t, p.work); err != nil || len(got) != 1 || !got[0].Closed || !strings.Contains(out, "Nothing to ") {
			t.Errorf("%s leaves %+v: %v\n%s", name, got, err, out)
		}
		if want := map[string][]string{"answers": {unlabelled}}[name]; !slices.Equal(n.posts, want) {
			t.Errorf("%s wrote %v, want %v", name, n.posts, want)
		}
	}
}

// A reply on a thread offering a step the loop does not have is applied to
// nothing, so the command that closes the question says so.
func TestAnOfferForNoStepIsWithdrawnOutLoud(t *testing.T) {
	t.Parallel()
	for name, run := range map[string]func(asked) (string, error){
		"answers": func(a asked) (string, error) { return a.answersWith(true, a.seam()) },
		"ask":     func(a asked) (string, error) { return a.ask() },
	} {
		p := newPRPhase(t)
		p.pass(5, nil)
		n := newAskNet(p)
		ledger, _, err := reviewloop.Load(p.work, "pr")
		if err != nil {
			t.Fatal(err)
		}
		q := ledger.Ask(reviewloop.Question{Step: "cap", Pass: 1, Options: []string{"more", "stop"}})
		q.Thread, q.Bot = 99, appLogin
		ledger.SetQuestion(q)
		if err := ledger.Save(); err != nil {
			t.Fatal(err)
		}
		out, err := run(asked{n, q.ID})
		if got := storedQuestions(t, p.work); err != nil || len(got) != 1 || !got[0].Closed {
			t.Errorf("%s leaves %+v: %v\n%s", name, got, err, out)
		}
		wantIn(t, out, "the offer on thread 99 takes no answer, and no reply on it is applied", "agtk code-review loop raise --phase pr --max <n>")
	}
}

// A pull request whose loop asked nothing keeps a label somebody else put on it, and
// a question on no thread still waits.
func TestTheLabelComesOffOnlyOnceEveryQuestionIsSettled(t *testing.T) {
	t.Parallel()
	p := newPRPhase(t)
	p.pass(5, nil)
	quiet := asked{newAskNet(p), ""}
	if out := quiet.apply(); len(quiet.posts) != 0 || !strings.Contains(out, "Nothing to apply") {
		t.Errorf("with no question answers wrote %v\n%s", quiet.posts, out)
	}
	a := askedBug(t)
	a.threads = nil
	if out := a.apply(); len(a.posts) != 0 || !strings.Contains(out, "is on no thread: run `agtk code-review ask --pr 7`") {
		t.Errorf("a question on no thread wrote %v\n%s", a.posts, out)
	}
}

// An owner who stops the loop is asked nothing more, whatever else was open.
func TestAStopSettlesTheOtherQuestionsToo(t *testing.T) {
	t.Parallel()
	a := askedAfter(t, func(p prPhase) reviewrun.Finding {
		p.failedRedesign(bug(4, "three"), bug(4, "four"))
		return bug(4, "three")
	})
	a.threads[1].replies = []askReply{{who: "owner", body: "agtk: stop", minute: 1}}
	out := a.apply()
	for _, q := range storedQuestions(t, a.p.work) {
		if !q.Closed {
			t.Errorf("after a stop %+v waits:\n%s", q, out)
		}
	}
	if !slices.Equal(a.posts, []string{unlabelled}) {
		t.Errorf("answers wrote %v", a.posts)
	}
}

// A deferral edits nothing, so the pass that records it is all it takes: the commits
// of the fixes that did not work stay.
func TestADeferralAtTheCapTakesOnePassAndNoCommit(t *testing.T) {
	t.Parallel()
	f := bug(4, "stuck")
	a := askedAfter(t, func(p prPhase) reviewrun.Finding {
		p.fix(2, 1, bug(4, "one"))
		p.pass(2, []reviewrun.Finding{f}, decided(f, nil))
		return f
	})
	before := loopGit(t, a.p.work, "ls-remote", "origin", "refs/heads/feature/x")
	a.reply("owner", "agtk: defer", 1)
	a.apply()
	status, _ := a.phase()
	if status["next"] != "review" || ledgerdoc.AsInt(status["max"]) != 3 || loopGit(t, a.p.work, "ls-remote", "origin", "refs/heads/feature/x") != before {
		t.Errorf("a deferral after 2 of 2 passes leaves %v of %v", status["next"], status["max"])
	}
}

// A step begin opened whose start was amended away holds no refused report, and
// is asked about all the same; `more` drops it.
func TestAStrandedStepIsAskedAboutAndMoreDropsIt(t *testing.T) {
	t.Parallel()
	a := askedAfter(t, func(p prPhase) reviewrun.Finding {
		p.pass(5, nil)
		p.commit(1)
		p.begin(5)
		loopGit(p.t, p.work, "commit", "--quiet", "--amend", "-m", "reworded")
		p.headSHA = loopGit(p.t, p.work, "rev-parse", "HEAD")
		loopGit(p.t, p.work, "push", "--quiet", "--force", "origin", "HEAD:refs/pull/7/head", "HEAD:refs/heads/feature/x")
		return bug(4, "none")
	})
	wantIn(t, a.threads[len(a.threads)-1].body, "so the commits it made cannot be accounted for",
		"- `agtk: more`: the step is dropped, and the loop goes on from the last one it recorded.\n")
	a.reply("owner", "agtk: more", 1)
	a.apply()
	if status, _ := a.phase(); status["next"] != "review" {
		t.Errorf("after more the phase is %v", status["next"])
	}
}
