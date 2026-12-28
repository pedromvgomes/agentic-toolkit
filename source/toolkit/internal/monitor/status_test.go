package monitor

import (
	"context"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/sessionreg"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagerow"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

const (
	statusVersion = "v1.2.3"
	statusTimeout = 300 * time.Millisecond
	statusBound   = int64(1 << 20)
)

var statusSecret = base64.RawURLEncoding.EncodeToString(make([]byte, 32))

// ingestStub answers POST /v1/ingest as mode says.
func ingestStub(t *testing.T, mode string) string {
	t.Helper()
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		ok := func(state, expires string) {
			fmt.Fprintf(w, `{"schema_version":1,"accepted":0,"rejected":[],"token":{"state":%q,"expires_at":%s}}`, state, expires)
		}
		switch mode {
		case "accepts":
			ok("active", "null")
		case "expiring":
			ok("expiring", `"2030-01-02T03:04:05Z"`)
		case "401":
			w.WriteHeader(http.StatusUnauthorized)
		case "revoked":
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"schema_version":1,"token":{"state":"revoked","expires_at":null}}`)
		case "404":
			w.WriteHeader(http.StatusNotFound)
		case "500":
			w.WriteHeader(http.StatusInternalServerError)
		case "silent":
			<-release
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	return srv.URL
}

func statusToken(t *testing.T, endpoint string) usagetoken.Token {
	t.Helper()
	body := "agtk_v1." + base64.RawURLEncoding.EncodeToString([]byte(endpoint)) + ".k_status." + statusSecret
	sum := sha256.Sum256([]byte(body))
	check := strings.ToLower(base32.StdEncoding.EncodeToString(sum[:]))[:6]
	tok, err := usagetoken.Parse(body + "." + check)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func serverPort(t *testing.T, url string) int {
	t.Helper()
	_, p, err := net.SplitHostPort(strings.TrimPrefix(url, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(p)
	if err != nil {
		t.Fatal(err)
	}
	return port
}

type statusCase struct {
	ingest string // "" is accepts; "down" is nothing listening
	port   string // "" is the daemon, "none", "foreign", "silent", "closes"
	// token is "" for a good one, "none", "malformed", "insecure" or "symlink",
	// a link leading out of the state directory.
	token  string
	daemon func(*sessionreg.Result)
	// record is the pid file, "" for one naming the daemon and its port, "none"
	// for no file, "pid" or "port" for one naming another.
	record string
	// bound is the configured outbox bound, nil for statusBound.
	bound *int64
	// state is given a Store bound to the destination of the case's token.
	state   func(t *testing.T, s *usagestate.Store)
	corrupt string // a state file to write garbage into
	// moveAside has the store read the Outbox after, which moves a corrupt
	// batch aside.
	moveAside bool

	healthy bool
	// want are the findings in order, each as "severity: part of text | part of next".
	want  []string
	check func(t *testing.T, st Status)
}

func failedAfterFlush(t *testing.T, s *usagestate.Store) {
	must(t, s.RecordFlush(time.Now().Add(-time.Hour)))
	must(t, s.RecordFailure(time.Now(), "usageingest: HTTP 500\x1b[2J\nforged"))
}

// failedElsewhere is failedAfterFlush for another destination than the
// daemon's and the token's.
func failedElsewhere(t *testing.T, s *usagestate.Store) {
	failedAfterFlush(t, s.WithDestination("sha256:other"))
}

func wantNoStamps(t *testing.T, st Status) {
	if !st.LastFlush.IsZero() || !st.LastFailure.IsZero() || st.FailureReason != "" {
		t.Errorf("stamps of another destination are shown: %+v", st)
	}
}

func flushedAfterFailure(t *testing.T, s *usagestate.Store) {
	must(t, s.RecordFailure(time.Now().Add(-time.Hour), "old"))
	must(t, s.RecordFlush(time.Now()))
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// heldRows stages one row for the daemon's destination, or for another when
// destination is not "", with a success newer than the last failure.
func heldRows(destination string, dest *string) func(*testing.T, *usagestate.Store) {
	return func(t *testing.T, s *usagestate.Store) {
		bound := *dest
		if destination != "" {
			bound = destination
		}
		_, err := s.WithDestination(bound).Stage([]usagerow.Row{{RequestID: "req_1"}})
		must(t, err)
		flushedAfterFailure(t, s)
	}
}

// sessionState registers one session bound to the daemon's destination, or to
// another when destination is not "".
func sessionState(source, destination string, telemetry bool, dest *string) func(*testing.T, *usagestate.Store) {
	return func(t *testing.T, s *usagestate.Store) {
		bound := *dest
		if destination != "" {
			bound = destination
		}
		s = s.WithDestination(bound)
		must(t, s.PutSession("sess-1", usagestate.Session{Project: "proj\x07", Source: source, LastSeen: time.Now(), CwdDigest: "digest-of-cwd"}))
		if telemetry {
			_, err := s.SeeTelemetry([]string{"sess-1"}, time.Now())
			must(t, err)
		}
	}
}

// dirNames lists dir after its own path, or nothing when dir does not exist.
func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	must(t, err)
	names := []string{dir}
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestReadStatusVerdicts(t *testing.T) {
	var dest string // the destination of the case's token
	zero := int64(0)
	bound0 := func(d *sessionreg.Result) { d.OutboxMaxBytes = &zero }
	// everythingWrong is state each part of which is a finding when it is the
	// daemon's own.
	everythingWrong := func(t *testing.T, s *usagestate.Store) {
		sessionState("CLAUDE", "", false, &dest)(t, s)
		heldRows("sha256:other", &dest)(t, s)
		must(t, s.AddCounters(usagestate.Counters{OverflowDrops: 1, LostRows: 1, UnregisteredDrops: 1, RejectedRows: 1}))
		must(t, s.RecordFailure(time.Now().Add(time.Hour), "failed"))
	}
	const unrecorded = "problem: is not the collector | usage.collector_port to another port"
	wantUnjudged := func(t *testing.T, st Status) {
		wantNoStamps(t, st)
		if len(st.Silent) != 0 {
			t.Errorf("silent = %v", st.Silent)
		}
	}
	const restart = "; if it keeps failing, run `agtk monitor stop`, then `agtk monitor start` from this shell"
	cases := map[string]statusCase{
		"healthy": {healthy: true, state: flushedAfterFailure, check: func(t *testing.T, st Status) {
			if st.Daemon != DaemonRunning || st.Version != statusVersion || st.Token.State != TokenActive || st.Token.KeyID != "k_status" {
				t.Errorf("facts = %+v", st)
			}
		}},
		"nothing listens":                {port: "none", want: []string{"problem: no collector listens | agtk monitor start"}},
		"another program holds the port": {port: "foreign", want: []string{"problem: not the collector | usage.collector_port"}},
		"the port holder closes each connection": {port: "closes",
			want: []string{"problem: not the collector | usage.collector_port"}},
		"the port holder never answers": {port: "silent",
			want: []string{"problem: did not identify itself in time | usage.collector_port"}},
		"no token and no daemon":        {port: "none", token: "none", want: []string{"problem: no ingest token here and no collector | agtk usage login"}},
		"malformed token":               {token: "malformed", want: []string{"problem: malformed | agtk usage login"}},
		"token file readable by others": {token: "insecure", want: []string{"problem: readable by others | agtk usage login"}},
		"token file links out of the state directory": {token: "symlink", state: flushedAfterFailure,
			want: []string{"problem: cannot be read | agtk usage login"},
			check: func(t *testing.T, st Status) {
				if st.Token.State != TokenInvalid || st.Daemon != DaemonRunning || st.Version != statusVersion || st.LastFlush.IsZero() {
					t.Errorf("facts = %+v", st)
				}
			}},
		"service refuses the token": {ingest: "401", want: []string{"problem: refuses the token | agtk usage login`, then `agtk monitor start"}},
		"token revoked": {ingest: "revoked", want: []string{"problem: revoked | agtk usage login"}, check: func(t *testing.T, st Status) {
			if st.Token.State != TokenRevoked {
				t.Errorf("state = %q", st.Token.State)
			}
		}},
		"refused token and another in the daemon": {ingest: "401", daemon: func(d *sessionreg.Result) { d.KeyID = "k_other" },
			want: []string{"problem: refuses the token | agtk usage login"}},
		"service answers 500":   {ingest: "500", state: failedAfterFlush, want: []string{"problem: cannot be reached | check the network"}},
		"service never answers": {ingest: "silent", want: []string{"problem: cannot be reached | check the network"}},
		"service is down":       {ingest: "down", want: []string{"problem: cannot be reached | check the network"}},
		"endpoint is wrong":     {ingest: "404", want: []string{"problem: endpoint is wrong | agtk usage login"}},
		"daemon has another key": {daemon: func(d *sessionreg.Result) { d.KeyID = "k_other" },
			want: []string{"problem: another ingest token | agtk monitor start"}},
		"daemon has another destination": {daemon: func(d *sessionreg.Result) { d.Destination = "sha256:other" },
			want: []string{"problem: another ingest token | agtk monitor start"}},
		"no token and the daemon's forward failed": {token: "none", state: failedAfterFlush,
			want: []string{`problem: last forward failed: usageingest: HTTP 500\x1b[2J\nforged | agtk monitor start`}},
		"no token and the daemon's forward worked": {token: "none", healthy: true, state: flushedAfterFailure,
			check: func(t *testing.T, st Status) {
				if st.Token.State != TokenNotChecked {
					t.Errorf("state = %q", st.Token.State)
				}
			}},
		"no token and a forward failed for another destination than the daemon's": {token: "none", healthy: true,
			state: failedElsewhere, check: wantNoStamps},
		"a forward failed for another destination than the daemon's": {healthy: true, state: failedElsewhere, check: wantNoStamps},
		"no daemon and a forward failed for another destination than the token's": {port: "none", state: failedElsewhere,
			want: []string{"problem: no collector listens | agtk monitor start"}, check: wantNoStamps},
		"no token and the forward of a daemon of another destination failed": {token: "none", state: failedElsewhere,
			daemon: func(d *sessionreg.Result) { d.Destination = "sha256:other" },
			want:   []string{"problem: last forward failed | agtk monitor start"}},
		"no token and a forward failed with a daemon that names no destination": {token: "none", state: failedElsewhere,
			daemon: func(d *sessionreg.Result) { d.Destination = "" },
			want:   []string{"problem: last forward failed | agtk monitor start"}},
		"no token and a failed forward recorded without a destination": {token: "none",
			state: func(t *testing.T, s *usagestate.Store) { failedAfterFlush(t, s.WithDestination("")) },
			want:  []string{"problem: last forward failed | agtk monitor start"}},
		"no token and no forward tried": {token: "none", healthy: true},
		"failure newer than success": {state: failedAfterFlush, healthy: true,
			want: []string{"warning: last forward failed | sent again once a forward succeeds" + restart}},
		"failure newer than success at bound 0": {state: failedAfterFlush, daemon: bound0, healthy: true,
			want: []string{"warning: outbox bound of 0 bytes | agtk monitor stop", "warning: last forward failed | any still held are, once a forward succeeds" + restart}},
		"failure newer than success and no daemon": {port: "none", state: failedAfterFlush,
			want: []string{"problem: no collector listens | agtk monitor start", "warning: last forward failed | sent again once a forward succeeds"},
			check: func(t *testing.T, st Status) {
				for _, f := range st.Findings {
					if strings.Contains(f.Next, "agtk monitor stop") {
						t.Errorf("a restart is advised with no collector running: %q", f.Next)
					}
				}
			}},
		"claude session with no telemetry": {state: sessionState("CLAUDE", "", false, &dest), healthy: true,
			want: []string{`warning: sess-1 (project proj\x07) | agtk monitor init`},
			check: func(t *testing.T, st Status) {
				if st.Sessions != 1 || !slices.Equal(st.Silent, []SilentSession{{"sess-1", `proj\x07`}}) {
					t.Errorf("sessions = %d, %v", st.Sessions, st.Silent)
				}
			}},
		"claude session with telemetry":   {state: sessionState("CLAUDE", "", true, &dest), healthy: true},
		"shell session with no telemetry": {state: sessionState("SHELL", "", false, &dest), healthy: true},
		"session under another token": {state: sessionState("CLAUDE", "sha256:other", false, &dest), healthy: true,
			want: []string{"warning: another ingest token than the collector's: session sess-1 | /clear"}},
		"rows held for another token": {state: heldRows("sha256:other", &dest), healthy: true,
			want: []string{"warning: 1 rows are held for another ingest token than the collector's | same key id and endpoint"}},
		"rows held for another token and no daemon": {port: "none", state: heldRows("sha256:other", &dest),
			want: []string{"problem: no collector listens | agtk monitor start", "warning: held for another ingest token than this one | outbox bound"}},
		"rows held for another token at bound 0": {state: heldRows("sha256:other", &dest), daemon: bound0, bound: &zero, healthy: true,
			want: []string{"warning: 1 rows are held | nothing displaces them, as the outbox bound is 0"}},
		"rows held for another token at a configured bound 0 the daemon does not run with": {state: heldRows("sha256:other", &dest), bound: &zero, healthy: true,
			want: []string{"warning: outbox bound of 1048576 bytes | agtk monitor stop", "warning: 1 rows are held | until the outbox bound displaces them"}},
		"rows held for another token at bound 0 and no daemon": {port: "none", state: heldRows("sha256:other", &dest), bound: &zero,
			want: []string{"problem: no collector listens | agtk monitor start", "warning: 1 rows are held | nothing displaces them, as the outbox bound is 0"}},
		"daemon of another state directory":            {record: "none", state: everythingWrong, want: []string{unrecorded}, check: wantUnjudged},
		"daemon of another pid than the recorded one":  {record: "pid", state: everythingWrong, want: []string{unrecorded}, check: wantUnjudged},
		"daemon of another port than the recorded one": {record: "port", state: everythingWrong, want: []string{unrecorded}, check: wantUnjudged},
		"no token and the daemon of another state directory": {record: "none", token: "none", state: everythingWrong,
			want: []string{unrecorded}, check: wantUnjudged},
		"daemon of another state directory, token, version and bound": {record: "none", corrupt: "counters.json",
			daemon: func(d *sessionreg.Result) { d.KeyID, d.Version = "k_other", "v0.0.1"; bound0(d) },
			want: []string{unrecorded,
				"problem: another ingest token | from the shell whose state directory started that collector, with this token",
				"warning: agtk v0.0.1 | from the shell whose state directory started that collector",
				"warning: outbox bound of 0 bytes | from the shell whose state directory started that collector",
				"warning: counters.json | moves it aside"}},
		"rows held for the collector's token": {state: heldRows("", &dest), healthy: true},
		"token expiring": {ingest: "expiring", healthy: true,
			want: []string{"warning: expires at 2030-01-02T03:04:05Z | agtk usage login"}},
		"drops and lost rows": {healthy: true,
			state: func(t *testing.T, s *usagestate.Store) {
				must(t, s.AddCounters(usagestate.Counters{OverflowDrops: 2, LostRows: 3, UnregisteredDrops: 4, IgnoredEvents: 5, RejectedRows: 6}))
			},
			want: []string{"warning: 2 rows were dropped | outbox_max_bytes", "warning: 3 rows were lost | not sent",
				"warning: the ingest service refused 6 rows | rejected.log in the usage state directory", "warning: 4 events | agtk session init"}},
		"unreadable state file": {corrupt: "counters.json", healthy: true,
			want: []string{"warning: counters.json | moves it aside"}},
		"batch moved aside": {corrupt: "outbox/00000001.json", moveAside: true, healthy: true,
			want: []string{"warning: moved aside: | delete the file"}},
		"daemon of another version": {daemon: func(d *sessionreg.Result) { d.Version = "v0.0.1" }, healthy: true,
			want: []string{"warning: agtk v0.0.1 | agtk monitor start"}},
		"daemon with another bound": {daemon: bound0, healthy: true,
			want: []string{"warning: outbox bound of 0 bytes | agtk monitor stop"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "usage")
			endpoint := "http://127.0.0.1:1"
			if c.ingest != "down" {
				mode := c.ingest
				if mode == "" {
					mode = "accepts"
				}
				endpoint = ingestStub(t, mode)
			}
			tok := statusToken(t, endpoint)
			dest = tok.Destination()

			bound := statusBound
			daemon := sessionreg.Result{PID: 4242, Version: statusVersion, KeyID: tok.KeyID(), Destination: dest, OutboxMaxBytes: &bound}
			if c.daemon != nil {
				c.daemon(&daemon)
			}
			listener := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if c.port == "silent" {
					<-r.Context().Done()
					return
				}
				if c.port == "foreign" {
					http.NotFound(w, nil)
					return
				}
				fmt.Fprintf(w, `{"daemon":%q,"pid":%d,"agtk_version":%q,"key_id":%q,"destination":%q,"outbox_max_bytes":%d}`,
					sessionreg.IdentityName, daemon.PID, daemon.Version, daemon.KeyID, daemon.Destination, *daemon.OutboxMaxBytes)
			}))
			if c.port == "closes" {
				listener.Config.ConnState = func(conn net.Conn, state http.ConnState) {
					if state == http.StateNew {
						_ = conn.Close()
					}
				}
			}
			listener.Start()
			defer listener.Close()
			port := serverPort(t, listener.URL)
			if c.port == "none" {
				listener.Close()
			}

			if c.state != nil || c.corrupt != "" {
				store, err := usagestate.Open(dir, statusBound)
				must(t, err)
				if c.state != nil {
					c.state(t, store.WithDestination(dest))
				}
				if c.corrupt != "" {
					path := filepath.Join(dir, c.corrupt)
					must(t, os.MkdirAll(filepath.Dir(path), 0o700))
					must(t, os.WriteFile(path, []byte("{"), 0o600))
				}
				if c.moveAside {
					_, err := store.Pending()
					must(t, err)
				}
			}

			if c.port == "" && c.record != "none" {
				pid, recordedPort := daemon.PID, port
				switch c.record {
				case "pid":
					pid++
				case "port":
					recordedPort++
				}
				must(t, os.MkdirAll(dir, 0o700))
				must(t, WritePid(dir, pid, recordedPort, 0))
			}
			configured := statusBound
			if c.bound != nil {
				configured = *c.bound
			}
			before := dirNames(t, dir)

			resolve := func() (usagetoken.Token, usagetoken.Source, error) { return tok, usagetoken.SourceFile, nil }
			switch c.token {
			case "none":
				resolve = func() (usagetoken.Token, usagetoken.Source, error) {
					return usagetoken.Token{}, usagetoken.SourceFile, usagetoken.ErrNoToken
				}
			case "malformed", "insecure", "symlink":
				t.Setenv("XDG_STATE_HOME", t.TempDir())
				t.Setenv(usagetoken.EnvVar, "")
				path, err := usagetoken.File()
				must(t, err)
				must(t, os.MkdirAll(filepath.Dir(path), 0o700))
				if c.token == "symlink" {
					target := filepath.Join(t.TempDir(), "token")
					must(t, os.WriteFile(target, []byte(tok.String()+"\n"), 0o600))
					must(t, os.Symlink(target, path))
				} else {
					must(t, os.WriteFile(path, []byte("agtk_v1.nonsense\n"), 0o600))
				}
				if c.token == "insecure" {
					must(t, os.Chmod(path, 0o644))
				}
				resolve = nil
			}

			began := time.Now()
			st, err := ReadStatus(context.Background(), StatusConfig{
				Dir: dir, Port: port, RequestTimeout: statusTimeout, OutboxMaxBytes: configured,
				Version: statusVersion, ResolveToken: resolve,
			})
			must(t, err)
			if took := time.Since(began); took > statusTimeout+2*time.Second {
				t.Errorf("took %s", took)
			}
			if st.Healthy() != c.healthy {
				t.Errorf("healthy = %v", st.Healthy())
			}
			if len(st.Findings) != len(c.want) {
				t.Fatalf("findings = %+v, want %q", st.Findings, c.want)
			}
			for i, want := range c.want {
				severity, rest, _ := strings.Cut(want, ": ")
				text, next, _ := strings.Cut(rest, " | ")
				f := st.Findings[i]
				if string(f.Severity) != severity || !strings.Contains(f.Text, text) || !strings.Contains(f.Next, next) {
					t.Errorf("finding %d = %+v, want %q", i, f, want)
				}
			}
			if all := fmt.Sprintf("%+v", st); strings.Contains(all, statusSecret) || strings.Contains(all, "digest-of-cwd") {
				t.Errorf("the status holds what it must not: %s", all)
			}
			if c.check != nil {
				c.check(t, st)
			}
			if after := dirNames(t, dir); !slices.Equal(before, after) {
				t.Errorf("the state directory went from %q to %q", before, after)
			}
		})
	}
}

func TestReadStatusOfACancelledContextIsAnError(t *testing.T) {
	tok := statusToken(t, ingestStub(t, "silent"))
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	st, err := ReadStatus(ctx, StatusConfig{
		Dir: t.TempDir(), Port: freePort(t),
		ResolveToken: func() (usagetoken.Token, usagetoken.Source, error) { return tok, usagetoken.SourceFile, nil },
	})
	if err == nil {
		t.Errorf("ReadStatus = %+v, want an error", st)
	}
}

// With no token the ingest service is not asked, and the ended context is still
// an error rather than a finding that no collector listens.
func TestReadStatusOfACancelledContextWithNoTokenIsAnError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	st, err := ReadStatus(ctx, StatusConfig{
		Dir: t.TempDir(), Port: freePort(t),
		ResolveToken: func() (usagetoken.Token, usagetoken.Source, error) {
			return usagetoken.Token{}, usagetoken.SourceFile, usagetoken.ErrNoToken
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("ReadStatus = %+v, %v; want the context's error", st, err)
	}
}

func TestReadStatusOfAStateDirectoryOthersCanWriteIsAnError(t *testing.T) {
	dir := t.TempDir()
	must(t, os.Chmod(dir, 0o770))
	st, err := ReadStatus(context.Background(), StatusConfig{Dir: dir, Port: freePort(t)})
	if err == nil || !strings.Contains(err.Error(), "writable by accounts other than its owner") {
		t.Errorf("ReadStatus = %+v, %v; want the directory refused", st, err)
	}
}
