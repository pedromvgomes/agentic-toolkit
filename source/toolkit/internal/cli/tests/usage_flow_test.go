package tests

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagerow"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

// flowIngest is a stub ingest service that keeps every row posted to it.
type flowIngest struct {
	url  string
	mu   sync.Mutex
	rows []usagerow.Row
	auth []string
}

// newFlowIngest serves a stub that answers status. A 200 rejects the row whose
// request id is reject and accepts the others. A status of 0 never answers.
func newFlowIngest(t *testing.T, status int, reject string) *flowIngest {
	t.Helper()
	in := &flowIngest{}
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var batch struct {
			Rows []usagerow.Row `json:"rows"`
		}
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &batch); err != nil {
			t.Errorf("ingest got a body that is not a batch: %v", err)
		}
		in.mu.Lock()
		in.rows = append(in.rows, batch.Rows...)
		in.auth = append(in.auth, r.Header.Get("Authorization"))
		in.mu.Unlock()
		switch status {
		case 0:
			select {
			case <-r.Context().Done():
			case <-release:
			}
		case http.StatusOK:
			accepted, rejected := 0, []map[string]string{}
			for _, row := range batch.Rows {
				if row.RequestID == reject {
					rejected = append(rejected, map[string]string{"request_id": reject, "reason": "no such model"})
					continue
				}
				accepted++
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"schema_version": 1, "accepted": accepted, "rejected": rejected,
				"token": map[string]any{"state": "active", "expires_at": nil},
			})
		default:
			w.WriteHeader(status)
		}
	}))
	t.Cleanup(srv.Close)
	// Runs before Close, which waits for the handlers still blocked.
	t.Cleanup(func() { close(release) })
	in.url = srv.URL
	return in
}

func (in *flowIngest) received() ([]usagerow.Row, []string) {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.rows, in.auth
}

// startFlowSession runs the session-start hook command as Claude Code would,
// with agtk installed where the hook looks for it, and returns the monitor home,
// which holds the collector's port, and the state directory. The collector it starts is stopped when the
// test ends.
func startFlowSession(t *testing.T, agtk, hook string, in *flowIngest, usage string) (h *monitorHome, state string) {
	t.Helper()
	h = statusHome(t, in.url, usage+"auto_update:\n  enabled: false\n")
	home := h.opts.Home
	writeFileMode(t, filepath.Join(home, ".config", "agentic-toolkit", "config.yaml"), h.opts.Config, 0o600)
	if err := os.MkdirAll(filepath.Join(home, ".local", "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(agtk, filepath.Join(home, ".local", "bin", "agtk")); err != nil {
		t.Fatal(err)
	}
	project := t.TempDir()
	runGitOK(t, project, "init", "-q")
	runGitOK(t, project, "remote", "add", "origin", "https://github.com/acme/widget.git")

	cmd := exec.Command("sh", "-c", hook)
	cmd.Dir = project
	cmd.Env = append([]string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + home + "/.config",
		"XDG_STATE_HOME=" + home + "/.state",
		"XDG_CACHE_HOME=" + home + "/.cache",
		"GIT_CONFIG_NOSYSTEM=1",
		"CLAUDE_ENV_FILE=" + filepath.Join(home, "claude-env"),
		"CLAUDE_PROJECT_DIR=" + project,
		"CLAUDE_CODE_REMOTE=true",
		"AGTK_PROJECT=flow-project",
	}, h.opts.Env...)
	cmd.Stdin = strings.NewReader(`{"session_id":"sess-flow","cwd":"` + project + `"}`)
	if out, err := cmd.CombinedOutput(); err != nil || len(out) != 0 {
		t.Fatalf("session-start hook: %v, output %q", err, out)
	}
	return h, filepath.Join(home, ".state", "agentic-toolkit", "usage")
}

// postRequests posts one OTLP logs export holding an api_request event per id
// and returns the status the collector answers.
func postRequests(t *testing.T, h *monitorHome, ids ...string) int {
	t.Helper()
	records := make([]string, len(ids))
	for i, id := range ids {
		records[i] = fmt.Sprintf(`{"attributes":[`+
			`{"key":"event.name","value":{"stringValue":"api_request"}},`+
			`{"key":"request_id","value":{"stringValue":%q}},`+
			`{"key":"session.id","value":{"stringValue":"sess-flow"}},`+
			`{"key":"event.timestamp","value":{"stringValue":"2026-12-20T09:00:00Z"}},`+
			`{"key":"model","value":{"stringValue":"claude-haiku-4-5-20251001"}},`+
			`{"key":"input_tokens","value":{"intValue":"7"}}]}`, id)
	}
	body := `{"resourceLogs":[{"scopeLogs":[{"logRecords":[` + strings.Join(records, ",") + `]}]}]}`
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Post("http://127.0.0.1:"+h.port(t)+"/v1/logs", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("post the export as soon as the hook returns: %v", err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

// awaitReport reads the state directory until done accepts it.
func awaitReport(t *testing.T, state string, done func(usagestate.Report) bool) usagestate.Report {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		rep, err := usagestate.ReadReport(state, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if done(rep) {
			return rep
		}
		if time.Now().After(deadline) {
			t.Fatalf("the state never settled: %+v", rep)
		}
	}
}

func TestTheUsageStackDeliversASessionsRequestsToIngest(t *testing.T) {
	hook, _ := usageHookCommands(t)
	agtk := filepath.Join(t.TempDir(), "agtk")
	build := exec.Command("go", "build", "-o", agtk, "./cmd/agtk")
	build.Dir = filepath.Join(repoRoot(t), "source", "toolkit")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build agtk: %v\n%s", err, out)
	}

	t.Run("a row carries the session's repo, project and environment", func(t *testing.T) {
		in := newFlowIngest(t, http.StatusOK, "")
		h, state := startFlowSession(t, agtk, hook, in, "")

		if code := postRequests(t, h, "req-1"); code != http.StatusOK {
			t.Fatalf("the export was answered %d", code)
		}
		awaitReport(t, state, func(r usagestate.Report) bool { return !r.Flush.LastFlush.IsZero() })

		rows, auth := in.received()
		if len(rows) != 1 {
			t.Fatalf("ingest got %d rows, want 1: %+v", len(rows), rows)
		}
		row := rows[0]
		if row.RequestID != "req-1" || row.SessionID != "sess-flow" || row.InputTokens != 7 ||
			row.Repo == nil || *row.Repo != "acme/widget" ||
			row.Project == nil || *row.Project != "flow-project" ||
			row.MonitoringEnvironment != "CLAUDE_CLOUD" {
			t.Errorf("row = %+v", row)
		}
		if want := "Bearer " + strings.TrimPrefix(h.opts.Env[0], "AGTK_USAGE_TOKEN="); auth[0] != want {
			t.Error("ingest was not sent the session's token")
		}
	})

	t.Run("a rejected row is counted and the other accepted", func(t *testing.T) {
		in := newFlowIngest(t, http.StatusOK, "req-2")
		h, state := startFlowSession(t, agtk, hook, in, "")

		postRequests(t, h, "req-1", "req-2")
		rep := awaitReport(t, state, func(r usagestate.Report) bool { return !r.Flush.LastFlush.IsZero() })

		if rows, _ := in.received(); len(rows) != 2 {
			t.Errorf("ingest got %d rows, want 2 sent once", len(rows))
		}
		if want := (usagestate.Counters{RejectedRows: 1}); rep.Counters != want || rep.PendingRows != 0 {
			t.Errorf("counters %+v with %d rows pending, want %+v and none", rep.Counters, rep.PendingRows, want)
		}
		if log := readFile(t, filepath.Join(state, "rejected.log")); !strings.Contains(log, "req-2") || strings.Contains(log, "req-1") {
			t.Errorf("rejected.log = %q, want req-2 alone", log)
		}
	})

	for _, tc := range []struct {
		name   string
		status int
	}{
		{"refuses the token", http.StatusUnauthorized},
		{"never answers", 0},
	} {
		t.Run("rows are kept when ingest "+tc.name, func(t *testing.T) {
			in := newFlowIngest(t, tc.status, "")
			h, state := startFlowSession(t, agtk, hook, in, "  request_timeout: 300ms\n")

			if code := postRequests(t, h, "req-1", "req-2"); code != http.StatusOK {
				t.Errorf("the export was answered %d, want 200 for held rows", code)
			}
			rep := awaitReport(t, state, func(r usagestate.Report) bool { return !r.Flush.LastFailure.IsZero() })

			if rep.PendingRows != 2 || rep.Counters != (usagestate.Counters{}) {
				t.Errorf("%d rows pending, counters %+v; want 2 and none let go", rep.PendingRows, rep.Counters)
			}
		})

		t.Run("rows are counted lost with no outbox when ingest "+tc.name, func(t *testing.T) {
			in := newFlowIngest(t, tc.status, "")
			h, state := startFlowSession(t, agtk, hook, in, "  request_timeout: 300ms\n  outbox_max_bytes: 0\n")

			if code := postRequests(t, h, "req-1", "req-2"); code != http.StatusServiceUnavailable {
				t.Errorf("the export was answered %d, want 503", code)
			}
			rep := awaitReport(t, state, func(r usagestate.Report) bool { return r.Counters.LostRows != 0 })

			if want := (usagestate.Counters{LostRows: 2}); rep.Counters != want || rep.PendingRows != 0 {
				t.Errorf("counters %+v with %d rows pending, want %+v and none", rep.Counters, rep.PendingRows, want)
			}
		})
	}
}
