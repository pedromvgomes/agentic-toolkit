package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/sessionreg"
)

type promptRun struct {
	code           int
	stdout, stderr string
}

// sessionPrompt runs `session prompt args...` with config as the user's
// config.yaml and directories of the test's own.
func sessionPrompt(t *testing.T, config, stdin string, terminal bool, args ...string) promptRun {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "agentic-toolkit", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	env := envWith(map[string]string{"HOME": dir, "XDG_CONFIG_HOME": dir, "XDG_STATE_HOME": dir})
	var out, errOut bytes.Buffer
	env.Stdin, env.Stdout, env.Stderr, env.WorkDir = strings.NewReader(stdin), &out, &errOut, dir
	env.Terminal = func(spec.Stream) bool { return terminal }
	code := ExecuteApp(Options{Env: env}, append([]string{"session", "prompt"}, args...))
	return promptRun{code, out.String(), errOut.String()}
}

func portConfig(port int) string {
	return "usage:\n  collector_port: " + strconv.Itoa(port) + "\n"
}

// promptDaemon answers as the collector and records each posted body. With
// hang set it takes a post and never answers it.
func promptDaemon(t *testing.T, hang bool) (config string, posts chan string) {
	t.Helper()
	posts = make(chan string, 16)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/identity" {
			_, _ = w.Write([]byte(`{"daemon":"` + sessionreg.IdentityName + `"}`))
			return
		}
		data, _ := io.ReadAll(r.Body)
		posts <- r.URL.Path + " " + string(data)
		if hang {
			<-release
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)
	// Runs before the server's Close, which waits for the handler.
	t.Cleanup(func() { close(release) })
	return portConfig(srv.Listener.Addr().(*net.TCPAddr).Port), posts
}

func promptInput(t *testing.T, sessionID, promptID, prompt string) string {
	t.Helper()
	b, err := json.Marshal(map[string]string{"session_id": sessionID, "prompt_id": promptID, "prompt": prompt})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const notification = "<task-notification>\n<task-id>b1</task-id>\n<tool-use-id>toolu_1</tool-use-id>\n<summary>secret words</summary>\n</task-notification>"

func silentSuccess(t *testing.T, name string, run promptRun) {
	t.Helper()
	if run != (promptRun{}) {
		t.Errorf("%s: exit %d, stdout %q, stderr %q; want a silent success", name, run.code, run.stdout, run.stderr)
	}
}

func TestSessionPromptPostsAWakeUpWithoutItsText(t *testing.T) {
	config, posts := promptDaemon(t, false)
	silentSuccess(t, "wake-up", sessionPrompt(t, config, promptInput(t, "s1", "q1", notification), false))
	if len(posts) != 1 {
		t.Fatalf("%d posts, want 1", len(posts))
	}
	want := `/v1/prompts {"session_id":"s1","prompt_id":"q1","tool_use_id":"toolu_1"}`
	if got := <-posts; got != want {
		t.Errorf("post = %q, want %q", got, want)
	}
}

func TestSessionPromptPostsAnyOtherPromptWithoutAToolUseID(t *testing.T) {
	config, posts := promptDaemon(t, false)
	want := `/v1/prompts {"session_id":"s1","prompt_id":"q1","tool_use_id":""}`
	for name, prompt := range map[string]string{
		"typed":             "fix the build",
		"quoted later":      "why does " + notification + " appear?",
		"no tool use id":    "<task-notification><task-id>b1</task-id></task-notification>",
		"empty tool use id": "<task-notification><task-id>b1</task-id><tool-use-id></tool-use-id>",
		"unclosed tool use": "<task-notification><task-id>b1</task-id><tool-use-id>toolu_1",
		"not an id":         "<task-notification><task-id>b1</task-id><tool-use-id>secret words</tool-use-id>",
		"quoted in an event": "<task-notification>\n<task-id>b1</task-id>\n<summary>Monitor event: \"log\"</summary>\n" +
			"<event>saw <tool-use-id>toolu_1</tool-use-id></event>\n</task-notification>",
	} {
		silentSuccess(t, name, sessionPrompt(t, config, promptInput(t, "s1", "q1", prompt), false))
		if len(posts) != 1 {
			t.Fatalf("%s: %d posts, want 1", name, len(posts))
		}
		if got := <-posts; got != want {
			t.Errorf("%s: post = %q, want %q", name, got, want)
		}
	}
}

func TestSessionPromptPostsNothingWithoutAUsableInput(t *testing.T) {
	config, posts := promptDaemon(t, false)
	for name, stdin := range map[string]string{
		"no session id":       promptInput(t, "", "q1", notification),
		"no prompt id":        promptInput(t, "s1", "", notification),
		"malformed":           `{"session_id":"s1","prompt":`,
		"empty input":         "",
		"mistyped session id": `{"session_id":1,"prompt_id":"q1","prompt":"fix"}`,
	} {
		silentSuccess(t, name, sessionPrompt(t, config, stdin, false))
	}
	silentSuccess(t, "terminal", sessionPrompt(t, config, promptInput(t, "s1", "q1", notification), true))
	if n := len(posts); n != 0 {
		t.Errorf("%d posts, want none; first %q", n, <-posts)
	}
}

func TestSessionPromptIsSilentWhenTheReportCannotBeMade(t *testing.T) {
	stdin := promptInput(t, "s1", "q1", notification)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	silentSuccess(t, "no daemon", sessionPrompt(t, portConfig(port), stdin, false))
	silentSuccess(t, "broken config", sessionPrompt(t, "usage: [", stdin, false))
}

// The bound stays under ProbeTimeout and the post's own, so only the command's
// ends this wait in time.
func TestSessionPromptGivesUpOnASlowDaemon(t *testing.T) {
	config, posts := promptDaemon(t, true)
	start := time.Now()
	silentSuccess(t, "slow daemon", sessionPrompt(t, config, promptInput(t, "s1", "q1", notification), false))
	if took := time.Since(start); took >= sessionreg.ProbeTimeout {
		t.Errorf("took %v", took)
	}
	if len(posts) != 1 {
		t.Errorf("%d posts, want 1", len(posts))
	}
}

func TestSessionPromptRefusesAWrongCommandLine(t *testing.T) {
	for _, arg := range []string{"--nope", "extra"} {
		run := sessionPrompt(t, "", "", false, arg)
		if run.code != 2 || run.stdout != "" || run.stderr == "" {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want a usage error", arg, run.code, run.stdout, run.stderr)
		}
	}
}
