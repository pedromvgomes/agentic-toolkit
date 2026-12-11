package tests

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/cli"
)

func TestUsagePushWithNoModeIsAUsageError(t *testing.T) {
	env, stdout, stderr := appEnv(t)
	code := cli.ExecuteApp(cli.Options{Env: env}, []string{"usage", "push"})
	if code != usageErrorExit {
		t.Fatalf("exit %d, want %d; stdout %q, stderr %q", code, usageErrorExit, stdout, stderr)
	}
	if !strings.Contains(stderr.String(), "--session, --all, --hook or --rebind-pending") {
		t.Errorf("stderr = %q, want the modes named", stderr)
	}
}

func TestUsagePushWithANegativeMinIntervalIsAUsageError(t *testing.T) {
	env, stdout, stderr := appEnv(t)
	code := cli.ExecuteApp(cli.Options{Env: env}, []string{"usage", "push", "--all", "--min-interval", "-1s"})
	if code != usageErrorExit {
		t.Fatalf("exit %d, want %d; stdout %q, stderr %q", code, usageErrorExit, stdout, stderr)
	}
	if !strings.Contains(stderr.String(), "--min-interval must not be negative") {
		t.Errorf("stderr = %q, want the negative interval named", stderr)
	}
}

func TestUsagePushExitsOneWhenTheConfiguredRootsCollide(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	cfg := "usage:\n  accounts:\n" +
		"    - harness: claude-code\n      root: ~/x\n      user_email: a@example.com\n" +
		"    - harness: claude-code\n      root: " + filepath.Join(home, "x") + "\n      user_email: b@example.com\n"

	run := runBinaryWith(t, binaryOptions{Home: home, Config: cfg}, "usage", "push", "--all")

	if run.Code != 1 {
		t.Fatalf("exit %d, want 1; stdout %q, stderr %q", run.Code, run.Stdout, run.Stderr)
	}
	if !strings.Contains(run.Stderr, "more than one account for") {
		t.Errorf("stderr = %q, want the duplicate root named", run.Stderr)
	}
}

func TestUsagePushExitsOneWhenNoConfigurationDirectoryCanBeResolved(t *testing.T) {
	t.Parallel()
	home := t.TempDir()

	run := runBinaryWith(t, binaryOptions{
		Home: home,
		Env:  []string{"HOME=", "XDG_CONFIG_HOME=", "XDG_STATE_HOME=" + filepath.Join(home, ".state")},
	}, "usage", "push", "--all")

	if run.Code != 1 {
		t.Fatalf("exit %d, want 1; stdout %q, stderr %q", run.Code, run.Stdout, run.Stderr)
	}
	if !strings.Contains(run.Stderr, "config") {
		t.Errorf("stderr = %q, want the configuration named", run.Stderr)
	}
}

func TestUsagePushExitsOneWhenTheConfigurationCannotBeRead(t *testing.T) {
	t.Parallel()
	run := runBinaryWith(t, binaryOptions{Config: "usage:\n  not_a_key: [\n"}, "usage", "push", "--all")

	if run.Code != 1 {
		t.Fatalf("exit %d, want 1; stdout %q, stderr %q", run.Code, run.Stdout, run.Stderr)
	}
}

func TestUsagePushHookStagesNothingWhenConfigCannotBeReadAndTheEnvironmentNamesNoAccount(t *testing.T) {
	t.Parallel()
	srv := newIngestServer(t, acceptEvery)
	token, _ := pushToken(t, srv.URL)

	run := runPush(t, pushCase{mode: pushModes[1], opts: binaryOptions{Token: token, Config: "usage:\n  not_a_key: [\n"}})

	wantPushCode(t, pushModes[1], run, 0)
	if srv.requests() != 0 {
		t.Errorf("the endpoint was sent %d requests, want none", srv.requests())
	}
	if log := stateFile(t, run, "hook.log"); !strings.Contains(log, "staging nothing") {
		t.Errorf("hook.log = %q, want the run logged as staging nothing", log)
	}
}

func TestUsagePushHookWithAnEmptyPayloadStagesNoSession(t *testing.T) {
	t.Parallel()
	srv := newIngestServer(t, acceptEvery)
	token, _ := pushToken(t, srv.URL)

	run := runBinaryWith(t, binaryOptions{Token: token, Transcripts: map[string]string{pushTranscriptRel: pushTranscript}},
		"usage", "push", "--hook")

	wantPushCode(t, pushModes[1], run, 0)
	if srv.requests() != 0 {
		t.Errorf("the endpoint was sent %d requests, want none", srv.requests())
	}
}

func TestUsagePushHookLogsAPayloadThatIsNotJSON(t *testing.T) {
	t.Parallel()
	srv := newIngestServer(t, acceptEvery)
	token, _ := pushToken(t, srv.URL)

	run := runBinaryWith(t, binaryOptions{Token: token, Stdin: "not json"}, "usage", "push", "--hook")

	wantPushCode(t, pushModes[1], run, 0)
	if log := stateFile(t, run, "hook.log"); !strings.Contains(log, "the hook payload is not JSON") {
		t.Errorf("hook.log = %q, want the payload logged as not JSON", log)
	}
}

func TestUsagePushSkipsARunWithinMinIntervalOfTheLastFlush(t *testing.T) {
	t.Parallel()
	srv := newIngestServer(t, acceptEvery)
	token, _ := pushToken(t, srv.URL)
	first := runPush(t, pushCase{mode: pushModes[0], opts: binaryOptions{Token: token}})
	wantPushCode(t, pushModes[0], first, 0)

	again := runBinaryWith(t, binaryOptions{Home: first.Home, Token: token}, "usage", "push", "--all", "--min-interval", "1h")

	if again.Code != 0 || !strings.Contains(again.Stdout, "skipped: the last flush was at") {
		t.Errorf("exit %d, stdout %q, stderr %q; want a skip naming the last flush", again.Code, again.Stdout, again.Stderr)
	}
	if srv.requests() != 1 {
		t.Errorf("the endpoint was sent %d requests, want the first run's alone", srv.requests())
	}
}

func TestUsagePushHookCoolsDownAfterAFailedFlush(t *testing.T) {
	t.Parallel()
	srv := newIngestServer(t, func(int, []ingestRow, *http.Request) (int, string) {
		return http.StatusUnauthorized, `{"error":"unauthorized"}`
	})
	token, _ := pushToken(t, srv.URL)
	first := runPush(t, pushCase{mode: pushModes[1], opts: binaryOptions{Token: token}})
	wantPushCode(t, pushModes[1], first, 0)

	again := runPush(t, pushCase{mode: pushModes[1], opts: binaryOptions{Home: first.Home, Token: token}})

	wantPushCode(t, pushModes[1], again, 0)
	if log := stateFile(t, again, "hook.log"); !strings.Contains(log, "skipped: cooling down") {
		t.Errorf("hook.log = %q, want the second hook logged as cooling down", log)
	}
	if srv.requests() != 1 {
		t.Errorf("the endpoint was sent %d requests, want the first hook's alone", srv.requests())
	}
}

func TestUsagePushExitsOneWhenTheNamedSessionCannotBeRead(t *testing.T) {
	t.Parallel()
	srv := newIngestServer(t, acceptEvery)
	token, _ := pushToken(t, srv.URL)

	run := runBinaryWith(t, binaryOptions{Token: token}, "usage", "push", "--session", "missing.jsonl")

	if run.Code != 1 || !strings.Contains(run.Stderr, "is not a transcript that can be read") {
		t.Errorf("exit %d, stderr %q; want 1 naming the transcript", run.Code, run.Stderr)
	}
}

func TestUsagePushExitsOneWhenTheStateDirectoryIsAFile(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	writeFileMode(t, filepath.Join(home, ".state", "agentic-toolkit"), "", 0o600)

	run := runBinaryWith(t, binaryOptions{Home: home}, "usage", "push", "--all")

	if run.Code != 1 {
		t.Fatalf("exit %d, want 1; stdout %q, stderr %q", run.Code, run.Stdout, run.Stderr)
	}
}

func TestUsagePushExitsOneWhenNoStateDirectoryCanBeLocated(t *testing.T) {
	t.Parallel()
	run := runBinaryWith(t, binaryOptions{Env: []string{"HOME=", "XDG_STATE_HOME="}}, "usage", "push", "--all")

	if run.Code != 1 || !strings.Contains(run.Stderr, "home") {
		t.Errorf("exit %d, stderr %q; want 1 naming the home directory", run.Code, run.Stderr)
	}
}
