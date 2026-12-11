package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/config"
	"github.com/pedromvgomes/agentic-toolkit/internal/usage"
	"github.com/pedromvgomes/agentic-toolkit/internal/usageingest"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

// stateDirOf gives p a store over a fresh state directory and returns the
// directory.
func stateDirOf(t *testing.T, p *pusher) string {
	t.Helper()
	dir := t.TempDir()
	store, err := usagestate.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	p.store = store
	return dir
}

// breakLock puts a directory where the store's usage lock file goes, so every
// operation that takes the lock fails with an error other than ErrBusy.
func breakLock(t *testing.T, stateDir string) {
	t.Helper()
	path := filepath.Join(stateDir, "usage.lock")
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
}

// holdLock takes the store's usage lock for the rest of the test, so every
// operation that takes it gives up with ErrBusy.
func holdLock(t *testing.T, stateDir string) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(stateDir, "usage.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
}

// testToken is a v1 ingest token naming endpoint.
func testToken(t *testing.T, endpoint string) usagetoken.Token {
	t.Helper()
	b64 := base64.RawURLEncoding
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		t.Fatal(err)
	}
	body := "agtk_v1." + b64.EncodeToString([]byte(endpoint)) + ".k1." + b64.EncodeToString(secret)
	sum := sha256.Sum256([]byte(body))
	check := strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:]))[:6]
	tok, err := usagetoken.Parse(body + "." + check)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// stagedPusher is a pusher whose Outbox holds one batch, bound to no
// destination, of a row the endpoint accepts.
func stagedPusher(t *testing.T) (*pusher, string) {
	t.Helper()
	p, _ := stagingSession(t)
	mainPath := filepath.Join(t.TempDir(), "projects", "-p", "s.jsonl")
	if err := os.MkdirAll(filepath.Dir(mainPath), 0o755); err != nil {
		t.Fatal(err)
	}
	line := `{"type":"assistant","sessionId":"s","timestamp":"2026-10-10T06:42:53.777Z","message":{"id":"a","model":"m","stop_reason":"end_turn","usage":{"input_tokens":1}}}` + "\n"
	if err := os.WriteFile(mainPath, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := stateDirOf(t, p)
	if _, _, _, err := p.stageSession(context.Background(), mainPath, map[string]usagestate.ScanRecord{}, usage.Options{}); err != nil {
		t.Fatal(err)
	}
	p.now = time.Now
	return p, dir
}

// ownRootLookup is an environment whose own root is root and which names an
// account.
func ownRootLookup(root string) usage.LookupEnv {
	vars := map[string]string{usage.ConfigDirEnv: root, usage.UserEmailEnv: "me@example.com"}
	return func(key string) (string, bool) {
		v, ok := vars[key]
		return v, ok
	}
}

func TestRunDoesNotStartWithoutAStateDirectory(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", "")
	p := &pusher{env: &Env{Stdout: io.Discard, Stderr: io.Discard}}

	if res := p.run(context.Background()); res.code != pushExitNotStarted || res.err == nil {
		t.Errorf("run = %+v, want the not-started code", res)
	}
}

func TestRunDoesNotStartWhenTheStateDirectoryCannotBeCreated(t *testing.T) {
	base := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(base, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", base)
	p := &pusher{env: &Env{Stdout: io.Discard, Stderr: io.Discard}}

	if res := p.run(context.Background()); res.code != pushExitNotStarted || res.err == nil {
		t.Errorf("run = %+v, want the not-started code", res)
	}
}

func TestReadingAHookPayloadWithNoStdinNamesNoSession(t *testing.T) {
	p := &pusher{env: &Env{}}
	p.readHookPayload(context.Background(), nil)
	if p.hookTranscript != "" || p.hookSession != "" || p.deferredNote != "" {
		t.Errorf("pusher = %+v, want nothing read", p)
	}
}

func TestConfigureRefusesARootWhoseHomeCannotBeResolved(t *testing.T) {
	p := &pusher{
		home: func() (string, error) { return "", errors.New("no home") },
		loadConfig: func() (config.Usage, error) {
			return config.Usage{Accounts: []config.Account{{Root: "~/x"}}}, nil
		},
	}
	res, ok := p.configure()
	if ok || res.code != pushExitNotStarted || !strings.Contains(res.err.Error(), `root "~/x"`) {
		t.Errorf("configure = %+v, %v; want the root named and the run not started", res, ok)
	}
}

func TestConfigureReadsEachAccountsRootCleaned(t *testing.T) {
	root := filepath.Join(t.TempDir(), "work")
	p := &pusher{
		loadConfig: func() (config.Usage, error) {
			return config.Usage{
				Accounts:       []config.Account{{Root: root + "/", UserEmail: "work@example.com"}},
				RequestTimeout: 3 * time.Second,
			}, nil
		},
	}
	if res, ok := p.configure(); !ok {
		t.Fatalf("configure = %+v", res)
	}
	if len(p.roots) != 1 || p.roots[0] != root {
		t.Errorf("roots = %v, want [%s]", p.roots, root)
	}
	if acct, ok := p.accounts[root]; !ok || acct.UserEmail == nil || *acct.UserEmail != "work@example.com" {
		t.Errorf("accounts[%s] = %+v, want the configured account", root, acct)
	}
	if p.requestTimeout != 3*time.Second {
		t.Errorf("requestTimeout = %v, want 3s", p.requestTimeout)
	}
}

func TestTheSessionLookupStandsInTheHookSessionOnlyForAnUnsetSessionID(t *testing.T) {
	p := &pusher{
		hookSession: "from-hook",
		lookup: func(key string) (string, bool) {
			if key == usage.UserEmailEnv {
				return "me@example.com", true
			}
			return "", false
		},
	}
	lookup := p.sessionLookup()
	if v, ok := lookup(usage.SessionIDEnv); !ok || v != "from-hook" {
		t.Errorf("session id = %q, %v; want the hook's", v, ok)
	}
	if v, _ := lookup(usage.UserEmailEnv); v != "me@example.com" {
		t.Errorf("user email = %q, want the environment's", v)
	}
}

func TestBusyIsAQuietSkipInHookMode(t *testing.T) {
	p, dir := stagedPusher(t)
	p.opts = pushOptions{hook: true}

	if res := p.busy(); res.code != 0 || res.err != nil {
		t.Errorf("busy = %+v, want success", res)
	}
	logged, err := os.ReadFile(filepath.Join(dir, "hook.log"))
	if err != nil || !strings.Contains(string(logged), "another run holds the usage state") {
		t.Errorf("hook.log = %q, %v; want the skip logged", logged, err)
	}
}

func TestStageDoesNotStartWhileAnotherRunHoldsTheUsageState(t *testing.T) {
	p, mainPath := stagingSession(t)
	dir := stateDirOf(t, p)
	p.opts = pushOptions{session: mainPath}
	holdLock(t, dir)

	_, res, ok := p.stage(context.Background())
	if ok || res.code != pushExitNotStarted || !strings.Contains(res.err.Error(), "holds the usage state") {
		t.Errorf("stage = %+v, %v; want the run not started, naming the other run", res, ok)
	}
}

func TestStageDoesNotStartWhenTheScanStampsCannotBeRead(t *testing.T) {
	p, mainPath := stagingSession(t)
	dir := stateDirOf(t, p)
	p.opts = pushOptions{session: mainPath}
	breakLock(t, dir)

	if _, res, ok := p.stage(context.Background()); ok || res.code != pushExitNotStarted {
		t.Errorf("stage = %+v, %v; want the run not started", res, ok)
	}
}

func TestStageResolvesARelativeSessionAgainstTheWorkingDirectory(t *testing.T) {
	p, mainPath := stagingSession(t)
	stateDirOf(t, p)
	p.env.WorkDir = filepath.Dir(mainPath)
	p.opts = pushOptions{session: filepath.Base(mainPath)}

	st, res, ok := p.stage(context.Background())
	if !ok || st.staged != 2 {
		t.Errorf("stage = %+v, %+v, %v; want the session's two rows staged", st, res, ok)
	}
}

func TestAHookWhosePayloadNamesAMissingTranscriptWarnsAndStagesNothing(t *testing.T) {
	p, _ := stagingSession(t)
	dir := stateDirOf(t, p)
	p.opts = pushOptions{hook: true}
	p.hookTranscript = filepath.Join(t.TempDir(), "missing.jsonl")

	st, res, ok := p.stage(context.Background())
	if !ok || st.staged != 0 {
		t.Errorf("stage = %+v, %+v, %v; want nothing staged", st, res, ok)
	}
	logged, err := os.ReadFile(filepath.Join(dir, "hook.log"))
	if err != nil || !strings.Contains(string(logged), "is not a transcript that can be read") {
		t.Errorf("hook.log = %q, %v; want the missing transcript logged", logged, err)
	}
}

func TestStageStopsBeforeASessionOnceTheContextHasEnded(t *testing.T) {
	p, mainPath := stagingSession(t)
	stateDirOf(t, p)
	p.opts = pushOptions{session: mainPath}
	ctx := &endsOnErrCall{Context: context.Background(), n: 1}

	st, res, ok := p.stage(ctx)
	if !ok || !st.cut || st.staged != 0 {
		t.Errorf("stage = %+v, %+v, %v; want nothing staged and the staging cut", st, res, ok)
	}
}

func TestStageDoesNotStartWhenTheOutboxCannotBeRead(t *testing.T) {
	p, mainPath := stagingSession(t)
	dir := stateDirOf(t, p)
	p.opts = pushOptions{session: mainPath}
	if err := os.WriteFile(filepath.Join(dir, "outbox"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if _, res, ok := p.stage(context.Background()); ok || res.code != pushExitNotStarted || res.err == nil {
		t.Errorf("stage = %+v, %v; want the run not started", res, ok)
	}
}

func TestStageStopsAtAFullOutboxKeepingWhatFit(t *testing.T) {
	root := t.TempDir()
	mainPath := filepath.Join(root, "projects", "-p", "s.jsonl")
	sub := filepath.Join(root, "projects", "-p", "s", subagentsDir, "agent-1.jsonl")
	branch := strings.Repeat("x", 17<<20)
	for path, id := range map[string]string{mainPath: "a", sub: "b"} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		line := `{"type":"assistant","sessionId":"s","cwd":"` + root + `","gitBranch":"` + branch + `","message":{"id":"` + id + `","model":"m","stop_reason":"end_turn","usage":{"input_tokens":1}}}` + "\n"
		if err := os.WriteFile(path, []byte(line), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stderr := &bytes.Buffer{}
	p := &pusher{
		opts:   pushOptions{session: mainPath},
		lookup: func(string) (string, bool) { return "", false },
		env:    &Env{Stdout: io.Discard, Stderr: stderr},
	}
	stateDirOf(t, p)

	st, res, ok := p.stage(context.Background())
	if !ok || !st.outboxFull || st.staged != 1 {
		t.Errorf("stage = %+v, %+v, %v; want one row staged and the Outbox full", st, res, ok)
	}
	if !strings.Contains(stderr.String(), "the Outbox is full") {
		t.Errorf("stderr = %q, want the full Outbox warned about", stderr)
	}
}

func TestPruningStampsThatFailsIsOnlyWarnedAbout(t *testing.T) {
	p, _ := stagingSession(t)
	dir := stateDirOf(t, p)
	breakLock(t, dir)

	p.pruneStamps()

	if got := p.env.Stderr.(*bytes.Buffer).String(); !strings.Contains(got, "could not prune the scan stamps") {
		t.Errorf("stderr = %q, want the failed prune warned about", got)
	}
}

func TestADegradedRunStagesOnlyUnderTheOwnRootWithAnAccountNamed(t *testing.T) {
	own := t.TempDir()
	inside := filepath.Join(own, "projects", "-p", "s.jsonl")
	if err := os.MkdirAll(filepath.Dir(inside), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(inside, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	p := &pusher{degraded: true, lookup: ownRootLookup(own)}
	if !p.mayStage(inside) {
		t.Errorf("mayStage(%s) = false, want a transcript under the own root staged", inside)
	}
	if p.mayStage(filepath.Join(own, "projects", "-p", "missing.jsonl")) {
		t.Error("mayStage of a transcript that does not exist = true, want false")
	}

	p.lookup = func(key string) (string, bool) {
		if key == usage.ConfigDirEnv {
			return own, true
		}
		return "", false
	}
	if p.mayStage(inside) {
		t.Error("mayStage with no account named = true, want false")
	}
}

func TestWithinOwnRootRefusesWhatCannotBeResolvedUnderIt(t *testing.T) {
	own := t.TempDir()
	elsewhere := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(elsewhere, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	none := &pusher{lookup: func(string) (string, bool) { return "", false }}
	if none.withinOwnRoot(elsewhere) {
		t.Error("withinOwnRoot with no own root = true, want false")
	}
	p := &pusher{lookup: ownRootLookup(own)}
	if p.withinOwnRoot(elsewhere) {
		t.Error("withinOwnRoot with no projects directory = true, want false")
	}
	if err := os.Mkdir(filepath.Join(own, "projects"), 0o755); err != nil {
		t.Fatal(err)
	}
	if p.withinOwnRoot(elsewhere) {
		t.Error("withinOwnRoot of a transcript outside the own root = true, want false")
	}
	if p.withinOwnRoot(filepath.Join(own, "projects")) {
		t.Error("withinOwnRoot of the projects directory itself = true, want false")
	}
}

func TestRecentTranscriptsListsOnlyTranscriptsAndEachOnce(t *testing.T) {
	root := t.TempDir()
	main := filepath.Join(root, "projects", "-p", "s.jsonl")
	for _, path := range []string{main, filepath.Join(root, "projects", "-p", "notes.txt")} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(main, filepath.Join(root, "projects", "-p", "link.jsonl")); err != nil {
		t.Fatal(err)
	}

	got := recentTranscripts(context.Background(), []string{root, root}, time.Time{})
	if len(got) != 1 || got[0] != main {
		t.Errorf("recentTranscripts = %v, want [%s]", got, main)
	}
}

func TestSessionFilesOfAMissingSessionAreUnchangedAndUndated(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "s.jsonl")
	if !sessionModTime(missing).IsZero() {
		t.Error("sessionModTime of a missing transcript is not the zero time")
	}
	if sessionChanged(missing, nil) {
		t.Error("sessionChanged of a missing transcript = true, want false")
	}
}

func TestSessionFilesSkipADirectoryNamedLikeASubagentTranscript(t *testing.T) {
	root := t.TempDir()
	main := filepath.Join(root, "s.jsonl")
	if err := os.MkdirAll(filepath.Join(root, "s", subagentsDir, "agent-x.jsonl"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := sessionFiles(main); len(got) != 1 || got[0] != main {
		t.Errorf("sessionFiles = %v, want the main transcript alone", got)
	}
}

func TestStagingAMissingSessionWarnsAndStagesNothing(t *testing.T) {
	p, _ := stagingSession(t)
	missing := filepath.Join(t.TempDir(), "s.jsonl")

	n, _, read, err := p.stageSession(context.Background(), missing, map[string]usagestate.ScanRecord{}, usage.Options{})
	if err != nil || n != 0 || read {
		t.Errorf("stageSession = %d, %v, %v; want nothing staged and nothing read", n, read, err)
	}
	if got := p.env.Stderr.(*bytes.Buffer).String(); !strings.Contains(got, missing) {
		t.Errorf("stderr = %q, want the missing transcript named", got)
	}
}

// cwdlessSession stages a session whose main transcript names no cwd, then
// adds a subagent transcript naming none either, so the next stage reads the
// unchanged main transcript for its cwd.
func cwdlessSession(t *testing.T) (*pusher, string) {
	t.Helper()
	root := t.TempDir()
	mainPath := filepath.Join(root, "projects", "-p", "s.jsonl")
	if err := os.MkdirAll(filepath.Dir(mainPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mainPath, []byte(assistantLine("a", "")), 0o600); err != nil {
		t.Fatal(err)
	}
	p := &pusher{
		lookup: func(string) (string, bool) { return "", false },
		env:    &Env{Stdout: io.Discard, Stderr: &bytes.Buffer{}},
	}
	stateDirOf(t, p)
	if n := stageAgain(t, p, mainPath); n != 1 {
		t.Fatalf("staged %d rows, want 1", n)
	}
	sub := filepath.Join(root, "projects", "-p", "s", subagentsDir, "agent-1.jsonl")
	if err := os.MkdirAll(filepath.Dir(sub), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sub, []byte(assistantLine("b", "")), 0o600); err != nil {
		t.Fatal(err)
	}
	return p, mainPath
}

func TestASessionNamingNoCwdIsStagedWithNoProject(t *testing.T) {
	p, mainPath := cwdlessSession(t)

	if n := stageAgain(t, p, mainPath); n != 1 {
		t.Fatalf("staged %d rows, want 1", n)
	}
	if r := pendingRows(t, p)["b"]; r.Project != nil {
		t.Errorf("row b project = %q, want none", *r.Project)
	}
}

func TestAnUnchangedMainTranscriptThatCannotBeReadForItsCwdIsWarnedAbout(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a mode-000 file")
	}
	p, mainPath := cwdlessSession(t)
	if err := os.Chmod(mainPath, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(mainPath, 0o600) })

	if n := stageAgain(t, p, mainPath); n != 1 {
		t.Fatalf("staged %d rows, want 1", n)
	}
	if got := p.env.Stderr.(*bytes.Buffer).String(); !strings.Contains(got, mainPath) {
		t.Errorf("stderr = %q, want the unreadable transcript named", got)
	}
}

func TestASessionEndedAtAnyCheckStagesOnlyWhatItReports(t *testing.T) {
	for n := 1; n <= 40; n++ {
		p, mainPath := cwdlessSession(t)
		recs, err := p.store.ScanRecords()
		if err != nil {
			t.Fatal(err)
		}
		ctx := &endsOnErrCall{Context: context.Background(), n: n}

		staged, _, _, err := p.stageSession(ctx, mainPath, recs, usage.Options{})
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("check %d: err = %v, want nil or context.Canceled", n, err)
		}
		if got := len(pendingRows(t, p)) - 1; got != staged {
			t.Errorf("check %d: %d rows newly pending, stageSession reported %d", n, got, staged)
		}
	}
}

func TestFirstCwdOfAMissingTranscriptIsAnError(t *testing.T) {
	if _, err := firstCwd(context.Background(), filepath.Join(t.TempDir(), "s.jsonl")); err == nil {
		t.Error("firstCwd of a missing transcript returned no error")
	}
}

func TestSendDoesNotStartWhenTheDeliveryLockCannotBeOpened(t *testing.T) {
	p, dir := stagedPusher(t)
	if err := os.Mkdir(filepath.Join(dir, "deliver.lock"), 0o700); err != nil {
		t.Fatal(err)
	}
	if res := p.send(context.Background(), usagetoken.Token{}, staging{}); res.code != pushExitNotStarted {
		t.Errorf("send = %+v, want the not-started code", res)
	}
}

func TestSendDoesNotStartWhenTheOutboxCannotBeRead(t *testing.T) {
	p, dir := stagedPusher(t)
	breakLock(t, dir)
	if res := p.send(context.Background(), usagetoken.Token{}, staging{}); res.code != pushExitNotStarted {
		t.Errorf("send = %+v, want the not-started code", res)
	}
}

func TestSendSkipsWhileAnotherRunHoldsTheUsageState(t *testing.T) {
	p, dir := stagedPusher(t)
	holdLock(t, dir)
	if res := p.send(context.Background(), usagetoken.Token{}, staging{}); res.code != pushExitNotStarted || !strings.Contains(res.err.Error(), "holds the usage state") {
		t.Errorf("send = %+v, want the not-started code naming the other run", res)
	}
}

func TestSendWithNoTokenToSendWithIsMisconfiguredAndRecordsAFailure(t *testing.T) {
	p, _ := stagedPusher(t)
	if res := p.send(context.Background(), usagetoken.Token{}, staging{}); res.code != pushExitMisconfigured {
		t.Errorf("send = %+v, want the misconfigured code", res)
	}
	if st, err := p.store.FlushState(); err != nil || st.LastFailure.IsZero() {
		t.Errorf("FlushState = %+v, %v; want the failure stamped", st, err)
	}
}

func TestSendStopsWhenABatchCannotBeBound(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only directory")
	}
	p, dir := stagedPusher(t)
	outbox := filepath.Join(dir, "outbox")
	if err := os.Chmod(outbox, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(outbox, 0o700) })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("a batch that could not be bound was sent")
	}))
	t.Cleanup(srv.Close)

	if res := p.send(context.Background(), testToken(t, srv.URL), staging{}); res.code != pushExitNotStarted || res.err == nil {
		t.Errorf("send = %+v, want the not-started code", res)
	}
}

func TestSendFailsWhenADeliveredBatchCannotBeRecorded(t *testing.T) {
	p, dir := stagedPusher(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		breakLock(t, dir)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"schema_version":1,"accepted":1,"rejected":[],"token":{"state":"active","expires_at":null}}`)
	}))
	t.Cleanup(srv.Close)

	res := p.send(context.Background(), testToken(t, srv.URL), staging{})
	if res.code != pushExitDelivery || !strings.Contains(res.err.Error(), "record a delivered batch") {
		t.Errorf("send = %+v, want the delivery code naming the batch that was not recorded", res)
	}
}

func TestDeliverSkipsABatchGoneFromTheOutbox(t *testing.T) {
	p, _ := stagedPusher(t)
	tok := testToken(t, "http://127.0.0.1:1")
	sender, err := usageingest.NewSender(tok, usageingest.Options{})
	if err != nil {
		t.Fatal(err)
	}
	gone := usagestate.Batch{Number: 99, ID: "gone"}

	fr, stop, ackErr, err := p.deliver(context.Background(), sender, []usagestate.Batch{gone}, tok.Destination())
	if stop != nil || ackErr != nil || err != nil || fr.Acked != 0 {
		t.Errorf("deliver = %+v, %v, %v, %v; want the batch skipped", fr, stop, ackErr, err)
	}
}

func TestDeliverStopsWhileAnotherRunHoldsTheUsageState(t *testing.T) {
	p, dir := stagedPusher(t)
	batches, err := p.store.Pending()
	if err != nil {
		t.Fatal(err)
	}
	tok := testToken(t, "http://127.0.0.1:1")
	sender, err := usageingest.NewSender(tok, usageingest.Options{})
	if err != nil {
		t.Fatal(err)
	}
	holdLock(t, dir)

	_, stop, _, _ := p.deliver(context.Background(), sender, batches, tok.Destination())
	if stop == nil || stop.code != pushExitNotStarted {
		t.Errorf("deliver stop = %+v, want the not-started code", stop)
	}
}

func TestAFailedSendThatIsNotAnIngestErrorEndsWithTheDeliveryCode(t *testing.T) {
	if got := sendExitCode(errors.New("connection reset")); got != pushExitDelivery {
		t.Errorf("sendExitCode = %d, want %d", got, pushExitDelivery)
	}
}
