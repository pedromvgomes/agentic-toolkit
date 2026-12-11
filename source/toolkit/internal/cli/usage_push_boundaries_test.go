package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/config"
	"github.com/pedromvgomes/agentic-toolkit/internal/usage"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

// runWithFlushState runs a pusher over a state directory whose flush stamps
// seed sets, at time now, with no ingest token anywhere. A run that is not
// skipped therefore ends misconfigured, and one that is skipped ends with
// code 0, which tells the two apart without a server.
func runWithFlushState(t *testing.T, opts pushOptions, now time.Time, seed func(*usagestate.Store)) (res pushResult, stdout *bytes.Buffer, hookLog string) {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv(usagetoken.EnvVar, "")
	dir, err := usagestate.Dir()
	if err != nil {
		t.Fatal(err)
	}
	store, err := usagestate.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	seed(store)
	stdout = &bytes.Buffer{}
	p := &pusher{
		opts:       opts,
		lookup:     func(string) (string, bool) { return "", false },
		now:        func() time.Time { return now },
		env:        &Env{Stdout: stdout, Stderr: io.Discard},
		loadConfig: func() (config.Usage, error) { return config.Usage{}, nil },
	}
	res = p.run(context.Background())
	logged, err := os.ReadFile(filepath.Join(dir, "hook.log"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return res, stdout, string(logged)
}

func TestAHookRunSkipsWhileTheCoolDownAfterAFailedFlushHasNotEnded(t *testing.T) {
	failedAt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	seed := func(s *usagestate.Store) {
		if err := s.RecordFailure(failedAt, "boom"); err != nil {
			t.Fatal(err)
		}
	}

	res, _, logged := runWithFlushState(t, pushOptions{hook: true}, failedAt.Add(pushCoolDown-time.Second), seed)
	if res.code != 0 || !strings.Contains(logged, "cooling down after the flush that failed at 2026-01-02T03:04:05Z") {
		t.Errorf("run inside the cool-down = %+v, hook.log %q; want a skip that is logged", res, logged)
	}
}

func TestAHookRunProceedsOnceTheCoolDownHasEndedExactly(t *testing.T) {
	failedAt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	seed := func(s *usagestate.Store) {
		if err := s.RecordFailure(failedAt, "boom"); err != nil {
			t.Fatal(err)
		}
	}

	res, _, logged := runWithFlushState(t, pushOptions{hook: true}, failedAt.Add(pushCoolDown), seed)
	if res.code != pushExitMisconfigured || strings.Contains(logged, "cooling down") {
		t.Errorf("run at the end of the cool-down = %+v, hook.log %q; want it to proceed", res, logged)
	}
}

func TestACoolDownBindsOnlyAHookRun(t *testing.T) {
	failedAt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	seed := func(s *usagestate.Store) {
		if err := s.RecordFailure(failedAt, "boom"); err != nil {
			t.Fatal(err)
		}
	}

	res, _, _ := runWithFlushState(t, pushOptions{all: true}, failedAt.Add(time.Second), seed)
	if res.code != pushExitMisconfigured {
		t.Errorf("a non-hook run inside the cool-down = %+v, want it to proceed", res)
	}
}

func TestACoolDownEndsWithAFlushThatCameAfterTheFailure(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	cases := map[string]time.Time{
		"flush at the failure's own time": at,
		"flush after the failure":         at.Add(time.Second),
	}
	for name, flushedAt := range cases {
		t.Run(name, func(t *testing.T) {
			seed := func(s *usagestate.Store) {
				if err := s.RecordFailure(at, "boom"); err != nil {
					t.Fatal(err)
				}
				if err := s.RecordFlush(flushedAt); err != nil {
					t.Fatal(err)
				}
			}
			res, _, _ := runWithFlushState(t, pushOptions{hook: true}, at.Add(2*time.Second), seed)
			if res.code != pushExitMisconfigured {
				t.Errorf("run = %+v, want a flush that is not older than the failure to end the cool-down", res)
			}
		})
	}
}

func TestACoolDownStartedByAFailureAfterTheLastFlushStillSkips(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	seed := func(s *usagestate.Store) {
		if err := s.RecordFlush(at.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
		if err := s.RecordFailure(at, "boom"); err != nil {
			t.Fatal(err)
		}
	}
	res, _, _ := runWithFlushState(t, pushOptions{hook: true}, at.Add(time.Second), seed)
	if res.code != 0 {
		t.Errorf("run = %+v, want a skip", res)
	}
}

func TestAMinIntervalSkipsWhileTheLastFlushIsWithinIt(t *testing.T) {
	flushedAt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	seed := func(s *usagestate.Store) {
		if err := s.RecordFlush(flushedAt); err != nil {
			t.Fatal(err)
		}
	}
	opts := pushOptions{all: true, minInterval: 10 * time.Minute}

	res, stdout, _ := runWithFlushState(t, opts, flushedAt.Add(10*time.Minute-time.Second), seed)
	if res.code != 0 || !strings.Contains(stdout.String(), "skipped: the last flush was at 2026-01-02T03:04:05Z, within --min-interval 10m0s") {
		t.Errorf("run within the interval = %+v, stdout %q; want a skip that is said", res, stdout)
	}
}

func TestAMinIntervalRunProceedsOnceTheIntervalHasPassedExactly(t *testing.T) {
	flushedAt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	seed := func(s *usagestate.Store) {
		if err := s.RecordFlush(flushedAt); err != nil {
			t.Fatal(err)
		}
	}
	opts := pushOptions{all: true, minInterval: 10 * time.Minute}

	res, stdout, _ := runWithFlushState(t, opts, flushedAt.Add(10*time.Minute), seed)
	if res.code != pushExitMisconfigured || strings.Contains(stdout.String(), "skipped") {
		t.Errorf("run at the end of the interval = %+v, stdout %q; want it to proceed", res, stdout)
	}
}

func TestAMinIntervalOfZeroNeverSkips(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	seed := func(s *usagestate.Store) {
		if err := s.RecordFlush(now.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	res, _, _ := runWithFlushState(t, pushOptions{all: true}, now, seed)
	if res.code != pushExitMisconfigured {
		t.Errorf("run with no --min-interval after a flush stamped in the future = %+v, want it to proceed", res)
	}
}

func TestAMinIntervalRunWithNoFlushYetProceeds(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	res, _, _ := runWithFlushState(t, pushOptions{all: true, minInterval: time.Hour}, now, func(*usagestate.Store) {})
	if res.code != pushExitMisconfigured {
		t.Errorf("run with no flush recorded = %+v, want it to proceed", res)
	}
}

func TestAFailedFlushRecordsTheErrorTextAsItsReason(t *testing.T) {
	p, _ := stagingSession(t)
	p.now = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }

	p.failed(pushResult{code: pushExitDelivery, err: errors.New("the endpoint went away")})
	st, err := p.store.FlushState()
	if err != nil || st.FailureReason != "the endpoint went away" || st.LastFailure.IsZero() {
		t.Errorf("FlushState = %+v, %v; want the failure stamped with the error's text", st, err)
	}

	p.failed(pushResult{code: pushExitDelivery})
	st, err = p.store.FlushState()
	if err != nil || st.FailureReason != "" || st.LastFailure.IsZero() {
		t.Errorf("FlushState = %+v, %v; want the failure stamped with no reason", st, err)
	}
}

func TestStageWarnsThatItStoppedWhenTheContextEndedBeforeASession(t *testing.T) {
	p, mainPath := stagingSession(t)
	p.opts = pushOptions{session: mainPath}
	ctx := &endsOnErrCall{Context: context.Background(), n: 1}

	p.stage(ctx)

	if got := p.env.Stderr.(*bytes.Buffer).String(); got != "warning: stopped staging: context canceled\n" {
		t.Errorf("stderr = %q, want the stop warned about", got)
	}
}

func TestStageWarnsWhichSessionItStoppedInWhenTheContextEndedMidParse(t *testing.T) {
	p, mainPath := stagingSession(t)
	p.opts = pushOptions{session: mainPath}
	ctx := &endsOnErrCall{Context: context.Background(), n: 2}

	st, res, ok := p.stage(ctx)

	if !ok || res.code != 0 || !st.cut || st.staged != 0 {
		t.Errorf("stage = %+v, %+v, %v; want nothing staged and the staging cut", st, res, ok)
	}
	want := "warning: stopped staging " + mainPath + ": context canceled\n"
	if got := p.env.Stderr.(*bytes.Buffer).String(); got != want {
		t.Errorf("stderr = %q, want %q", got, want)
	}
}

func TestAllWarnsThatItStoppedLookingForSessionsWhenTheContextEnded(t *testing.T) {
	p, _ := stagingSession(t)
	p.now = time.Now
	p.opts = pushOptions{all: true}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	p.stage(ctx)

	if got := p.env.Stderr.(*bytes.Buffer).String(); !strings.Contains(got, "warning: stopped looking for sessions: context canceled\n") {
		t.Errorf("stderr = %q, want the search stopped warned about", got)
	}
}

func TestANamedSessionThatCannotBeReadEndsACommandRunWithNothingListed(t *testing.T) {
	p, _ := stagingSession(t)
	missing := filepath.Join(t.TempDir(), "missing.jsonl")
	p.opts = pushOptions{session: missing}

	out, budgeted, cut, res, ok := p.sessions(context.Background(), nil)

	if out != nil || budgeted != 0 || cut || ok {
		t.Errorf("sessions = %v, %d, %v, %v; want nothing listed, no budget, no cut and not ok", out, budgeted, cut, ok)
	}
	if res.code != pushExitNotStarted || res.err == nil || !strings.Contains(res.err.Error(), missing) {
		t.Errorf("res = %+v, want the not-started code naming the transcript", res)
	}
}

func TestSessionsListsTheNamedSessionAheadOfTheBudgetedOnes(t *testing.T) {
	p, mainPath := stagingSession(t)
	p.opts = pushOptions{session: mainPath}

	out, budgeted, cut, res, ok := p.sessions(context.Background(), nil)

	if len(out) != 1 || out[0] != mainPath || budgeted != 1 || cut || !ok || res.code != 0 || res.err != nil {
		t.Errorf("sessions = %v, %d, %v, %+v, %v; want the named session alone and counted", out, budgeted, cut, res, ok)
	}
}

func TestRecentTranscriptsListsThroughAProjectsDirectoryThatIsASymlink(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.MkdirAll(filepath.Join(real, "-p"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(real, "-p", "s.jsonl"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(root, "projects")); err != nil {
		t.Fatal(err)
	}

	got := recentTranscripts(context.Background(), []string{root}, time.Time{})

	want := filepath.Join(root, "projects", "-p", "s.jsonl")
	if len(got) != 1 || got[0] != want {
		t.Errorf("recentTranscripts = %v, want [%s]", got, want)
	}
}

func TestASessionWhoseMainTranscriptIsMissingIsUndatedWhateverItsSubagentsHold(t *testing.T) {
	root := t.TempDir()
	mainPath := filepath.Join(root, "s.jsonl")
	sub := filepath.Join(root, "s", subagentsDir, "agent-1.jsonl")
	if err := os.MkdirAll(filepath.Dir(sub), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sub, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if got := sessionModTime(mainPath); !got.IsZero() {
		t.Errorf("sessionModTime = %v, want the zero time", got)
	}
}

func TestASessionIsDatedByItsNewestFile(t *testing.T) {
	root := t.TempDir()
	mainPath := filepath.Join(root, "s.jsonl")
	sub := filepath.Join(root, "s", subagentsDir, "agent-1.jsonl")
	if err := os.MkdirAll(filepath.Dir(sub), 0o755); err != nil {
		t.Fatal(err)
	}
	older := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	newer := older.Add(time.Hour)
	for path, mod := range map[string]time.Time{mainPath: older, sub: newer} {
		if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
	}

	if got := sessionModTime(mainPath); !got.Equal(newer) {
		t.Errorf("sessionModTime = %v, want %v", got, newer)
	}
}

func TestASessionIsChangedWhenAnyOfItsFilesHasAStampOtherThanTheRecordedOne(t *testing.T) {
	root := t.TempDir()
	mainPath := filepath.Join(root, "s.jsonl")
	sub := filepath.Join(root, "s", subagentsDir, "agent-1.jsonl")
	if err := os.MkdirAll(filepath.Dir(sub), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{mainPath, sub} {
		if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	recorded := map[string]usagestate.ScanRecord{}
	for _, path := range []string{mainPath, sub} {
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		recorded[path] = usagestate.ScanRecord{Stamp: usagestate.StampOf(fi)}
	}
	if sessionChanged(mainPath, recorded) {
		t.Error("sessionChanged with every file's recorded stamp = true, want false")
	}

	grown := map[string]usagestate.ScanRecord{mainPath: recorded[mainPath], sub: recorded[sub]}
	rec := grown[sub]
	rec.Stamp.Size++
	grown[sub] = rec
	if !sessionChanged(mainPath, grown) {
		t.Error("sessionChanged with a subagent's stamp differing = false, want true")
	}

	delete(grown, sub)
	if !sessionChanged(mainPath, grown) {
		t.Error("sessionChanged with a subagent never stamped = false, want true")
	}
	if !sessionChanged(mainPath, nil) {
		t.Error("sessionChanged with nothing stamped = false, want true")
	}
}

// unreadableMain returns a pusher and a session whose main transcript is mode
// 000, so opening it fails.
func unreadableMain(t *testing.T) (*pusher, string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root reads a mode-000 file")
	}
	p, mainPath := stagingSession(t)
	if err := os.Chmod(mainPath, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(mainPath, 0o600) })
	return p, mainPath
}

func TestAChangedFileThatCannotBeParsedIsWarnedAboutAndReportsNothingRead(t *testing.T) {
	p, mainPath := unreadableMain(t)
	// Only the main transcript is in play: the subagent transcript is stamped as
	// unchanged.
	sub := sessionFiles(mainPath)[1]
	fi, err := os.Stat(sub)
	if err != nil {
		t.Fatal(err)
	}
	stamps := map[string]usagestate.ScanRecord{sub: {Stamp: usagestate.StampOf(fi)}}

	staged, rejected, read, err := p.stageSession(context.Background(), mainPath, stamps, usage.Options{})

	if staged != 0 || rejected != 0 || read || err != nil {
		t.Errorf("stageSession = %d, %d, %v, %v; want nothing staged, rejected or read", staged, rejected, read, err)
	}
	if got := p.env.Stderr.(*bytes.Buffer).String(); !strings.HasPrefix(got, "warning: "+mainPath+": ") || strings.Count(got, "\n") != 1 {
		t.Errorf("stderr = %q, want the one unreadable transcript warned about", got)
	}
}

func TestAnUnreadableMainTranscriptIsWarnedAboutOnceForTheCwdAndOnceForTheSession(t *testing.T) {
	p, mainPath := cwdlessSession(t)
	if os.Geteuid() == 0 {
		t.Skip("root reads a mode-000 file")
	}
	if err := os.Chmod(mainPath, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(mainPath, 0o600) })
	stderr := p.env.Stderr.(*bytes.Buffer)
	stderr.Reset()

	stageAgain(t, p, mainPath)

	if n := strings.Count(stderr.String(), "warning: "+mainPath+": "); n != 2 {
		t.Errorf("%d warnings naming the transcript in %q, want 2: one for the first row's cwd and one for the session's", n, stderr)
	}
}

func TestAStagedSessionWarnsOfNothing(t *testing.T) {
	p, mainPath := stagingSession(t)

	staged, rejected, read, err := p.stageSession(context.Background(), mainPath, map[string]usagestate.ScanRecord{}, usage.Options{})

	if staged != 2 || rejected != 0 || !read || err != nil {
		t.Errorf("stageSession = %d, %d, %v, %v; want two rows staged, none rejected and the session read", staged, rejected, read, err)
	}
	if got := p.env.Stderr.(*bytes.Buffer).String(); got != "" {
		t.Errorf("stderr = %q, want nothing", got)
	}
}

func TestASessionWholeFileThatNamesNoCwdTakesItFromTheNextFilesFirstRow(t *testing.T) {
	root := t.TempDir()
	mainPath := filepath.Join(root, "projects", "-p", "s.jsonl")
	sub := filepath.Join(root, "projects", "-p", "s", subagentsDir, "agent-1.jsonl")
	project := filepath.Join(root, "work", "the-project")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	for path, line := range map[string]string{mainPath: assistantLine("a", ""), sub: assistantLine("b", project)} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(line), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	p := &pusher{
		lookup: func(string) (string, bool) { return "", false },
		env:    &Env{Stdout: io.Discard, Stderr: &bytes.Buffer{}},
	}
	stateDirOf(t, p)

	if n := stageAgain(t, p, mainPath); n != 2 {
		t.Fatalf("staged %d rows, want 2", n)
	}
	for _, id := range []string{"a", "b"} {
		r := pendingRows(t, p)[id]
		if r.Project == nil || *r.Project != "the-project" {
			t.Errorf("row %s project = %v, want the project of the subagent's cwd", id, r.Project)
		}
	}
}

// errCalls counts the calls of Err and never ends.
type errCalls struct {
	context.Context
	calls int
}

func (c *errCalls) Err() error {
	c.calls++
	return nil
}

func TestASessionEndedAtAnyCheckReportsWhetherItsFilesWereReadAndWhatItStaged(t *testing.T) {
	// Every Err call up to the end of the last file's parse, and the check that
	// follows each parse, comes before the files count as read.
	p, mainPath := stagingSession(t)
	counter := &errCalls{Context: context.Background()}
	for _, f := range sessionFiles(mainPath) {
		if _, err := usage.ParseFileFrom(counter, f, usage.Options{}, usage.Resume{}); err != nil {
			t.Fatal(err)
		}
		counter.Err()
	}
	parseChecks := counter.calls

	for n := 1; n <= 60; n++ {
		p, mainPath = stagingSession(t)
		ctx := &endsOnErrCall{Context: context.Background(), n: n}

		staged, rejected, read, err := p.stageSession(ctx, mainPath, map[string]usagestate.ScanRecord{}, usage.Options{})

		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("check %d: err = %v", n, err)
		}
		if err == nil && (!read || staged != 2) {
			t.Errorf("check %d: stageSession = %d, %v, nil; want both rows staged and read", n, staged, read)
		}
		if got := len(pendingRows(t, p)); got != staged || rejected != 0 {
			t.Errorf("check %d: %d rows pending, stageSession reported %d staged and %d rejected", n, got, staged, rejected)
		}
		if err != nil && read != (n > parseChecks) {
			t.Errorf("check %d of %d before the files are read: read = %v", n, parseChecks, read)
		}
	}
}

// endsOnceAtErrCall is a context that reports context.Canceled from the nth
// call of Err only, so the check after it finds the context live again.
type endsOnceAtErrCall struct {
	context.Context
	n, calls int
}

func (c *endsOnceAtErrCall) Err() error {
	c.calls++
	if c.calls == c.n {
		return context.Canceled
	}
	return nil
}

func TestASessionNamingNoCwdIsNeverStagedWithAProjectWhicheverCheckEndsIt(t *testing.T) {
	for n := 1; n <= 60; n++ {
		p, mainPath := cwdlessSession(t)
		recs, err := p.store.ScanRecords()
		if err != nil {
			t.Fatal(err)
		}
		ctx := &endsOnceAtErrCall{Context: context.Background(), n: n}

		_, _, _, _ = p.stageSession(ctx, mainPath, recs, usage.Options{})

		for id, r := range pendingRows(t, p) {
			if r.Project != nil {
				t.Errorf("check %d: row %s project = %q, want none for a session naming no cwd", n, id, *r.Project)
			}
		}
	}
}

func TestFirstCwdOfAMissingTranscriptIsEmpty(t *testing.T) {
	got, err := firstCwd(context.Background(), filepath.Join(t.TempDir(), "s.jsonl"))
	if got != "" || err == nil {
		t.Errorf("firstCwd = %q, %v; want no cwd and an error", got, err)
	}
}

func TestSendSaysHowManyRowsItStagedOnlyWhenItStagedAny(t *testing.T) {
	for _, c := range []struct {
		staged int
		want   string
	}{{0, ""}, {1, "staged 1 rows\n"}, {7, "staged 7 rows\n"}} {
		p, _ := stagedPusher(t)
		stdout := &bytes.Buffer{}
		p.env.Stdout = stdout

		p.send(context.Background(), usagetoken.Token{}, staging{staged: c.staged})

		if got := stdout.String(); got != c.want {
			t.Errorf("staged %d: stdout = %q, want %q", c.staged, got, c.want)
		}
	}
}

// answeringServer answers every request with status and body.
func answeringServer(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestSendSaysWhatTheEndpointAcceptedAndRejectedAndNothingWhenNothingWasAcked(t *testing.T) {
	t.Run("acked", func(t *testing.T) {
		p, _ := stagedPusher(t)
		stdout := &bytes.Buffer{}
		p.env.Stdout = stdout
		srv := answeringServer(t, http.StatusOK, `{"schema_version":1,"accepted":1,"rejected":[],"token":{"state":"active","expires_at":null}}`)
		tok := testToken(t, srv.URL)

		res := p.send(context.Background(), tok, staging{})

		want := fmt.Sprintf("sent 1 of 1 batches to %s: 1 rows accepted, 0 rejected\n", tok.Redacted())
		if res.code != 0 || stdout.String() != want {
			t.Errorf("send = %+v, stdout %q; want success saying %q", res, stdout, want)
		}
	})
	t.Run("refused", func(t *testing.T) {
		p, _ := stagedPusher(t)
		stdout := &bytes.Buffer{}
		p.env.Stdout = stdout
		srv := answeringServer(t, http.StatusUnauthorized, `{"schema_version":1,"accepted":0,"rejected":[],"token":{"state":"revoked","expires_at":null}}`)

		res := p.send(context.Background(), testToken(t, srv.URL), staging{})

		if res.code != pushExitAuth || stdout.String() != "" {
			t.Errorf("send = %+v, stdout %q; want the auth code and nothing said", res, stdout)
		}
	})
}

func TestSendCountsTheRowsTheEndpointRejectedWithTheRowsStagingRejected(t *testing.T) {
	p, _ := stagedPusher(t)
	srv := answeringServer(t, http.StatusOK, `{"schema_version":1,"accepted":0,"rejected":[{"session_id":"s","message_id":"a","reason":"bad"}],"token":{"state":"active","expires_at":null}}`)

	res := p.send(context.Background(), testToken(t, srv.URL), staging{rejected: 2})

	if res.code != pushExitRejected || res.err == nil || !strings.HasPrefix(res.err.Error(), "3 rows were rejected") {
		t.Errorf("send = %+v, want the rejected code counting 3 rows", res)
	}
}

func TestSendWarnsOfAnExpiringTokenTheEndpointReportedOnADeliveredBatch(t *testing.T) {
	p, _ := stagedPusher(t)
	srv := answeringServer(t, http.StatusOK, `{"schema_version":1,"accepted":1,"rejected":[],"token":{"state":"expiring","expires_at":"2027-01-01T00:00:00Z"}}`)

	res := p.send(context.Background(), testToken(t, srv.URL), staging{})

	want := "warning: the ingest token expires at 2027-01-01T00:00:00Z; replace it before then\n"
	if got := p.env.Stderr.(*bytes.Buffer).String(); res.code != 0 || got != want {
		t.Errorf("send = %+v, stderr %q; want %q", res, got, want)
	}
}

func TestSendWarnsOfARevokedTokenTheEndpointReportedWhileRefusingIt(t *testing.T) {
	p, _ := stagedPusher(t)
	srv := answeringServer(t, http.StatusUnauthorized, `{"schema_version":1,"accepted":0,"rejected":[],"token":{"state":"revoked","expires_at":null}}`)

	res := p.send(context.Background(), testToken(t, srv.URL), staging{})

	if got := p.env.Stderr.(*bytes.Buffer).String(); res.code != pushExitAuth || !strings.Contains(got, "warning: the ingest token is revoked; replace it\n") {
		t.Errorf("send = %+v, stderr %q; want the revoked token warned about", res, got)
	}
}

func TestSendDoesNotReportATokenAFailedDeliveryCarriesNone(t *testing.T) {
	p, _ := stagedPusher(t)
	srv := answeringServer(t, http.StatusForbidden, `{}`)

	res := p.send(context.Background(), testToken(t, srv.URL), staging{})

	if got := p.env.Stderr.(*bytes.Buffer).String(); res.code != pushExitAuth || got != "" {
		t.Errorf("send = %+v, stderr %q; want the auth code and no warning", res, got)
	}
}
