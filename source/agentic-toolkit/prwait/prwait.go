// Package prwait watches one pull request until a poll reaches a verdict:
// clean, something needing action, a question only the owner can answer, the
// head moving, the pull request closing, no checks registered on the head, the
// cap running out, or GitHub not answering.
//
// It reads and decides, and nothing else. Every read goes through Reader,
// which a token's github.ReadClient satisfies; nothing here writes to
// GitHub, and time passes only through Clock, so a test runs the whole wait
// without sleeping.
//
// Wait polls and sleeps until a verdict. A caller with a schedule of its own calls
// Poll instead, which makes one poll and never sleeps, and keeps the State it
// returns, as JSON when it has to, for the next one.
//
// ReadHead is no part of a wait: it reads the head's checks and threads once, reaches no
// verdict, and returns an error wherever it could not read them all.
//
// # What one poll reads
//
// The pull request (its head commit and state), the GitHub Actions workflow
// runs, the check runs and the combined commit status of that head, the
// conversation's comments, and the review threads. The viewer, the account whose
// last word answers a thread, is Options.Viewer. When that is empty it is the
// account the token belongs to, whose login is read once, on the first poll that
// gets as far as the head's checks, and kept for the rest of the wait.
//
// # Superseded GitHub Actions workflow runs
//
// Every pull_request event, an edit of the description included, starts a
// new workflow run on the same head, each a check suite of its own. When a
// workflow's concurrency cancels the older run, the older run's cancelled and
// failed check runs stay on the head beside the newer run's, often under
// other names: a matrix job cancelled before it expanded is named with its
// unexpanded expression. So only the newest run of each workflow, per
// triggering event, is judged; the check runs of every other run of it are
// left out. A run that concluded skipped ran no job, so it ranks below every run
// that did not: it is the newest only when every run of that workflow and event
// concluded skipped. Among the rest, newest is the latest CreatedAt, and the
// higher run ID between two created in the same second. A re-run attempt keeps
// its run's CreatedAt, so re-running an older run does not make it the newest.
// A push and a pull_request run of one workflow are both judged: neither
// supersedes the other. A check run in a suite no workflow run owns, from any App other than
// GitHub Actions, is judged as it is.
//
// The GitHub Actions workflow runs are read before the check runs. A run that starts
// between the two reads is then missing from the first, and its check runs
// are judged as they are, beside the run it supersedes, rather than leaving
// that workflow with nothing judged. The newest run of a workflow with no
// check runs on the head, one still queued or one that failed before any
// job started, is bare: it is judged by its own status and conclusion.
//
// A token GitHub refuses the GitHub Actions workflow runs, one without
// actions: read, reads no runs: every check run is judged as it is, and the wait polls as usual.
//
// # What a poll decides
//
//   - Closed: the pull request is not open. Decided before anything else.
//   - Head moved: the head differs from the one the first poll saw. The
//     caller runs the wait again for the new head, which is what restarts the
//     cap on every push.
//   - Action needed: a judged check run or bare GitHub Actions workflow run completed with
//     any conclusion other than success, neutral or skipped; a commit status is failure or error, or a
//     state GitHub does not document; or a review thread is waiting. It is
//     decided only once nothing is still running (Options.FailFast decides it
//     at once): a running check can supersede the failure, and the fix a
//     failure calls for can answer the thread. lydite/referral waits for a
//     person and never counts as running, and the placeholder of a head with
//     no checks does not either.
//   - Question open: Options.Questions names a question of the review loop that
//     waits for the owner, and nothing needs action. It is decided once nothing
//     is still running, as action needed is.
//   - No checks: the head has no check runs and no statuses on a second
//     judged poll. One empty poll is pending, because CI registers its checks
//     a moment after a push; a head still bare a poll interval later has no
//     CI that is going to report on it, and waiting out the cap on it would
//     report nothing more.
//   - Pending: a judged check run or bare GitHub Actions workflow run has not completed, a
//     commit status other than lydite/referral is pending, lydite/referral is
//     pending and Options.WaitForReferral is set, or the head has no check
//     runs and no statuses on the first judged poll.
//   - Cap reached: the cap passed with something still pending. Every pending
//     item and every failure seen on the last poll is named.
//   - Clean: none of the above. lydite/referral is the one status allowed to
//     stay pending unless Options.WaitForReferral is set: it waits for a human
//     to clear a referral, not for anything still running, and a clean verdict
//     reports it.
//
// # Review threads
//
// A resolved thread is done. An unresolved thread is answered when its latest
// comment was written by the viewer, and waiting otherwise: somebody else spoke
// last, so the next word is the viewer's.
// A bare `<slug>` login counts as the App's `<slug>[bot]` only when GitHub
// types its author a bot, since a user can hold the slug as their login.
// Outdated threads follow the same rule, since GitHub's own
// conversation-resolution rule counts them too. A thread whose latest author
// is a deleted account is waiting: nobody can say it was answered.
//
// A thread lydite opened on a surviving mutant, whose opening comment and
// latest comment are both by `<Options.LyditeApp>[bot]` or the bare
// `<Options.LyditeApp>` GraphQL names that bot by, typed a bot, is neither waiting
// nor answered: it is left out of the thread judgement. lydite fails its own
// check while the mutant survives and deletes the comment once it is killed,
// so the check decides: pending while lydite runs, action needed through the
// failing check, clean once the check passes. A thread anybody else
// opened, or anybody else spoke last on, is judged as above, so copying
// lydite's text into a comment does not hide it.
//
// A thread that asks an Owner question of the review loop is never waiting: the
// session cannot answer it. The loop's own state (Options.Questions) says which
// threads those are and which questions are open, and nothing written on the pull
// request does: a thread that only carries a question's marker is judged as any
// other, whoever opened it. An open question is reported whatever was replied on
// its thread and whether or not that is resolved. The thread of one that is closed
// counts as answered, waiting for a person to resolve it.
//
// Only a person resolves a thread, so an answered thread stays unresolved
// until one does. It is reported as a count beside the verdict and never
// holds the wait: counting it as waiting would make every pull request with
// an answered conversation need action on every poll.
//
// # The lydite comment
//
// lydite reports per head through the head's check runs and commit statuses,
// and those are what decide every verdict. Its `<!-- lydite:results -->`
// comment is read only as detail: it names neither the head it describes nor
// when that head was pushed, so it cannot say whether it is current. See
// ParseLydite for the format it is read against and when it is marked
// possibly stale.
//
// A comment is lydite's only when its author's login is exactly
// `<Options.LyditeApp>[bot]`, compared without case. Any other GitHub App,
// and github-actions[bot] from any GitHub Actions workflow, can post a comment opening with
// the marker; one from any other author is ignored and gives no detail, so a
// forged comment cannot hand a session rows to fix.
//
// # Read failures
//
// A poll whose reads fail is no verdict: the next poll tries again. Three
// consecutive failed polls end the wait as could-not-read. The loop's state is
// one of the reads: state that cannot be read never says there is no question.
package prwait

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.pedromvgomes.dev/agentic-toolkit/github"
)

// Reader is every read a poll makes. A token's github.ReadClient
// satisfies it, and nothing in it writes.
type Reader interface {
	ReadPullRequest(ctx context.Context, number int) (github.PullRequest, error)
	ReadWorkflowRuns(ctx context.Context, sha string) ([]github.WorkflowRun, error)
	ReadCheckRuns(ctx context.Context, sha string) ([]github.CheckRun, error)
	ReadCommitStatuses(ctx context.Context, sha string) (github.CombinedStatus, error)
	ReadIssueComments(ctx context.Context, number int) ([]github.IssueComment, error)
	ReadReviewThreads(ctx context.Context, number int) ([]github.ReviewThread, error)
	// ReadViewer is the login of the account the token belongs to.
	ReadViewer(ctx context.Context) (string, error)
}

// Clock is where the wait reads the time and waits between polls.
type Clock interface {
	Now() time.Time
	// Sleep returns after d, or with ctx's error when ctx ends first.
	Sleep(ctx context.Context, d time.Duration) error
}

// RealClock is the process's own clock.
type RealClock struct{}

// Now returns the current time.
func (RealClock) Now() time.Time { return time.Now() }

// Sleep waits d, or until ctx ends.
func (RealClock) Sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Verdict is how a wait ended.
type Verdict string

const (
	Clean        Verdict = "clean"
	ActionNeeded Verdict = "action-needed"
	CapReached   Verdict = "cap-reached"
	HeadMoved    Verdict = "head-moved"
	Closed       Verdict = "closed"
	CouldNotRead Verdict = "could-not-read"
	NoChecks     Verdict = "no-checks"
	QuestionOpen Verdict = "question-open"
)

// The exit code each verdict ends `agtk pr wait` with. 1 is the code of a
// command that never started waiting: a malformed pull request reference, or
// an argument rejected before polling. 2
// is never a verdict: agtk exits 2 for a usage error — a flag or argument-count
// error — on every command, so action needed is 8 and a mistyped flag cannot
// read as a failure to fix.
const (
	ExitClean        = 0
	ExitActionNeeded = 8
	ExitCapReached   = 3
	ExitHeadMoved    = 4
	ExitClosed       = 5
	ExitCouldNotRead = 6
	ExitNoChecks     = 7
	ExitQuestionOpen = 9
)

// ExitCode is the exit code v ends the command with.
func (v Verdict) ExitCode() int {
	switch v {
	case Clean:
		return ExitClean
	case ActionNeeded:
		return ExitActionNeeded
	case CapReached:
		return ExitCapReached
	case HeadMoved:
		return ExitHeadMoved
	case Closed:
		return ExitClosed
	case NoChecks:
		return ExitNoChecks
	case QuestionOpen:
		return ExitQuestionOpen
	}
	return ExitCouldNotRead
}

// MaxConsecutiveReadFailures is how many polls in a row may fail to read
// before the wait ends as could-not-read.
const MaxConsecutiveReadFailures = 3

// MaxEmptyPolls is how many judged polls may find the head with no check
// runs and no statuses before the wait ends as no-checks.
const MaxEmptyPolls = 2

// Options configures one wait.
type Options struct {
	// Number is the pull request's number.
	Number int
	// Poll is the wait between polls, and Cap the time after the wait
	// started past which a poll that is still pending ends it.
	Poll time.Duration
	Cap  time.Duration
	// Clock is RealClock when nil.
	Clock Clock
	// Viewer is the login whose last word answers a thread: `<slug>[bot]` for an
	// App, whose installation token GitHub refuses GET /user. A bare slug is a
	// user's login and never the App's. The account the token belongs to, read from
	// GitHub, when empty.
	Viewer string
	// LyditeApp is the slug of the GitHub App that writes lydite's results
	// comment and its mutant threads; only a comment by `<LyditeApp>[bot]` is
	// read, and only a thread wholly by that account, named `<LyditeApp>[bot]`
	// or `<LyditeApp>` on an account typed a bot, is left out of the thread judgement. DefaultLyditeApp
	// when empty.
	LyditeApp string
	// Questions reads the Owner questions of the pull request's review loop, on
	// every poll. The loop asked none when it is nil.
	Questions func(github.PullRequest) ([]Question, error)
	// FailFast ends the wait on the first poll that finds a failure, a
	// waiting thread or an open question, with checks still running. Left
	// unset, each is judged only once nothing is pending: a check still
	// running can supersede the failure, and a thread can be answered by
	// the fix the failure calls for.
	FailFast bool
	// WaitForReferral holds the wait while lydite/referral is pending, until
	// a human clears it or the cap passes. Left unset, a pending referral is
	// reported beside a clean verdict and never held.
	WaitForReferral bool
	// Progress, when set, is called once after every poll, including the
	// one that ends the wait.
	Progress func(PollReport)
}

// Question is an Owner question of the review loop.
type Question struct {
	// Thread is the ReviewThread.ID of its thread, and zero while it has none.
	Thread int64
	// Open reports that the loop waits for its answer.
	Open bool
}

// PollReport is one poll's outcome, for a progress line.
type PollReport struct {
	Poll           int
	Pending        int
	Failing        int
	WaitingThreads int
	// Questions counts the open Owner questions.
	Questions int
	// AnsweredThreads counts the unresolved threads the viewer spoke last on, and
	// the Owner questions that are not open.
	AnsweredThreads int
	// ReadErr is set when the poll's reads failed and nothing was judged.
	ReadErr error
	// Ended is Closed when the poll found the pull request not open, and
	// HeadMoved when it found a head other than the watched one; the head's
	// checks were then not judged. It is empty on every other poll.
	Ended Verdict
	// State is the pull request's state, set when Ended is Closed.
	State string
	// NewHeadSHA is the head found in place of the watched one, set when
	// Ended is HeadMoved.
	NewHeadSHA string
}

// Item is one check run or commit status the verdict names.
type Item struct {
	// Kind is "check-run", "status", "workflow-run" for the newest run of a
	// GitHub Actions workflow with no check runs on the head, or "none" for the placeholder
	// that stands for a head with nothing registered on it.
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	State string `json:"state"`
	URL   string `json:"url"`
}

// Thread is one review thread that is waiting, or that asks an open question.
type Thread struct {
	Path     string `json:"path"`
	Outdated bool   `json:"outdated"`
	// Excerpt is the first line of the thread's opening comment, past a marker it
	// opens with, cut to excerptLimit runes.
	Excerpt string `json:"excerpt"`
}

// Result is how a wait ended and what it saw on its last judged poll.
type Result struct {
	Verdict Verdict `json:"verdict"`
	// HeadSHA is the head the wait watched; NewHeadSHA is the one it moved
	// to, set only when Verdict is HeadMoved.
	HeadSHA    string `json:"head_sha"`
	NewHeadSHA string `json:"new_head_sha"`
	// State is the pull request's state as GitHub last reported it.
	State          string        `json:"state"`
	Polls          int           `json:"polls"`
	Elapsed        time.Duration `json:"elapsed"`
	Failing        []Item        `json:"failing"`
	Pending        []Item        `json:"pending"`
	WaitingThreads []Thread      `json:"waiting_threads"`
	// Questions are the open Owner questions, which are never among
	// WaitingThreads: only the owner can answer one.
	Questions []Thread `json:"questions"`
	// AnsweredUnresolved counts the unresolved threads whose latest comment
	// the viewer wrote, and the Owner questions that are not open:
	// answered, and waiting on a person to resolve them.
	AnsweredUnresolved int `json:"answered_unresolved"`
	// Viewer is the login whose last word answers a thread, empty until a poll
	// has needed it.
	Viewer string `json:"viewer"`
	// ReferralPending reports that lydite/referral was pending on the head.
	ReferralPending bool `json:"referral_pending"`
	// Lydite is the lydite comment's detail, set on an action-needed verdict,
	// on a cap-reached one whose last good poll found a failure, and on a
	// clean one with a referral pending, when such a comment exists.
	Lydite *LyditeDetail `json:"lydite"`
	// Err is the last read failure, set when Verdict is CouldNotRead. JSON holds
	// its text, under "error".
	Err error `json:"-"`
}

// referralContext is the one commit status a clean head may leave pending.
const referralContext = "lydite/referral"

// MarshalJSON writes Err as its text.
func (r Result) MarshalJSON() ([]byte, error) {
	out := resultJSON{plainResult: plainResult(r)}
	if r.Err != nil {
		out.Error = r.Err.Error()
	}
	return json.Marshal(out)
}

// UnmarshalJSON reads what MarshalJSON wrote. Err has the text of the one written,
// and matches no other error.
func (r *Result) UnmarshalJSON(data []byte) error {
	var in resultJSON
	if err := json.Unmarshal(data, &in); err != nil {
		return err
	}
	*r = Result(in.plainResult)
	if in.Error != "" {
		r.Err = errors.New(in.Error)
	}
	return nil
}

// plainResult is Result without its methods, and resultJSON its JSON form.
type plainResult Result

type resultJSON struct {
	plainResult
	Error string `json:"error,omitempty"`
}

// Wait polls the pull request until a poll reaches a verdict.
func Wait(ctx context.Context, reader Reader, opts Options) Result {
	if opts.Clock == nil {
		opts.Clock = RealClock{}
	}
	s := NewState(opts.Clock.Now())
	for {
		var verdict Verdict
		s, verdict = Poll(ctx, reader, s, opts)
		if verdict != "" {
			return s.Result
		}
		if err := opts.Clock.Sleep(ctx, min(opts.Poll, opts.Cap-s.Result.Elapsed)); err != nil {
			s.Result.Err = err
			s.Result.Verdict = CouldNotRead
			s.Result.Elapsed = opts.Clock.Now().Sub(s.Start)
			return s.Result
		}
	}
}

// Poll makes one poll of the wait s is the state of: it reads the pull request once
// and returns the state the next poll takes, with the verdict, which is empty while
// the wait goes on. It never sleeps, and leaves s as it was.
//
// opts are the same on every poll of a wait, and its Poll is not read. A wait that
// reached a verdict is over, so another one begins with NewState. A failed read is no
// verdict until MaxConsecutiveReadFailures in a row, or until ctx has ended, and then
// it is CouldNotRead: a caller that is shutting down keeps s, and polls again later.
func Poll(ctx context.Context, reader Reader, s State, opts Options) (State, Verdict) {
	clock := opts.Clock
	if clock == nil {
		clock = RealClock{}
	}
	obs := observation{viewer: cmp.Or(opts.Viewer, s.Result.Viewer)}
	obs.poll, obs.err = read(ctx, reader, opts, s.Result.HeadSHA, &obs.viewer)
	obs.cancelled = ctx.Err() != nil
	now := clock.Now()
	s, verdict := step(s, obs, now, opts)
	s.Result.Verdict = verdict
	s.Result.Elapsed = now.Sub(s.Start)
	if opts.Progress != nil {
		opts.Progress(s.report)
	}
	return s, verdict
}

// State is what a wait carries from one poll to the next. It holds everything the
// next poll needs when it is written as JSON and read back.
type State struct {
	// Result is the result so far; its Verdict is empty until the wait ends.
	Result Result `json:"result"`
	// Start is when the wait started, which its cap is counted from.
	Start time.Time `json:"start"`
	// LyditeRunningAt is the last time a poll saw lydite still running on the
	// head, zero when none did.
	LyditeRunningAt time.Time `json:"lydite_running_at"`
	// CapLydite is the lydite detail of the last good poll when it found a
	// failure: what a cap reached on a later, failed read still reports.
	CapLydite *LyditeDetail `json:"cap_lydite"`
	// Failures counts the polls in a row whose reads failed, and EmptyPolls the
	// judged ones in a row that found nothing registered on the head.
	Failures   int `json:"failures"`
	EmptyPolls int `json:"empty_polls"`
	// report is the last poll's outcome, which no later poll reads.
	report PollReport
}

// NewState is the state of a wait that starts at start and has made no poll.
func NewState(start time.Time) State {
	return State{
		Start:  start,
		Result: Result{Failing: []Item{}, Pending: []Item{}, WaitingThreads: []Thread{}, Questions: []Thread{}},
	}
}

// observation is what one poll saw.
type observation struct {
	poll polled
	// viewer is the login whose last word answers a thread, empty until it has
	// been read.
	viewer string
	// err is the poll's read failure; poll is empty when it is set.
	err error
	// cancelled reports that the wait's context has ended.
	cancelled bool
}

// step folds one poll, seen at now, into the wait's state, and decides the
// verdict; it is empty while the wait goes on. It reads nothing but its
// arguments.
func step(s State, obs observation, now time.Time, opts Options) (State, Verdict) {
	s.Result.Polls++
	s.Result.Viewer = obs.viewer
	s.report = PollReport{Poll: s.Result.Polls}
	if obs.err != nil {
		s.Failures++
		s.Result.Err = obs.err
		s.report.ReadErr = obs.err
		if s.Failures >= MaxConsecutiveReadFailures || obs.cancelled {
			return s, CouldNotRead
		}
	} else if verdict := s.take(obs.poll, now, opts); verdict != "" {
		return s, verdict
	}
	if now.Sub(s.Start) >= opts.Cap {
		s.Result.Lydite = s.CapLydite
		return s, CapReached
	}
	return s, ""
}

// take judges a poll whose reads succeeded.
func (s *State) take(poll polled, now time.Time, opts Options) Verdict {
	s.Result.State = poll.pr.State
	switch {
	case poll.pr.State != "open":
		s.report.Ended, s.report.State = Closed, poll.pr.State
		return Closed
	case s.Result.HeadSHA == "":
		s.Result.HeadSHA = poll.pr.HeadSHA
	case poll.pr.HeadSHA != s.Result.HeadSHA:
		s.Result.NewHeadSHA = poll.pr.HeadSHA
		s.report.Ended, s.report.NewHeadSHA = HeadMoved, poll.pr.HeadSHA
		return HeadMoved
	}
	s.Failures = 0
	s.Result.Err = nil
	lyditeApp := cmp.Or(opts.LyditeApp, DefaultLyditeApp)
	j := judge(poll, s.Result.Viewer, func(t github.ReviewThread) bool { return lyditeThread(t, lyditeApp) }, opts)
	s.Result.Failing, s.Result.Pending, s.Result.WaitingThreads, s.Result.ReferralPending = j.failing, j.pending, j.waiting, j.referral
	s.Result.AnsweredUnresolved, s.Result.Questions = j.answered, j.questions
	if j.lyditeRunning {
		s.LyditeRunningAt = now
	}
	s.CapLydite = nil
	if len(j.failing) > 0 {
		s.CapLydite = lyditeDetail(poll.comments, lyditeApp, s.LyditeRunningAt)
	}
	if j.empty {
		s.EmptyPolls++
	} else {
		s.EmptyPolls = 0
	}
	s.report = PollReport{
		Poll: s.Result.Polls, Pending: len(j.pending), Failing: len(j.failing),
		WaitingThreads: len(j.waiting), AnsweredThreads: j.answered, Questions: len(j.questions),
	}
	switch {
	case (len(j.failing) > 0 || len(j.waiting) > 0) && (opts.FailFast || j.settled()):
		s.Result.Lydite = lyditeDetail(poll.comments, lyditeApp, s.LyditeRunningAt)
		return ActionNeeded
	// A head just pushed has no checks yet, and one that fails is work
	// that comes before the question.
	case len(j.questions) > 0 && (opts.FailFast || j.settled()) && (!j.empty || s.EmptyPolls >= MaxEmptyPolls):
		return QuestionOpen
	case s.EmptyPolls >= MaxEmptyPolls:
		return NoChecks
	case len(j.pending) == 0:
		if j.referral {
			s.Result.Lydite = lyditeDetail(poll.comments, lyditeApp, s.LyditeRunningAt)
		}
		return Clean
	}
	return ""
}

// polled is everything one poll read.
type polled struct {
	pr        github.PullRequest
	workflows []github.WorkflowRun
	runs      []github.CheckRun
	statuses  github.CombinedStatus
	comments  []github.IssueComment
	threads   []github.ReviewThread
	questions []Question
}

// read makes one poll's reads. The head's checks are read only once the pull
// request is known to be open and on the head being watched: a closed pull
// request or a moved head is a verdict with no need of them. The viewer is
// read while *viewer is empty, and a failure to read it fails the poll: a
// thread cannot be judged answered or waiting without it.
func read(ctx context.Context, reader Reader, opts Options, watched string, viewer *string) (polled, error) {
	var p polled
	var err error
	number := opts.Number
	if p.pr, err = reader.ReadPullRequest(ctx, number); err != nil {
		return polled{}, fmt.Errorf("read pull request %d: %w", number, err)
	}
	if p.pr.State != "open" || (watched != "" && p.pr.HeadSHA != watched) {
		return p, nil
	}
	if *viewer == "" {
		login, err := reader.ReadViewer(ctx)
		if err != nil {
			return polled{}, fmt.Errorf("read the account the token belongs to: %w", err)
		}
		if login == "" {
			return polled{}, errors.New("GitHub reported no login for the account the token belongs to")
		}
		*viewer = login
	}
	switch p.workflows, err = reader.ReadWorkflowRuns(ctx, p.pr.HeadSHA); {
	case errors.Is(err, github.ErrForbidden):
		p.workflows = nil
	case err != nil:
		return polled{}, fmt.Errorf("read the GitHub Actions workflow runs on %s: %w", p.pr.HeadSHA, err)
	}
	if p.runs, err = reader.ReadCheckRuns(ctx, p.pr.HeadSHA); err != nil {
		return polled{}, fmt.Errorf("read the check runs on %s: %w", p.pr.HeadSHA, err)
	}
	if p.statuses, err = reader.ReadCommitStatuses(ctx, p.pr.HeadSHA); err != nil {
		return polled{}, fmt.Errorf("read the commit statuses on %s: %w", p.pr.HeadSHA, err)
	}
	if p.comments, err = reader.ReadIssueComments(ctx, number); err != nil {
		return polled{}, fmt.Errorf("read the comments on pull request %d: %w", number, err)
	}
	if p.threads, err = reader.ReadReviewThreads(ctx, number); err != nil {
		return polled{}, fmt.Errorf("read the review threads on pull request %d: %w", number, err)
	}
	if opts.Questions != nil {
		if p.questions, err = opts.Questions(p.pr); err != nil {
			return polled{}, fmt.Errorf("read the questions of pull request %d's review loop: %w", number, err)
		}
	}
	return p, nil
}

// judgement is one poll's reading of the head.
type judgement struct {
	failing, pending []Item
	waiting          []Thread
	// questions are the open Owner questions.
	questions []Thread
	// answered counts the unresolved threads the viewer spoke last on, and the
	// Owner questions that are not open.
	answered int
	// empty reports a head with no check runs and no statuses at all.
	empty    bool
	referral bool
	// lyditeRunning reports a lydite check or status, other than
	// lydite/referral, still running on the head.
	lyditeRunning bool
}

// passingConclusions are the check run conclusions a clean head may carry.
var passingConclusions = map[string]bool{"success": true, "neutral": true, "skipped": true}

// judge reads one poll. A thread lyditeOwn accepts is neither waiting nor answered.
func judge(p polled, viewer string, lyditeOwn func(github.ReviewThread) bool, opts Options) judgement {
	j := judgement{failing: []Item{}, pending: []Item{}, waiting: []Thread{}, questions: []Thread{}}
	runs, bare := current(p.runs, p.workflows)
	for _, run := range runs {
		url := run.HTMLURL
		if url == "" {
			url = run.DetailsURL
		}
		j.judgeRun("check-run", run.Name, run.Status, run.Conclusion, url)
	}
	for _, run := range bare {
		j.judgeRun("workflow-run", run.Name, run.Status, run.Conclusion, run.HTMLURL)
	}
	for _, status := range p.statuses.Statuses {
		item := Item{Kind: "status", Name: status.Context, State: status.State, URL: status.TargetURL}
		switch {
		case status.State == "success":
		case status.State == "pending" && status.Context == referralContext:
			j.referral = true
			if opts.WaitForReferral {
				j.pending = append(j.pending, item)
			}
		case status.State == "pending":
			j.pending = append(j.pending, item)
			if isLydite(status.Context) {
				j.lyditeRunning = true
			}
		default:
			j.failing = append(j.failing, item)
		}
	}
	if len(runs) == 0 && len(bare) == 0 && len(p.statuses.Statuses) == 0 {
		j.markEmpty()
	}
	asks := map[int64]Question{}
	for _, q := range p.questions {
		if q.Thread != 0 {
			asks[q.Thread] = q
		}
	}
	read := map[int64]bool{}
	for _, thread := range p.threads {
		read[thread.ID] = true
		named := Thread{Path: thread.Path, Outdated: thread.Outdated, Excerpt: excerpt(thread.Body)}
		q, asked := asks[thread.ID]
		switch {
		case q.Open:
			j.questions = append(j.questions, named)
		case thread.Resolved:
		case lyditeOwn(thread):
		case asked || answeredBy(thread, viewer):
			j.answered++
		default:
			j.waiting = append(j.waiting, named)
		}
	}
	for _, q := range p.questions {
		if q.Open && (q.Thread == 0 || !read[q.Thread]) {
			j.questions = append(j.questions, Thread{Excerpt: unposted})
		}
	}
	return j
}

// markEmpty records that nothing is registered on the head, with the placeholder
// that stands for it in pending.
func (j *judgement) markEmpty() {
	j.empty = true
	j.pending = append(j.pending, Item{Kind: "none", Name: "no checks registered on the head", State: "pending"})
}

// unposted stands for a question that has no thread: it was never posted, or its
// comment was deleted.
const unposted = "a question of the review loop is on no thread: run `agtk code-review ask` again"

// settled reports that nothing is still running: every pending item is the
// placeholder for a head with no checks, or lydite/referral, which waits for
// a human and not for anything to finish.
func (j judgement) settled() bool {
	if j.empty {
		return true
	}
	for _, item := range j.pending {
		if item.Name != referralContext {
			return false
		}
	}
	return true
}

// judgeRun judges one check run, or one GitHub Actions workflow run standing
// in for its check runs: pending until it completes, failing on a conclusion other than
// a passing one.
func (j *judgement) judgeRun(kind, name, status, conclusion, url string) {
	switch {
	case status != "completed":
		j.pending = append(j.pending, Item{Kind: kind, Name: name, State: status, URL: url})
		if isLydite(name) {
			j.lyditeRunning = true
		}
	case !passingConclusions[conclusion]:
		j.failing = append(j.failing, Item{Kind: kind, Name: name, State: conclusion, URL: url})
	}
}

// workflowKey is what makes one GitHub Actions workflow run supersede
// another: the same workflow, triggered by the same event.
type workflowKey struct {
	workflow int64
	event    string
}

// current is the check runs a poll judges: every check run but those of a
// GitHub Actions workflow run superseded by a newer run of its workflow and event, in the
// order GitHub listed them. bare is the newest runs whose suite holds no
// check run on the head, in the order GitHub listed them; each is judged in
// place of the check runs it has not created.
func current(runs []github.CheckRun, workflows []github.WorkflowRun) (kept []github.CheckRun, bare []github.WorkflowRun) {
	newest := map[workflowKey]github.WorkflowRun{}
	for _, w := range workflows {
		key := workflowKey{w.WorkflowID, w.Event}
		if held, ok := newest[key]; !ok || newer(w, held) {
			newest[key] = w
		}
	}
	judged := map[int64]bool{}
	for _, w := range newest {
		judged[w.CheckSuiteID] = true
	}
	superseded := map[int64]bool{}
	for _, w := range workflows {
		if !judged[w.CheckSuiteID] {
			superseded[w.CheckSuiteID] = true
		}
	}
	kept = []github.CheckRun{}
	holding := map[int64]bool{}
	for _, run := range runs {
		if run.CheckSuiteID != 0 && superseded[run.CheckSuiteID] {
			continue
		}
		kept = append(kept, run)
		holding[run.CheckSuiteID] = true
	}
	bare = []github.WorkflowRun{}
	for _, w := range workflows {
		if newest[workflowKey{w.WorkflowID, w.Event}].ID == w.ID && !holding[w.CheckSuiteID] {
			bare = append(bare, w)
		}
	}
	return kept, bare
}

// newer reports whether a supersedes b. A run that concluded skipped ran
// nothing, so it never supersedes one that did not. Otherwise a supersedes b
// when created after it: the later CreatedAt, or the higher run ID between two
// created at the same time.
func newer(a, b github.WorkflowRun) bool {
	if skipped := a.Conclusion == "skipped"; skipped != (b.Conclusion == "skipped") {
		return !skipped
	}
	if !a.CreatedAt.Equal(b.CreatedAt) {
		return a.CreatedAt.After(b.CreatedAt)
	}
	return a.ID > b.ID
}

// answeredBy reports whether viewer wrote the thread's latest comment.
// GraphQL names a bot by its bare `<slug>`, so an author GitHub types a bot is
// compared as `<slug>[bot]`; a bare login typed otherwise never matches the
// App's. Logins compare without case, as GitHub matches them; an empty login, a
// deleted account's, never matches.
func answeredBy(thread github.ReviewThread, viewer string) bool {
	last := thread.LastAuthor
	if last != "" && thread.LastBot && !strings.HasSuffix(strings.ToLower(last), "[bot]") {
		last += "[bot]"
	}
	return last != "" && strings.EqualFold(last, viewer)
}

// isLydite reports whether a check run name or status context is lydite's.
func isLydite(name string) bool {
	return strings.HasPrefix(strings.ToLower(name), "lydite")
}

// excerptLimit bounds a thread excerpt, in runes.
const excerptLimit = 120

func excerpt(body string) string {
	body = strings.TrimSpace(body)
	// A comment agtk posts can open with a marker, which GitHub does not show.
	if strings.HasPrefix(body, "<!--") {
		if _, shown, closed := strings.Cut(body, "-->"); closed && strings.TrimSpace(shown) != "" {
			body = strings.TrimSpace(shown)
		}
	}
	line, _, _ := strings.Cut(body, "\n")
	line = strings.TrimSpace(line)
	if runes := []rune(line); len(runes) > excerptLimit {
		return string(runes[:excerptLimit]) + "…"
	}
	return line
}
