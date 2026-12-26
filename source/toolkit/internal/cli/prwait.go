package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
	"github.com/pedromvgomes/agentic-toolkit/internal/loopstate"
	"github.com/pedromvgomes/agentic-toolkit/internal/prwait"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
)

// exitCodeError ends the command with code. When err is set it is printed
// the way any other command error is; when it is nil the command has already
// written everything it has to say.
type exitCodeError struct {
	code int
	err  error
}

func (e *exitCodeError) Error() string {
	if e.err == nil {
		return fmt.Sprintf("exit status %d", e.code)
	}
	return e.err.Error()
}

func (e *exitCodeError) Unwrap() error { return e.err }

// codedExit carries the exit code an exitCodeError names to the App. One with
// no error of its own follows a report the command has already written, so
// nothing more is printed for it.
func codedExit(err error) error {
	var coded *exitCodeError
	if !errors.As(err, &coded) {
		return err
	}
	if coded.err == nil {
		return spec.Coded(coded.code, spec.Reported(err))
	}
	return spec.Coded(coded.code, coded.err)
}

// invocationEnv is the Env a command body runs against when the command reads
// no entry manifest: the invocation's streams and working directory, and
// whether its standard input is a terminal.
func invocationEnv(inv *spec.Invocation) *Env {
	return &Env{
		Stdin:           inv.Env.Stdin,
		Stdout:          inv.Env.Stdout,
		Stderr:          inv.Env.Stderr,
		WorkDir:         inv.Env.WorkDir,
		StdinIsTerminal: func() bool { return inv.Env.IsTerminal(spec.Stdin) },
	}
}

const prSummary = "Watch a pull request, and list its review threads"

// newPRSpec is the pr group. It runs nothing itself: bare `agtk pr` prints its
// help, and a word naming no subcommand is a usage error.
func newPRSpec() *spec.Command {
	return &spec.Command{
		Name:     "pr",
		Summary:  prSummary,
		Commands: []*spec.Command{newPRWaitSpec(clientSeam{}), newPRThreadsSpec(clientSeam{})},
	}
}

// parsePullRequestRef reads "owner/repo#N", where N is a positive pull
// request number written in plain decimal.
func parsePullRequestRef(s string) (string, int, error) {
	slug, num, ok := strings.Cut(s, "#")
	if !ok {
		return "", 0, fmt.Errorf("%q is not a pull request: want owner/repo#N", s) // [lydite:exclude_from_mutation][every caller returns on the error before reading the values beside it, so they are never observed]
	}
	repo, err := parseBacklogRepo(slug)
	if err != nil {
		return "", 0, fmt.Errorf("%q is not a pull request: want owner/repo#N", s) // [lydite:exclude_from_mutation][every caller returns on the error before reading the values beside it, so they are never observed]
	}
	if !backlogNumRE.MatchString(num) {
		return "", 0, fmt.Errorf("%q is not a pull request: the number must be a positive integer", s) // [lydite:exclude_from_mutation][every caller returns on the error before reading the values beside it, so they are never observed]
	}
	number, err := strconv.Atoi(num)
	if err != nil {
		return "", 0, fmt.Errorf("%q is not a pull request: the number is out of range", s)
	}
	return repo, number, nil
}

// prWaitJSON is the one object `agtk pr wait --json` writes. Every array is
// written as [] when empty, never null.
type prWaitJSON struct {
	Verdict        prwait.Verdict  `json:"verdict"`
	HeadSHA        string          `json:"head_sha"`
	NewHeadSHA     string          `json:"new_head_sha,omitempty"`
	State          string          `json:"state,omitempty"`
	Polls          int             `json:"polls"`
	ElapsedSeconds int64           `json:"elapsed_seconds"`
	Failing        []prwait.Item   `json:"failing"`
	Pending        []prwait.Item   `json:"pending"`
	WaitingThreads []prwait.Thread `json:"waiting_threads"`
	Questions      []prwait.Thread `json:"questions,omitempty"`
	// AnsweredUnresolved counts the unresolved threads the token's account
	// spoke last on and the questions that are not open, which never hold the
	// wait.
	AnsweredUnresolved int                  `json:"answered_unresolved"`
	ReferralPending    bool                 `json:"referral_pending"`
	Lydite             *prwait.LyditeDetail `json:"lydite,omitempty"`
	Error              string               `json:"error,omitempty"`
}

const (
	prWaitSummary = "Poll a pull request's checks and threads until it is clean, needs action, or the cap runs out"
	prWaitLong    = "Polls a pull request every --poll until one poll reaches a verdict, and\n" +
		"exits once with that verdict's code. Each poll reads the pull request, the\n" +
		"check runs and commit statuses of its head, its comments and its review\n" +
		"threads. Nothing is written to GitHub.\n" +
		"\n" +
		"An unresolved review thread is answered when its latest comment was\n" +
		"written by the account the token belongs to, and waiting otherwise,\n" +
		"outdated or not; a thread whose latest author is a deleted account is\n" +
		"waiting. Answered threads are counted and never hold the wait. A thread on\n" +
		"which the review loop asked its owner a question is never waiting: it is an\n" +
		"open question until `agtk code-review answers --apply` applies the answer,\n" +
		"whatever was replied on it, and counts as answered after. Which threads those\n" +
		"are is read from the loop's state on the repository's agtk-state branch,\n" +
		"never from what a thread or a label says. A pull request with no such state\n" +
		"has no question. Everything is read through GitHub's API, so the command runs\n" +
		"in any directory.\n" +
		"\n" +
		"It reads with the token in GH_TOKEN, then GITHUB_TOKEN, then gh's login\n" +
		"for github.com (`gh auth token`), and never as an App registration, even\n" +
		"on a machine that holds one. The token needs read access to contents, where\n" +
		"the loop's state is, beside pull requests, checks and commit statuses.\n" +
		"\n" +
		"A failure or a waiting thread is judged only once no check is still\n" +
		"running: a running check can supersede the failure, and the fix a failure\n" +
		"calls for can answer the thread. Until then the wait keeps polling, and if\n" +
		"the cap passes first it ends as cap reached naming the failures and the\n" +
		"checks still running. --fail-fast ends at the first poll that finds one.\n" +
		"A pending lydite/referral waits for a person and never counts as running;\n" +
		"--wait-for-referral holds a clean verdict until it clears.\n" +
		"\n" +
		"Exit codes:\n" +
		"  0  clean: every check run passed (success, neutral or skipped), every\n" +
		"     commit status is success except lydite/referral, which may stay\n" +
		"     pending, and no review thread is waiting\n" +
		"  3  cap reached: --cap passed with something still pending; each pending\n" +
		"     item and each failure seen is named\n" +
		"  4  head moved: the head is no longer the one the first poll saw; run the\n" +
		"     command again to wait on the new head with a fresh cap\n" +
		"  5  closed: the pull request is closed or merged\n" +
		"  6  could not read: no token, or reads failed on 3 polls in a row, the\n" +
		"     loop's state included\n" +
		"  7  no checks: the head still had no check runs and no statuses on a\n" +
		"     second poll; one empty poll right after a push stays pending\n" +
		"  8  action needed: a check run or status failed, or a review thread is\n" +
		"     waiting, and no check is still running (or --fail-fast); each is named\n" +
		"  9  question open: nothing needs action, and the review loop waits for its\n" +
		"     owner's answer; each question is named\n" +
		"  1  the command did not start: a malformed pull request reference, or an\n" +
		"     argument rejected before polling (--poll, --cap, --lydite-app)\n" +
		"  2  the command did not start: a flag or argument-count error\n" +
		"\n" +
		"A poll whose reads fail is retried at the next poll. lydite's results\n" +
		"comment is reported as detail beside an action-needed verdict or a clean\n" +
		"one with a referral pending; the head's checks decide every verdict.\n" +
		"Only a results comment written by the --lydite-app App's own bot account,\n" +
		"<slug>[bot] compared without case, is read; one from any other author,\n" +
		"github-actions[bot] included, is ignored.\n" +
		"\n" +
		"One line per poll goes to stderr, and the verdict to stdout. With --json,\n" +
		"stdout is one object: {verdict, head_sha, polls, elapsed_seconds, failing,\n" +
		"pending, waiting_threads, answered_unresolved, referral_pending}, with\n" +
		"questions, lydite and error when they apply. Every string GitHub supplied\n" +
		"is printed quoted in text output."
	prWaitPollUsage      = "the wait between polls"
	prWaitCapUsage       = "how long after starting a still-pending wait ends"
	prWaitJSONUsage      = "emit the verdict as one JSON object on stdout"
	prWaitFailFastUsage  = "end at the first poll that finds a failure, a waiting thread or an open question, even with checks still running"
	prWaitReferralUsage  = "hold the wait while lydite/referral is pending, until a person clears it or the cap passes"
	prWaitLyditeAppUsage = "the slug of the GitHub App that writes lydite's results comment; only a comment by <slug>[bot] is read"
	prWaitDefaultPoll    = 5 * time.Minute
	prWaitDefaultCap     = 2 * time.Hour
)

// prWaitOptions are the flags of `agtk pr wait`.
type prWaitOptions struct {
	poll, capAfter time.Duration
	jsonOut        bool
	lyditeApp      string
	failFast       bool
	waitReferral   bool
}

func newPRWaitSpec(seam clientSeam) *spec.Command {
	poll := spec.DurationFlag("poll", prWaitPollUsage, spec.Default(prWaitDefaultPoll))
	capAfter := spec.DurationFlag("cap", prWaitCapUsage, spec.Default(prWaitDefaultCap))
	jsonOut := spec.BoolFlag("json", prWaitJSONUsage)
	failFast := spec.BoolFlag("fail-fast", prWaitFailFastUsage)
	waitReferral := spec.BoolFlag("wait-for-referral", prWaitReferralUsage)
	lyditeApp := spec.StringFlag("lydite-app", prWaitLyditeAppUsage, spec.Default(prwait.DefaultLyditeApp))
	return &spec.Command{
		Name:        "wait",
		Summary:     prWaitSummary,
		Description: synopsis("agtk pr wait owner/repo#N", prWaitLong),
		Args:        spec.ExactArgs(1),
		Flags:       []spec.Flag{poll, capAfter, jsonOut, failFast, waitReferral, lyditeApp},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			return codedExit(runPRWait(ctx, invocationEnv(inv), seam, inv.Args[0], prWaitOptions{
				poll: poll.Get(inv), capAfter: capAfter.Get(inv), jsonOut: jsonOut.Get(inv),
				lyditeApp: lyditeApp.Get(inv), failFast: failFast.Get(inv), waitReferral: waitReferral.Get(inv),
			}))
		},
	}
}

// runPRWait waits on the pull request ref names. A verdict other than clean
// returns an exitCodeError with no error of its own: the verdict is already
// written, and only the code is left to carry.
func runPRWait(ctx context.Context, env *Env, seam clientSeam, ref string, opts prWaitOptions) error {
	repo, number, err := parsePullRequestRef(ref)
	if err != nil {
		return err
	}
	if opts.poll <= 0 || opts.capAfter <= 0 {
		return fmt.Errorf("--poll and --cap must be positive durations, got %s and %s", opts.poll, opts.capAfter)
	}
	if strings.TrimSpace(opts.lyditeApp) == "" {
		return fmt.Errorf("--lydite-app must name a GitHub App slug")
	}
	token, _, lookupErr := seam.token()
	if token == "" {
		err := fmt.Errorf("no GitHub token to read %s#%d with: set GH_TOKEN or GITHUB_TOKEN to a token that can read its contents, pull requests, checks and commit statuses, or run `gh auth login`%s",
			repo, number, ghLookupNote(lookupErr))
		if opts.jsonOut {
			if jerr := writeJSON(env, prWaitJSON{
				Verdict: prwait.CouldNotRead, Failing: []prwait.Item{}, Pending: []prwait.Item{},
				WaitingThreads: []prwait.Thread{}, Error: err.Error(),
			}); jerr != nil {
				return jerr
			}
		}
		return &exitCodeError{code: prwait.ExitCouldNotRead, err: err}
	}
	reader, err := githubapp.NewReadClient(token, repo, seam.options()...)
	if err != nil {
		return &exitCodeError{code: prwait.ExitCouldNotRead, err: err}
	}
	res := prwait.Wait(ctx, reader, prwait.Options{
		Number: number, Poll: opts.poll, Cap: opts.capAfter, LyditeApp: opts.lyditeApp,
		FailFast: opts.failFast, WaitForReferral: opts.waitReferral,
		Questions: func(pr githubapp.PullRequest) ([]prwait.Question, error) { return loopQuestions(ctx, reader, pr) },
		Progress:  func(r prwait.PollReport) { printPollReport(env.Stderr, r) },
	})
	if opts.jsonOut {
		if err := writeJSON(env, prWaitResultJSON(res)); err != nil {
			return err
		}
	} else {
		printPRWaitResult(env.Stdout, repo, number, res)
	}
	if code := res.Verdict.ExitCode(); code != prwait.ExitClean {
		return &exitCodeError{code: code}
	}
	return nil
}

// loopQuestions is the questions pr's review loop asked, as its state on the branch
// loopstate.Branch holds them. The loop never runs on a fork, whose branch can be
// named as one of this repository's that has a loop.
func loopQuestions(ctx context.Context, reader *githubapp.ReadClient, pr githubapp.PullRequest) ([]prwait.Question, error) {
	if pr.Fork {
		return nil, nil
	}
	data, found, err := readLoopState(ctx, reader, pr.HeadRef)
	if !found || err != nil {
		return nil, err
	}
	asked, err := reviewloop.ParseQuestions(data, pr.HeadRef)
	var out []prwait.Question
	for _, q := range asked {
		out = append(out, prwait.Question{Thread: q.Thread, Open: !q.Closed})
	}
	return out, err
}

// readLoopState is the state of branch's review loop on the branch
// loopstate.Branch, and false when the file or that branch is absent: no loop ran.
// The token is one that may read the repository's contents, as the commands that
// call it require.
func readLoopState(ctx context.Context, reader *githubapp.ReadClient, branch string) ([]byte, bool, error) {
	data, err := reader.ReadFile(ctx, loopstate.Branch, loopstate.Path(branch))
	if errors.Is(err, githubapp.ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("the review loop's state of %s could not be read: %w", branch, err)
	}
	return data, true, nil
}

func prWaitResultJSON(res prwait.Result) prWaitJSON {
	out := prWaitJSON{
		Verdict:            res.Verdict,
		HeadSHA:            res.HeadSHA,
		NewHeadSHA:         res.NewHeadSHA,
		State:              res.State,
		Polls:              res.Polls,
		ElapsedSeconds:     int64(res.Elapsed / time.Second),
		Failing:            res.Failing,
		Pending:            res.Pending,
		WaitingThreads:     res.WaitingThreads,
		Questions:          res.Questions,
		AnsweredUnresolved: res.AnsweredUnresolved,
		ReferralPending:    res.ReferralPending,
		Lydite:             res.Lydite,
	}
	if out.Failing == nil {
		out.Failing = []prwait.Item{}
	}
	if out.Pending == nil {
		out.Pending = []prwait.Item{}
	}
	if out.WaitingThreads == nil {
		out.WaitingThreads = []prwait.Thread{}
	}
	if res.Err != nil {
		out.Error = res.Err.Error()
	}
	return out
}

// printPollReport writes one progress line. A read failure's message, the
// state and the new head carry text GitHub supplied, so each is quoted whole.
func printPollReport(w io.Writer, r prwait.PollReport) {
	if r.ReadErr != nil {
		fmt.Fprintf(w, "poll %d: could not read: %q\n", r.Poll, r.ReadErr.Error())
		return
	}
	switch r.Ended {
	case prwait.Closed:
		fmt.Fprintf(w, "poll %d: the pull request is %q\n", r.Poll, r.State)
		return
	case prwait.HeadMoved:
		fmt.Fprintf(w, "poll %d: the head moved to %q\n", r.Poll, r.NewHeadSHA)
		return
	}
	fmt.Fprintf(w, "poll %d: %d pending, %d failing, %d waiting threads, %d answered", r.Poll, r.Pending, r.Failing, r.WaitingThreads, r.AnsweredThreads)
	if r.Questions > 0 {
		fmt.Fprintf(w, ", %d questions for the owner", r.Questions)
	}
	fmt.Fprintln(w)
}

// printPRWaitResult writes the verdict block. Every string GitHub supplied
// is printed with %q, so none can start a line of its own.
func printPRWaitResult(w io.Writer, repo string, number int, res prwait.Result) {
	fmt.Fprintf(w, "%s#%d: %s\n", repo, number, res.Verdict)
	fmt.Fprintf(w, "head: %q\n", res.HeadSHA)
	if res.NewHeadSHA != "" {
		fmt.Fprintf(w, "new head: %q\n", res.NewHeadSHA)
	}
	if res.Verdict == prwait.Closed {
		fmt.Fprintf(w, "state: %q\n", res.State)
	}
	fmt.Fprintf(w, "polls: %d, elapsed: %s\n", res.Polls, res.Elapsed.Round(time.Second))
	if res.Err != nil {
		fmt.Fprintf(w, "error: %q\n", res.Err.Error())
	}
	printItems(w, "failing", res.Failing)
	printItems(w, "pending", res.Pending)
	printThreads(w, "waiting threads", res.WaitingThreads)
	printThreads(w, "questions for the owner", res.Questions)
	if res.AnsweredUnresolved > 0 {
		fmt.Fprintf(w, "answered unresolved threads: %d, waiting on a person to resolve them\n", res.AnsweredUnresolved)
	}
	if res.ReferralPending {
		fmt.Fprintln(w, "referral pending: a human clears it by commenting `/lydite clear`")
	}
	if l := res.Lydite; l != nil {
		stale := ""
		if l.PossiblyStale {
			stale = " (possibly stale: lydite was still running on this head after it was written)"
		}
		fmt.Fprintf(w, "lydite: %s %q, updated %s%s\n", l.Verdict, l.Heading, l.UpdatedAt.UTC().Format(time.RFC3339), stale)
		for _, row := range l.Rows {
			fmt.Fprintf(w, "  %s %q: %q\n", row.Mark, row.Section, row.Text)
		}
	}
}

func printThreads(w io.Writer, label string, threads []prwait.Thread) {
	if len(threads) == 0 {
		return
	}
	fmt.Fprintf(w, "%s:\n", label)
	for _, t := range threads {
		outdated := ""
		if t.Outdated {
			outdated = " (outdated)"
		}
		fmt.Fprintf(w, "  %q%s: %q\n", t.Path, outdated, t.Excerpt)
	}
}

func printItems(w io.Writer, label string, items []prwait.Item) {
	if len(items) == 0 {
		return
	}
	fmt.Fprintf(w, "%s:\n", label)
	for _, item := range items {
		fmt.Fprintf(w, "  %s %q: %q %q\n", item.Kind, item.Name, item.State, item.URL)
	}
}
