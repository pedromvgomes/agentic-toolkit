package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.pedromvgomes.dev/agentic-toolkit/github"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
	"github.com/pedromvgomes/agentic-toolkit/internal/review"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewapprove"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewrun"
	"github.com/pedromvgomes/agentic-toolkit/internal/triagecheck"
)

// localPhase is work's checkout on the pull request's branch, with its local
// review phase driven through the commands the loop runs.
type localPhase struct {
	t             *testing.T
	work          string
	base, headSHA string
	files         string
}

func newLocalPhase(t *testing.T) *localPhase {
	t.Helper()
	work, base, head := prLoopRepo(t, "feature/x")
	return &localPhase{t: t, work: work, base: base, headSHA: head, files: t.TempDir()}
}

func (l *localPhase) doc(name string, v any) string {
	l.t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		l.t.Fatal(err)
	}
	path := filepath.Join(l.files, name)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		l.t.Fatal(err)
	}
	return path
}

func (l *localPhase) begin(step string) {
	l.t.Helper()
	var errOut bytes.Buffer
	code, err := reviewloop.Begin(reviewloop.Options{Dir: l.work, Stderr: &errOut},
		reviewloop.BeginOptions{Phase: "local", Step: step, Max: reviewloop.DefaultMax})
	if code != 0 || err != nil {
		l.t.Fatalf("begin %s: %d %v\n%s", step, code, err, errOut.String())
	}
}

func (l *localPhase) record(o triagecheck.RecordOptions) int {
	l.t.Helper()
	var errOut bytes.Buffer
	o.Phase = "local"
	code, err := triagecheck.Record(triagecheck.Options{Dir: l.work, Stderr: &errOut}, o)
	if err != nil {
		l.t.Fatalf("record: %v", err)
	}
	l.t.Log(errOut.String())
	return code
}

// report records a pass whose findings document is what `run --json` prints.
func (l *localPhase) report(findings []reviewrun.Finding, entries ...map[string]any) int {
	l.t.Helper()
	return l.record(triagecheck.RecordOptions{Findings: l.doc("review.json", reviewJSON(reviewFor(true, findings...))),
		Report: l.doc("report.json", map[string]any{"entries": entries})})
}

func (l *localPhase) pass(findings []reviewrun.Finding, entries ...map[string]any) {
	l.t.Helper()
	l.begin("pass")
	if code := l.report(findings, entries...); code != 0 {
		l.t.Fatalf("the pass was not recorded: %d", code)
	}
}

// commit rewrites line 4 of a.go, the line the pull request adds, publishes the
// commit as the pull request's head and returns it.
func (l *localPhase) commit(n int) string {
	l.t.Helper()
	writeTestFile(l.t, l.work, "a.go", fmt.Sprintf("package a\n\nfunc one() {}\nfunc inserted() { _ = %d }\nfunc two() {}\n", n))
	loopGit(l.t, l.work, "commit", "--quiet", "-am", "fix: again")
	l.headSHA = loopGit(l.t, l.work, "rev-parse", "HEAD")
	loopGit(l.t, l.work, "push", "--quiet", "--force", "origin", "HEAD:refs/pull/7/head", "HEAD:refs/heads/feature/x")
	return l.headSHA
}

func bug(line int, name string) reviewrun.Finding {
	return reviewrun.Finding{Path: "a.go", StartLine: &line, EndLine: &line, Category: "correctness", Severity: review.SeverityRed,
		Origin: reviewrun.OriginIntroduced, Reviewer: "unified", Issue: name + " is wrong", FailureScenario: "when " + name, Evidence: "quote of " + name}
}

func decided(f reviewrun.Finding, fields map[string]any) map[string]any {
	e := map[string]any{"fingerprint": f.Fingerprint(), "decision": "fix", "outcome": "unfixed", "reason": "the checks failed",
		"reachable_by": "a.go:3", "loses": "the caller loses its answer", "harm": "none", "needs": []any{}}
	for k, v := range fields {
		e[k] = v
	}
	return e
}

var dismissed = map[string]any{"decision": "dismiss", "outcome": "dismissed", "evidence": []string{"a.go:3"}, "reason": "one() guards it"}

// posted is what one run posted: the review and its file-level comments.
type posted struct {
	review githubapp.ReviewPayload
	files  []githubapp.FileComment
}

// comments is the body of every comment posted, by the fingerprint it carries.
func (p posted) comments(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	add := func(body string) {
		_, fp, ok := reviewrun.ParseFingerprintMarker(body)
		if !ok {
			t.Errorf("a posted comment carries no single fingerprint marker:\n%s", body)
		}
		if out[fp] != "" {
			t.Errorf("%s was posted twice", fp)
		}
		out[fp] = body
	}
	for _, c := range p.review.Comments {
		add(c.Body)
	}
	for _, c := range p.files {
		add(c.Body)
	}
	return out
}

// fileCommentCapture answers the file-comment endpoint, refusing every comment
// when refuse is set, and records what it accepted.
type fileCommentCapture struct {
	next   github.Doer
	refuse bool
	files  []githubapp.FileComment
}

func (d *fileCommentCapture) Do(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodPost || !strings.HasSuffix(req.URL.Path, "/pulls/7/comments") {
		return d.next.Do(req)
	}
	var c struct {
		CommitID string `json:"commit_id"`
		Path     string `json:"path"`
		Body     string `json:"body"`
	}
	if err := json.NewDecoder(req.Body).Decode(&c); err != nil {
		return nil, err
	}
	doer := stubDoer{req.URL.Path: `{"id": 5, "html_url": "https://github.test/c/5"}`}
	if d.refuse {
		doer = stubDoer{}
	} else {
		d.files = append(d.files, githubapp.FileComment{CommitID: c.CommitID, Path: c.Path, Body: c.Body})
	}
	return doer.Do(req)
}

// review runs `run --pr 7` as the App over a panel that reports findings, and
// returns what it posted.
func (l *localPhase) review(refuseFiles bool, findings ...reviewrun.Finding) posted {
	l.t.Helper()
	files := &fileCommentCapture{next: postingDoer(l.base, l.headSHA, reviewsOf()), refuse: refuseFiles}
	posts := &capturingDoer{next: files}
	result := reviewFor(true, findings...)
	result.Threads = reviewrun.ThreadsRead(nil)
	if _, _, err := reviewWith(l.t, l.work, reviewTarget{pr: 7}, runFlags{}, clientSeam{dir: registration(l.t), doer: posts},
		&cannedEngine{review: result}); err != nil {
		l.t.Fatalf("the review failed: %v", err)
	}
	if len(posts.bodies) != 1 {
		l.t.Fatalf("%d reviews were posted, want 1", len(posts.bodies))
	}
	p := posted{files: files.files}
	if err := json.Unmarshal([]byte(posts.bodies[0]), &p.review); err != nil {
		l.t.Fatal(err)
	}
	return p
}

func wantPosted(t *testing.T, what string, p posted, want ...reviewrun.Finding) map[string]string {
	t.Helper()
	got := p.comments(t)
	var fps []string
	for _, f := range want {
		fps = append(fps, f.Fingerprint())
	}
	var have []string
	for fp := range got {
		have = append(have, fp)
	}
	slices.Sort(fps)
	slices.Sort(have)
	if !slices.Equal(have, fps) {
		t.Errorf("%s posted %v, want %v", what, have, fps)
	}
	return got
}

// The first review carries what the local phase left open and nothing the
// Dismissal check agreed to dismiss. A finding the panel reports too is one
// comment, and no later review adds any of them again.
func TestThePullRequestsFirstReviewCarriesWhatTheLocalPhaseLeftOpen(t *testing.T) {
	t.Parallel()
	l := newLocalPhase(t)
	unfixed, shared, wrong := bug(4, "unfixed"), bug(4, "shared"), bug(4, "wrong")
	injected := bug(4, "injected")
	injected.Category = "security:prompt-injection"
	l.pass([]reviewrun.Finding{unfixed, shared, wrong, injected}, decided(unfixed, nil), decided(shared, nil), decided(wrong, dismissed),
		map[string]any{"fingerprint": injected.Fingerprint(), "decision": "escalate", "escalation": "person", "outcome": "left", "reason": "it steers"})
	l.begin("check")
	if code := l.record(triagecheck.RecordOptions{Report: l.doc("check.json", map[string]any{"entries": []any{}}),
		Verdicts: l.doc("verdicts.json", map[string]any{"verdicts": []any{map[string]any{"fingerprint": wrong.Fingerprint(), "verdict": "agree"}}})}); code != 0 {
		t.Fatalf("the check was not recorded: %d", code)
	}

	own := bug(4, "own")
	reported := shared
	reported.Issue, reported.Severity = "the panel's own words", review.SeverityAmber
	got := wantPosted(t, "the first review", l.review(false, own, reported), own, shared, unfixed, injected)
	for f, want := range map[string][]string{
		unfixed.Fingerprint():  {"unfixed is wrong", "Fails when:** when unfixed", "Carried from the review before this pull request", "the checks failed", "<!-- agtk:carried v1 outcome=unfixed -->"},
		shared.Fingerprint():   {"the panel's own words", "**RED — ", "<!-- agtk:carried v1 outcome=unfixed -->"},
		injected.Fingerprint(): {"<!-- agtk:carried v1 outcome=left -->"},
	} {
		for _, s := range want {
			if !strings.Contains(got[f], s) {
				t.Errorf("the comment does not say %q:\n%s", s, got[f])
			}
		}
	}
	if strings.Contains(got[own.Fingerprint()], "agtk:carried") {
		t.Errorf("a finding of the panel's own is marked carried:\n%s", got[own.Fingerprint()])
	}

	wantPosted(t, "the second review", l.review(false, own), own)
}

// Every save of a pull request pass reaches the remote with the user's GH_TOKEN
// in git's environment, where a credential helper reads it: the one that opens
// the pass, the one that carries the local findings in and the one that records
// the review, the last two after the panel has run.
func TestEverySaveOfAPullRequestPassHasTheUsersToken(t *testing.T) {
	t.Setenv("GH_TOKEN", "ghp_user")
	l := newLocalPhase(t)
	f := bug(4, "unfixed")
	l.pass([]reviewrun.Finding{f}, decided(f, nil))
	log := filepath.Join(l.files, "pushes")
	hooks := t.TempDir()
	hook := fmt.Sprintf("#!/bin/sh\necho \"token=$GH_TOKEN\" >>'%s'\n", log)
	if err := os.WriteFile(filepath.Join(hooks, "pre-receive"), []byte(hook), 0o700); err != nil { // #nosec G306 -- git runs a hook only when it is executable
		t.Fatal(err)
	}
	loopGit(t, loopGit(t, l.work, "config", "remote.origin.pushurl"), "config", "core.hooksPath", hooks)

	seam := clientSeam{dir: registration(t), doer: postingDoer(l.base, l.headSHA, reviewsOf())}
	if _, stderr, err := loopRunIn(t, l.work, loopRunArgs{pr: 7}, seam, (&cannedEngine{review: reviewFor(true)}).run); err != nil {
		t.Fatalf("the pass failed: %v\n%s", err, stderr)
	}
	got, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Repeat("token=ghp_user\n", 3); string(got) != want {
		t.Errorf("the pushes ran with\n%swant\n%s", got, want)
	}
}

// A review posts what the local phase left open since the one before it, and
// nothing that one posted.
func TestALaterReviewCarriesOnlyWhatWasLeftOpenSince(t *testing.T) {
	t.Parallel()
	l := newLocalPhase(t)
	a, b, landed := bug(4, "first"), bug(4, "second"), bug(4, "landed")
	// A dismissal no check reached is open, and beside a landed fix it lets
	// another pass begin, which a finding left unfixed does not.
	l.begin("pass")
	fixed := decided(landed, map[string]any{"outcome": "fixed", "commit": l.commit(1)})
	if code := l.report([]reviewrun.Finding{a, landed}, decided(a, dismissed), fixed); code != 0 {
		t.Fatalf("the pass was not recorded: %d", code)
	}
	wantPosted(t, "the first review", l.review(false), a)
	l.pass([]reviewrun.Finding{b}, decided(b, nil))
	wantPosted(t, "the second review", l.review(false), b)
	wantPosted(t, "the third review", l.review(false))
}

// A machine holding no registration posts through the relay, and hands over the
// same findings once.
func TestARelayedFirstReviewCarriesTheLocalFindingsOnce(t *testing.T) {
	t.Parallel()
	l := newLocalPhase(t)
	f := bug(4, "unfixed")
	l.pass([]reviewrun.Finding{f}, decided(f, nil))
	run := func() string {
		net := &relayNet{conclusion: "success", next: prDoer(l.base, l.headSHA, reviewsOf(), noThreads)}
		_, _, err := reviewWith(t, l.work, reviewTarget{pr: 7}, runFlags{},
			clientSeam{dir: unregistered(t), doer: net, getenv: environment(relayed())}, &cannedEngine{review: reviewFor(true)})
		if err != nil {
			t.Fatal(err)
		}
		return relayInputs(t, net)["payload"]
	}
	if first := run(); !strings.Contains(first, f.Fingerprint()) {
		t.Errorf("the relayed first review does not carry %s:\n%s", f.Fingerprint(), first)
	}
	if second := run(); strings.Contains(second, f.Fingerprint()) {
		t.Errorf("the relayed second review carries %s again:\n%s", f.Fingerprint(), second)
	}
}

// A finding is handed over by the review that puts it on the pull request: one
// that posts nothing, reaches no verdict or loses a comment leaves it for the
// next.
func TestLocalFindingsStayUntilAReviewPostsThem(t *testing.T) {
	t.Parallel()
	l := newLocalPhase(t)
	f := bug(5, "unfixed")
	l.pass([]reviewrun.Finding{f}, decided(f, nil))
	seam := clientSeam{dir: registration(t), doer: postingDoer(l.base, l.headSHA, reviewsOf())}
	_, out, err := reviewWith(t, l.work, reviewTarget{pr: 7}, runFlags{noPost: true}, seam, &cannedEngine{review: reviewFor(true)})
	if err != nil || !strings.Contains(out, f.Fingerprint()) {
		t.Errorf("a run that posts nothing does not show the carried finding: %v\n%s", err, out)
	}
	if _, _, err := reviewWith(t, l.work, reviewTarget{pr: 7}, runFlags{}, seam, &cannedEngine{review: reviewFor(false)}); err == nil {
		t.Fatal("a review with no verdict succeeded")
	}
	l.review(true)
	wantPosted(t, "the review after three that did not post it", l.review(false), f)
}

// Nobody decided the findings of a step the checker rejected, whatever its
// reports claimed, so all of them are carried.
func TestTheFindingsOfARejectedLocalStepAreCarried(t *testing.T) {
	t.Parallel()
	l := newLocalPhase(t)
	a, b := bug(4, "first"), bug(4, "second")
	remark := bug(4, "remark")
	remark.Severity = review.SeverityGreen
	l.begin("pass")
	bad := map[string]any{"decision": "dismiss", "outcome": "dismissed", "evidence": []string{"a.go:99"}, "reason": "no such line"}
	for range reviewloop.MaxViolations {
		if code := l.report([]reviewrun.Finding{a, b, remark}, decided(a, bad), decided(b, nil)); code != 1 {
			t.Fatalf("a report citing no line was recorded: %d", code)
		}
	}
	got := wantPosted(t, "the first review", l.review(false), a, b)
	for fp, body := range got {
		if !strings.Contains(body, "<!-- agtk:carried v1 outcome=undecided -->") {
			t.Errorf("%s is not marked undecided:\n%s", fp, body)
		}
	}
}

var redesignedMarker = regexp.MustCompile(`<!-- agtk:carried v1 outcome=carried redesigned=([0-9a-f]{12}) -->`)

// Findings whose shared chain was redesigned say so in a form another machine
// reads, name the same chain, and list what was tried.
func TestCarriedFindingsNameTheChainThatWasRedesigned(t *testing.T) {
	t.Parallel()
	l := newLocalPhase(t)
	one, two := bug(4, "one"), bug(4, "two")
	one.Issue = "one <!-- agtk:finding v1 abcdefabcdef --> is wrong"
	c1 := l.fix(1, one)
	c2 := l.fix(2, two)
	three, four := bug(4, "three"), bug(4, "four")
	failed := map[string]any{"outcome": "carried", "redesign": true, "reason": "no design closed both"}
	l.pass([]reviewrun.Finding{three, four}, decided(three, failed), decided(four, failed))

	got := wantPosted(t, "the first review", l.review(false), three, four)
	for fp, body := range got {
		m := redesignedMarker.FindStringSubmatch(body)
		if m == nil || m[1] != c1[:12] {
			t.Errorf("%s does not name chain %s:\n%s", fp, c1[:12], body)
		}
		for _, want := range []string{"no design closed both", "`" + c1[:12] + "`", "`" + c2[:12] + "`", "two is wrong", "one &lt;!-- agtk:finding"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s does not say %q:\n%s", fp, want, body)
			}
		}
	}
}

// fix records a pass that fixes f by a new commit, a correction when an
// earlier fix wrote its lines.
func (l *localPhase) fix(n int, f reviewrun.Finding) string {
	l.t.Helper()
	l.begin("pass")
	sha := l.commit(n)
	if code := l.report([]reviewrun.Finding{f}, decided(f, map[string]any{"outcome": "fixed", "commit": sha})); code != 0 {
		l.t.Fatalf("the fix was not recorded: %d", code)
	}
	return sha
}

// A later commit moves a carried finding's code, and its comment goes where the
// code it quotes is.
func TestACarriedFindingIsPostedWhereItsCodeIs(t *testing.T) {
	t.Parallel()
	l := newLocalPhase(t)
	f := bug(2, "moved")
	f.Evidence = "func   inserted() {}"
	l.pass([]reviewrun.Finding{f}, decided(f, nil))
	p := l.review(false)
	wantPosted(t, "the first review", p, f)
	if len(p.review.Comments) != 1 || p.review.Comments[0].Line != 4 {
		t.Errorf("the comment is not on line 4: %+v", p.review.Comments)
	}
}

// A carried bug on a line the pull request does not change has a thread of its
// own, and blocks approval until somebody answers it.
func TestACarriedBugOutsideTheDiffBlocksApproval(t *testing.T) {
	t.Parallel()
	l := newLocalPhase(t)
	f := bug(5, "outside")
	l.pass([]reviewrun.Finding{f}, decided(f, nil))
	p := l.review(false)
	if len(p.files) != 1 || len(p.review.Comments) != 0 {
		t.Fatalf("the finding was not posted against its file: %+v", p)
	}
	refusals := reviewapprove.Check(reviewapprove.Inputs{Number: 7, Head: l.headSHA, Floor: review.SeverityAmber,
		Reviews: []github.SubmittedReview{{ByViewer: true, CommitSHA: l.headSHA, Body: p.review.Body}},
		Threads: []github.AnsweredThread{{ReviewThread: github.ReviewThread{Path: "a.go", Resolved: true, ByViewer: true, Body: p.files[0].Body}}}})
	if len(refusals) != 1 || !strings.Contains(refusals[0].Missing, f.Fingerprint()) {
		t.Errorf("approval over a resolved, unanswered carried bug is refused with %+v, want its finding alone", refusals)
	}
}

// A ledger that cannot vouch for the branch adds nothing, and the run says so
// rather than passing the pull request off as clean.
func TestALostLocalLedgerIsReported(t *testing.T) {
	t.Parallel()
	l := newLocalPhase(t)
	f := bug(4, "unfixed")
	l.pass([]reviewrun.Finding{f}, decided(f, nil))
	loopGit(t, l.work, "commit", "--quiet", "--amend", "-m", "head, reworded")
	l.headSHA = loopGit(t, l.work, "rev-parse", "HEAD")
	loopGit(t, l.work, "push", "--quiet", "--force", "origin", "HEAD:refs/pull/7/head", "HEAD:refs/heads/feature/x")
	var errOut bytes.Buffer
	env := &Env{Stdin: strings.NewReader(""), Stdout: &bytes.Buffer{}, Stderr: &errOut, WorkDir: l.work}
	if _, err := reviewChange(context.Background(), env, reviewTarget{pr: 7}, runFlags{noPost: true},
		clientSeam{dir: registration(t), doer: postingDoer(l.base, l.headSHA, reviewsOf())}, (&cannedEngine{review: reviewFor(true)}).run); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(errOut.String(), "the local review's ledger of feature/x is lost") {
		t.Errorf("the lost ledger was not reported: %q", errOut.String())
	}
}

// A finding whose own words the ledger does not hold cannot be posted under its
// fingerprint, so it is named instead.
func TestAFindingTheLedgerHoldsNoWordsOfIsNamed(t *testing.T) {
	t.Parallel()
	l := newLocalPhase(t)
	f := bug(4, "unfixed")
	l.pass([]reviewrun.Finding{f}, decided(f, nil))
	ledger := storedLedger(t, l.work, "local")
	delete(ledger["entries"].([]any)[0].(map[string]any), "finding")
	raw, err := json.Marshal(ledger)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ledgerOf(t, l.work, "local"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	var errOut bytes.Buffer
	target := &pullRequestTarget{pr: github.PullRequest{Number: 7, HeadRef: "feature/x", HeadSHA: l.headSHA}}
	got, _, err := carriedFindings(&Env{Stderr: &errOut}, l.work, target)
	if err != nil || len(got) != 0 || !strings.Contains(errOut.String(), f.Fingerprint()) {
		t.Errorf("a finding with no words gave %v, %v and said %q", got, err, errOut.String())
	}
}

// carries is what carriedFindings gives for l's branch, and what it said.
func (l *localPhase) carries(fork bool) ([]reviewrun.Finding, string) {
	l.t.Helper()
	var errOut bytes.Buffer
	got, _, err := carriedFindings(&Env{Stderr: &errOut}, l.work,
		&pullRequestTarget{pr: github.PullRequest{Number: 7, HeadRef: "feature/x", HeadSHA: l.headSHA, Fork: fork}})
	if err != nil {
		l.t.Fatal(err)
	}
	return got, errOut.String()
}

// A fork's author names its branch, and what the local review of a branch of
// that name found here is not theirs to read.
func TestAForksPullRequestIsGivenNoLocalFinding(t *testing.T) {
	t.Parallel()
	l := newLocalPhase(t)
	f := bug(4, "unfixed")
	l.pass([]reviewrun.Finding{f}, decided(f, nil))
	if got, _ := l.carries(false); len(got) != 1 {
		t.Fatalf("the branch's own pull request carries %v", got)
	}
	if got, _ := l.carries(true); len(got) != 0 {
		t.Errorf("a fork's pull request carries %v", got)
	}
}

// A ledger whose first pass was never recorded is held to the history by where
// that pass began, so a branch made anew under the same name carries none of it.
func TestAnUnrecordedPassOfAnotherHistoryIsLost(t *testing.T) {
	t.Parallel()
	l := newLocalPhase(t)
	f := bug(4, "first")
	l.begin("pass")
	bad := decided(f, map[string]any{"decision": "dismiss", "outcome": "dismissed", "evidence": []string{"a.go:99"}, "reason": "no such line"})
	if code := l.report([]reviewrun.Finding{f}, bad); code != 1 {
		t.Fatalf("a report citing no line was recorded: %d", code)
	}
	if got, _ := l.carries(false); len(got) != 1 {
		t.Fatalf("the rejected pass carries %v", got)
	}
	loopGit(t, l.work, "commit", "--quiet", "--amend", "-m", "head, reworded")
	l.headSHA = loopGit(t, l.work, "rev-parse", "HEAD")
	if got, said := l.carries(false); len(got) != 0 || !strings.Contains(said, "is lost") {
		t.Errorf("another history carries %v and said %q", got, said)
	}
}

// A pass whose review was recorded and whose findings no report ever named holds
// only their fingerprints, and each is named rather than dropped.
func TestTheFindingsOfAnUnreportedPassAreNamed(t *testing.T) {
	t.Parallel()
	l := newLocalPhase(t)
	f := bug(4, "never triaged")
	l.begin("pass")
	ledger := storedLedger(t, l.work, "local")
	ledger["open"].(map[string]any)["reviewed"] = map[string]any{"head": l.headSHA, "at": "t", "available": true, "already_reviewed": false,
		"cost_usd": 0, "scope": "", "fingerprints": []any{f.Fingerprint()}}
	raw, err := json.Marshal(ledger)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ledgerOf(t, l.work, "local"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, said := l.carries(false); len(got) != 0 || !strings.Contains(said, f.Fingerprint()) {
		t.Errorf("a finding nobody triaged gave %v and said %q", got, said)
	}
}

// A carried finding keeps what its validator answered, and one nobody validated
// is given no verdict.
func TestACarriedFindingKeepsItsVerdict(t *testing.T) {
	t.Parallel()
	for _, verdict := range []*reviewrun.Verdict{nil, {Verdict: "confirmed", Severity: reviewrun.SeverityRed, Reason: "it runs"}} {
		f := bug(4, "unfixed")
		f.Severity, f.Verdict = reviewrun.SeverityRed, verdict
		raw, err := json.Marshal(findingRow(f))
		if err != nil {
			t.Fatal(err)
		}
		var row map[string]any
		if err := json.Unmarshal(raw, &row); err != nil {
			t.Fatal(err)
		}
		got, err := findingOf(reviewloop.OpenFinding{Fingerprint: f.Fingerprint(), Outcome: reviewloop.OpenCarried, Finding: row})
		if err != nil || !reflect.DeepEqual(got.Verdict, verdict) {
			t.Errorf("a finding with verdict %+v is carried with %+v: %v", verdict, got.Verdict, err)
		}
	}
}

// Only a review that carried findings hands the local phase over, so what a
// later local pass leaves open is still carried.
func TestAReviewThatCarriedNothingHandsNothingOver(t *testing.T) {
	t.Parallel()
	l := newLocalPhase(t)
	l.pass(nil, []map[string]any{}...)
	wantPosted(t, "the review of a clean branch", l.review(false))
	l.commit(1)
	f := bug(4, "found later")
	l.pass([]reviewrun.Finding{f}, decided(f, nil))
	if got, said := l.carries(false); len(got) != 1 {
		t.Errorf("a finding left open after a review that carried none gives %v, and said %q", got, said)
	}
}

func TestAHandOverThatFailsIsReported(t *testing.T) {
	t.Parallel()
	l := newLocalPhase(t)
	f := bug(4, "unfixed")
	l.pass([]reviewrun.Finding{f}, decided(f, nil))
	target := &pullRequestTarget{pr: github.PullRequest{Number: 7, HeadRef: "feature/x", HeadSHA: l.headSHA}}
	for ref, warns := range map[string]bool{"feature/x": false, "feature/gone": true} {
		var errOut bytes.Buffer
		target.pr.HeadRef = ref
		handOver(&Env{Stderr: &errOut}, l.work, target, nil)
		if strings.Contains(errOut.String(), "the next review may add them again") != warns {
			t.Errorf("handing %s over said %q", ref, errOut.String())
		}
	}
}

// The findings of recorded passes stand though the pass opened after them began
// at a commit since rewritten, and so does what that pass's review reported.
func TestARewrittenOpenPassLosesNoRecordedFinding(t *testing.T) {
	t.Parallel()
	l := newLocalPhase(t)
	for n, name := range []string{"one", "two"} {
		l.begin("pass")
		if code := l.report([]reviewrun.Finding{bug(4, name)}, decided(bug(4, name), map[string]any{"outcome": "fixed", "commit": l.commit(n + 1)})); code != 0 {
			t.Fatalf("the fix was not recorded: %d", code)
		}
	}
	f := bug(4, "three")
	l.pass([]reviewrun.Finding{f}, decided(f, map[string]any{"outcome": "carried", "redesign": true, "reason": "no design closed both"}))
	writeTestFile(t, l.work, "c.go", "package a\n")
	loopGit(t, l.work, "add", "c.go")
	loopGit(t, l.work, "commit", "--quiet", "-m", "docs: another file")
	l.begin("pass")
	held := storedLedger(t, l.work, "local")
	held["open"].(map[string]any)["reviewed"] = map[string]any{"head": l.headSHA, "at": "t", "available": true, "already_reviewed": false,
		"cost_usd": 0, "scope": "", "fingerprints": []any{"999999999999"}}
	raw, err := json.Marshal(held)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ledgerOf(t, l.work, "local"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	loopGit(t, l.work, "commit", "--quiet", "--amend", "-m", "fix: reworded")
	l.headSHA = loopGit(t, l.work, "rev-parse", "HEAD")
	if got, said := l.carries(false); len(got) != 1 || got[0].Fingerprint() != f.Fingerprint() || !strings.Contains(said, "999999999999") {
		t.Errorf("the recorded finding is not carried, or the open pass's not named: %v, and said %q", got, said)
	}
	handOver(&Env{Stderr: &bytes.Buffer{}}, l.work, &pullRequestTarget{pr: github.PullRequest{Number: 7, HeadRef: "feature/x", HeadSHA: l.headSHA}}, nil)
	if storedLedger(t, l.work, "local")["open"] == nil {
		t.Error("handing the findings over closed the open pass")
	}
}
