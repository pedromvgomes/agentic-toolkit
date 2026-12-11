package tests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/usage"
)

var opts = usage.Options{AgtkVersion: "v9.9.9"}

func parse(t *testing.T, name string) usage.Result {
	t.Helper()
	res, err := usage.ParseFile(filepath.Join("testdata", name), opts)
	if err != nil {
		t.Fatalf("ParseFile(%s): %v", name, err)
	}
	return res
}

func wantOutputs(t *testing.T, rows []usage.Row, want map[string]int64) {
	t.Helper()
	if len(rows) != len(want) {
		t.Fatalf("got %d rows, want %d: %+v", len(rows), len(want), rows)
	}
	for _, r := range rows {
		w, ok := want[r.MessageID]
		if !ok {
			t.Errorf("unexpected row %q", r.MessageID)
		} else if r.OutputTokens != w {
			t.Errorf("%s output = %d, want %d", r.MessageID, r.OutputTokens, w)
		}
	}
}

func TestLastRecordOfASplitMessageWins(t *testing.T) {
	res := parse(t, "split.jsonl")
	wantOutputs(t, res.Rows, map[string]int64{"msg_1": 830, "msg_2": 12})
	if res.Rows[0].MessageID != "msg_1" || res.Rows[1].MessageID != "msg_2" {
		t.Errorf("rows are not in first-appearance order: %+v", res.Rows)
	}
	if len(res.Held) != 0 || res.Skipped != 0 {
		t.Errorf("held=%v skipped=%d, want none", res.Held, res.Skipped)
	}
}

func TestMessageFollowedByAnotherIsCompleteWithoutStopReason(t *testing.T) {
	res := parse(t, "followed.jsonl")
	wantOutputs(t, res.Rows, map[string]int64{"msg_1": 9, "msg_2": 11})
	if len(res.Held) != 0 {
		t.Errorf("held = %v, want none", res.Held)
	}
}

func TestTrailingMessageWithoutStopReasonIsHeld(t *testing.T) {
	res := parse(t, "trailing_held.jsonl")
	wantOutputs(t, res.Rows, map[string]int64{"msg_1": 7})
	want := []usage.MessageRef{{SessionID: "sess-1", MessageID: "msg_2"}}
	if !reflect.DeepEqual(res.Held, want) {
		t.Errorf("held = %v, want %v", res.Held, want)
	}
}

func TestTrailingMessageWithoutStopReasonKeyIsHeld(t *testing.T) {
	res := parse(t, "trailing_absent_stop.jsonl")
	if len(res.Rows) != 0 {
		t.Errorf("rows = %+v, want none", res.Rows)
	}
	want := []usage.MessageRef{{SessionID: "sess-1", MessageID: "msg_1"}}
	if !reflect.DeepEqual(res.Held, want) {
		t.Errorf("held = %v, want %v", res.Held, want)
	}
}

func TestTrailingMessageWithStopReasonIsEmitted(t *testing.T) {
	res := parse(t, "trailing_stopped.jsonl")
	wantOutputs(t, res.Rows, map[string]int64{"msg_1": 7, "msg_2": 13})
	if len(res.Held) != 0 {
		t.Errorf("held = %v, want none", res.Held)
	}
}

func TestSessionReadsSubagentsAfterMainInFilenameOrder(t *testing.T) {
	res, err := usage.ParseSession(filepath.Join("testdata", "session", "main.jsonl"), opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range res.Rows {
		ids = append(ids, r.MessageID)
		if r.SessionID != "sess-1" {
			t.Errorf("%s session id = %q, want the parent's", r.MessageID, r.SessionID)
		}
		if want := strings.HasPrefix(r.MessageID, "msg_s"); r.IsSidechain != want {
			t.Errorf("%s IsSidechain = %v, want %v", r.MessageID, r.IsSidechain, want)
		}
	}
	if want := []string{"msg_1", "msg_s1", "msg_s2"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("row order = %v, want %v", ids, want)
	}
}

func TestSessionWithoutSubagentsDirectoryIsTheMainTranscript(t *testing.T) {
	dir := t.TempDir()
	copyFile(t, filepath.Join("testdata", "trailing_stopped.jsonl"), filepath.Join(dir, "solo.jsonl"))
	res, err := usage.ParseSession(filepath.Join(dir, "solo.jsonl"), opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantOutputs(t, res.Rows, map[string]int64{"msg_1": 7, "msg_2": 13})
}

func TestSessionSumsHeldAndSkippedAcrossFiles(t *testing.T) {
	dir := t.TempDir()
	copyFile(t, filepath.Join("testdata", "skipped.jsonl"), filepath.Join(dir, "s.jsonl"))
	copyFile(t, filepath.Join("testdata", "trailing_held.jsonl"), filepath.Join(dir, "s", "subagents", "agent-1.jsonl"))
	copyFile(t, filepath.Join("testdata", "skipped.jsonl"), filepath.Join(dir, "s", "subagents", "agent-2.jsonl"))
	copyFile(t, filepath.Join("testdata", "skipped.jsonl"), filepath.Join(dir, "s", "subagents", "notes.jsonl"))
	res, err := usage.ParseSession(filepath.Join(dir, "s.jsonl"), opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Skipped != 6 || len(res.Held) != 1 || len(res.Rows) != 3 {
		t.Errorf("skipped=%d held=%v rows=%d, want 6, 1 held, 3 rows", res.Skipped, res.Held, len(res.Rows))
	}
}

func TestSessionWithMissingMainStillReturnsSubagentRows(t *testing.T) {
	dir := t.TempDir()
	copyFile(t, filepath.Join("testdata", "trailing_stopped.jsonl"), filepath.Join(dir, "gone", "subagents", "agent-a.jsonl"))
	main := filepath.Join(dir, "gone.jsonl")
	res, err := usage.ParseSession(main, opts, nil)
	if err == nil || !strings.Contains(err.Error(), main) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("err = %v, want one naming %s wrapping ErrNotExist", err, main)
	}
	if len(res.Rows) != 2 {
		t.Errorf("rows = %d, want the subagent's 2", len(res.Rows))
	}
}

func TestSessionWhoseSubagentsPathIsNotADirectoryReturnsMainRowsAndError(t *testing.T) {
	dir := t.TempDir()
	copyFile(t, filepath.Join("testdata", "trailing_stopped.jsonl"), filepath.Join(dir, "s.jsonl"))
	blocker := filepath.Join(dir, "s", "subagents")
	if err := os.MkdirAll(filepath.Dir(blocker), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := usage.ParseSession(filepath.Join(dir, "s.jsonl"), opts, nil)
	if err == nil || !strings.Contains(err.Error(), blocker) {
		t.Fatalf("err = %v, want one naming %s", err, blocker)
	}
	if len(res.Rows) != 2 {
		t.Errorf("rows = %d, want the main transcript's 2", len(res.Rows))
	}
}

func TestSessionWithUnreadableSubagentReturnsOtherRowsAndError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("file permissions do not block reads as root")
	}
	dir := t.TempDir()
	copyFile(t, filepath.Join("testdata", "trailing_stopped.jsonl"), filepath.Join(dir, "s.jsonl"))
	bad := filepath.Join(dir, "s", "subagents", "agent-a.jsonl")
	copyFile(t, filepath.Join("testdata", "trailing_stopped.jsonl"), bad)
	copyFile(t, filepath.Join("testdata", "trailing_stopped.jsonl"), filepath.Join(dir, "s", "subagents", "agent-b.jsonl"))
	if err := os.Chmod(bad, 0); err != nil {
		t.Fatal(err)
	}
	res, err := usage.ParseSession(filepath.Join(dir, "s.jsonl"), opts, nil)
	if err == nil || !strings.Contains(err.Error(), bad) {
		t.Fatalf("err = %v, want one naming %s", err, bad)
	}
	if len(res.Rows) != 4 {
		t.Errorf("rows = %d, want 4 from the readable files", len(res.Rows))
	}
}

func TestUnusableAssistantRecordsAreSkippedAndCounted(t *testing.T) {
	res := parse(t, "skipped.jsonl")
	wantOutputs(t, res.Rows, map[string]int64{"msg_ok": 2})
	if res.Skipped != 3 {
		t.Errorf("Skipped = %d, want 3", res.Skipped)
	}
}

func TestUnknownRecordTypesAndFieldsAreIgnored(t *testing.T) {
	res := parse(t, "ignored.jsonl")
	wantOutputs(t, res.Rows, map[string]int64{"msg_1": 7})
	if res.Skipped != 0 {
		t.Errorf("Skipped = %d, want 0", res.Skipped)
	}
}

func TestUndecodableLinesAreSkippedAndCounted(t *testing.T) {
	good, err := os.ReadFile(filepath.Join("testdata", "trailing_stopped.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(string(good), "\n")
	content := lines[0] + "{not json\n" + lines[1] + lines[2][:len(lines[2])/2]
	path := filepath.Join(t.TempDir(), "t.jsonl")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := usage.ParseFile(path, opts)
	if err != nil {
		t.Fatal(err)
	}
	if res.Skipped != 2 {
		t.Errorf("Skipped = %d, want 2", res.Skipped)
	}
	if len(res.Rows) != 1 || res.Rows[0].MessageID != "msg_1" {
		t.Errorf("rows = %+v, want msg_1", res.Rows)
	}
	want := []usage.MessageRef{{SessionID: "sess-1", MessageID: "msg_2"}}
	if !reflect.DeepEqual(res.Held, want) {
		t.Errorf("held = %v, want %v", res.Held, want)
	}
}

func TestThinkingTokensAreABreakdownOfOutputTokens(t *testing.T) {
	rows := parse(t, "tokens.jsonl").Rows
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	if rows[0].OutputTokens != 100 || rows[0].ThinkingTokens != 60 {
		t.Errorf("output=%d thinking=%d, want 100 and 60", rows[0].OutputTokens, rows[0].ThinkingTokens)
	}
	if rows[1].OutputTokens != 2 || rows[1].ThinkingTokens != 0 {
		t.Errorf("output=%d thinking=%d, want 2 and 0", rows[1].OutputTokens, rows[1].ThinkingTokens)
	}
}

func TestCacheReadAndWriteTiersAreSeparate(t *testing.T) {
	rows := parse(t, "tokens.jsonl").Rows
	r := rows[0]
	if r.InputTokens != 10 || r.CacheReadTokens != 40 || r.CacheWrite5mTokens != 20 || r.CacheWrite1hTokens != 30 {
		t.Errorf("row = %+v", r)
	}
	if z := rows[1]; z.CacheReadTokens != 0 || z.CacheWrite5mTokens != 0 || z.CacheWrite1hTokens != 0 {
		t.Errorf("absent cache fields = %+v, want zeros", z)
	}
}

func TestMissingOrMalformedTimestampYieldsTheZeroTime(t *testing.T) {
	res := parse(t, "timestamps_unusable.jsonl")
	wantOutputs(t, res.Rows, map[string]int64{"msg_1": 7, "msg_2": 7})
	for _, r := range res.Rows {
		if !r.Timestamp.IsZero() {
			t.Errorf("%s timestamp = %v, want the zero time", r.MessageID, r.Timestamp)
		}
	}
}

func TestRowCarriesTranscriptAndReaderFields(t *testing.T) {
	r := parse(t, "trailing_stopped.jsonl").Rows[0]
	if want := time.Date(2026, 10, 10, 6, 42, 53, 777_000_000, time.UTC); !r.Timestamp.Equal(want) || r.Timestamp.Location() != time.UTC {
		t.Errorf("Timestamp = %v, want %v in UTC", r.Timestamp, want)
	}
	if r.Harness != "claude-code" || r.AgtkVersion != "v9.9.9" || r.HarnessVersion != "2.0.0" ||
		r.SessionID != "sess-1" || r.Model != "claude-opus-5-5" || r.Entrypoint != "cli" ||
		r.Cwd != "/work/example" || r.GitBranch != "main" || r.IsSidechain {
		t.Errorf("row = %+v", r)
	}
}

func TestRowJSONUsesSnakeCaseKeys(t *testing.T) {
	b, err := json.Marshal(parse(t, "tokens.jsonl").Rows[0])
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"harness", "harness_version", "session_id", "message_id", "timestamp", "model",
		"input_tokens", "output_tokens", "thinking_tokens", "cache_read_tokens", "cache_write_5m_tokens",
		"cache_write_1h_tokens", "is_sidechain", "entrypoint", "cwd", "git_branch", "agtk_version",
		"project", "repo", "account_uuid", "organization_uuid", "user_email", "host"} {
		if _, ok := m[k]; !ok {
			t.Errorf("missing key %q in %s", k, b)
		}
	}
	if _, nested := m["Identity"]; nested {
		t.Errorf("identity is nested rather than flat in %s", b)
	}
}

// identityEnv sets every variable ResolveIdentity and ResolveAccount read but
// HomeEnv, so no test depends
// on the environment it happens to run in.
func identityEnv(t *testing.T, vars map[string]string) {
	t.Helper()
	for _, k := range []string{usage.ProjectEnv, usage.RemoteEnv, usage.AccountUUIDEnv,
		usage.OrganizationUUIDEnv, usage.UserEmailEnv, usage.ConfigDirEnv, usage.SessionIDEnv} {
		t.Setenv(k, vars[k])
	}
}

// transcript writes the lines of the fixture src to dst with every
// "/work/example" cwd replaced by cwd, or the cwd key removed when cwd is "".
func transcript(t *testing.T, src, dst, cwd string) {
	t.Helper()
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	const fixtureCwd = `"cwd":"/work/example",`
	if !strings.Contains(string(b), fixtureCwd) {
		t.Fatalf("%s carries no %s", src, fixtureCwd)
	}
	repl := ""
	if cwd != "" {
		repl = `"cwd":` + jsonString(t, cwd) + `,`
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte(strings.ReplaceAll(string(b), fixtureCwd, repl)), 0o600); err != nil {
		t.Fatal(err)
	}
}

func jsonString(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSessionStampsMainAndSubagentRowsWithOneIdentity(t *testing.T) {
	identityEnv(t, map[string]string{
		usage.AccountUUIDEnv:      "acct-1",
		usage.OrganizationUUIDEnv: "org-1",
		usage.UserEmailEnv:        "dev@example.com",
		usage.SessionIDEnv:        "main",
	})
	dir := filepath.Join(t.TempDir(), "checkout")
	copyTree(t, filepath.Join("testdata", "session"), dir)
	res, err := usage.ParseSession(filepath.Join(dir, "main.jsonl"), opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(res.Rows))
	}
	var sidechains int
	for _, r := range res.Rows {
		if r.IsSidechain {
			sidechains++
		}
		wantPtr(t, r.MessageID+" Project", r.Project, ptr("example"))
		wantPtr(t, r.MessageID+" Repo", r.Repo, nil)
		wantPtr(t, r.MessageID+" AccountUUID", r.AccountUUID, ptr("acct-1"))
		wantPtr(t, r.MessageID+" OrganizationUUID", r.OrganizationUUID, ptr("org-1"))
		wantPtr(t, r.MessageID+" UserEmail", r.UserEmail, ptr("dev@example.com"))
		if r.Host != usage.HostLocal {
			t.Errorf("%s Host = %q, want %q", r.MessageID, r.Host, usage.HostLocal)
		}
	}
	if sidechains != 2 {
		t.Errorf("sidechain rows = %d, want the 2 subagent rows", sidechains)
	}
}

func TestSessionHostFollowsTheRemoteVariable(t *testing.T) {
	for _, tc := range []struct {
		remote, want string
	}{
		{"true", usage.HostCloud},
		{"", usage.HostLocal},
	} {
		t.Run(tc.want, func(t *testing.T) {
			identityEnv(t, map[string]string{usage.RemoteEnv: tc.remote})
			res, err := usage.ParseSession(filepath.Join("testdata", "session", "main.jsonl"), opts, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Rows) != 3 {
				t.Fatalf("rows = %d, want 3", len(res.Rows))
			}
			for _, r := range res.Rows {
				if r.Host != tc.want {
					t.Errorf("%s Host = %q, want %q", r.MessageID, r.Host, tc.want)
				}
			}
		})
	}
}

func TestSessionRowsSerialiseAbsentIdentityAsNull(t *testing.T) {
	identityEnv(t, nil)
	dir := t.TempDir()
	transcript(t, filepath.Join("testdata", "trailing_stopped.jsonl"), filepath.Join(dir, "s.jsonl"), "")
	res, err := usage.ParseSession(filepath.Join(dir, "s.jsonl"), opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(res.Rows))
	}
	b, err := json.Marshal(res.Rows[0])
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"project", "repo", "account_uuid", "organization_uuid", "user_email"} {
		if v, ok := m[k]; !ok || v != nil {
			t.Errorf("%s = %#v (present %v), want null in %s", k, v, ok, b)
		}
	}
	if m["host"] != usage.HostLocal {
		t.Errorf("host = %#v, want %q", m["host"], usage.HostLocal)
	}
}

func TestSessionIdentityResolvesTheMainTranscriptsCwd(t *testing.T) {
	identityEnv(t, nil)
	repo := checkout(t, "work", "https://github.com/"+slug)
	dir := t.TempDir()
	transcript(t, filepath.Join("testdata", "trailing_stopped.jsonl"), filepath.Join(dir, "s.jsonl"), repo)
	transcript(t, filepath.Join("testdata", "trailing_stopped.jsonl"),
		filepath.Join(dir, "s", "subagents", "agent-a.jsonl"), filepath.Join(dir, "elsewhere"))
	res, err := usage.ParseSession(filepath.Join(dir, "s.jsonl"), opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 4 {
		t.Fatalf("rows = %d, want 4", len(res.Rows))
	}
	for i, r := range res.Rows {
		wantPtr(t, fmt.Sprintf("row %d Repo", i), r.Repo, ptr(slug))
		wantPtr(t, fmt.Sprintf("row %d Project", i), r.Project, ptr(slug))
	}
}

func TestSessionIdentityFallsBackToASubagentsCwd(t *testing.T) {
	identityEnv(t, nil)
	repo := checkout(t, "work", "https://github.com/"+slug)
	dir := t.TempDir()
	transcript(t, filepath.Join("testdata", "trailing_stopped.jsonl"), filepath.Join(dir, "s.jsonl"), "")
	transcript(t, filepath.Join("testdata", "trailing_stopped.jsonl"),
		filepath.Join(dir, "s", "subagents", "agent-a.jsonl"), repo)
	res, err := usage.ParseSession(filepath.Join(dir, "s.jsonl"), opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 4 {
		t.Fatalf("rows = %d, want 4", len(res.Rows))
	}
	for i, r := range res.Rows {
		wantPtr(t, fmt.Sprintf("row %d Repo", i), r.Repo, ptr(slug))
	}
}

func TestSessionIdentityResolvesTheMainTranscriptsFirstRecordCwdOverItsFirstRowCwd(t *testing.T) {
	identityEnv(t, nil)
	repo := checkout(t, "work", "https://github.com/"+slug)
	dir := t.TempDir()
	main := filepath.Join(dir, "s.jsonl")
	transcript(t, filepath.Join("testdata", "trailing_stopped.jsonl"), main, filepath.Join(dir, "elsewhere"))
	b, err := os.ReadFile(main)
	if err != nil {
		t.Fatal(err)
	}
	first := `{"type":"user","cwd":` + jsonString(t, repo) + `}` + "\n"
	if err := os.WriteFile(main, append([]byte(first), b...), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := usage.ParseSession(main, opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(res.Rows))
	}
	for i, r := range res.Rows {
		wantPtr(t, fmt.Sprintf("row %d Repo", i), r.Repo, ptr(slug))
	}
}

func TestSessionCwdTakesTheMainTranscriptsFirstRecordWithACwdWhetherOrNotItIsARow(t *testing.T) {
	const fallback = "/rows"
	cases := map[string]struct{ body, want string }{
		"unstopped message": {`{"type":"assistant","cwd":"/one","message":{"id":"a","model":"m","stop_reason":null,"usage":{"input_tokens":1}}}` + "\n", "/one"},
		"non-assistant":     {`{"type":"user","cwd":"/one"}` + "\n" + `{"type":"user","cwd":"/two"}` + "\n", "/one"},
		"skips a torn line": {"{not json\n" + `{"type":"user","cwd":"/one"}` + "\n", "/one"},
		"no cwd":            {`{"type":"user"}` + "\n", fallback},
		"empty":             {"", fallback},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "t.jsonl")
			if err := os.WriteFile(path, []byte(c.body), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := usage.SessionCwd(context.Background(), path, func() string { return fallback })
			if err != nil || got != c.want {
				t.Errorf("SessionCwd = %q, %v; want %q", got, err, c.want)
			}
		})
	}
}

func TestSessionCwdFallsBackToTheRowsAndReportsAnUnreadableMainTranscript(t *testing.T) {
	got, err := usage.SessionCwd(context.Background(), filepath.Join(t.TempDir(), "missing.jsonl"), func() string { return "/rows" })
	if got != "/rows" || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("SessionCwd = %q, %v; want the rows' cwd beside a not-exist error", got, err)
	}
}

func TestSessionCwdEndsWithItsContext(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jsonl")
	if err := os.WriteFile(path, []byte(`{"type":"user","cwd":"/one"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	called := false
	got, err := usage.SessionCwd(ctx, path, func() string { called = true; return "/rows" })
	if got != "" || !errors.Is(err, context.Canceled) || called {
		t.Errorf("SessionCwd = %q, %v (rows consulted %v); want \"\" and context.Canceled without the rows", got, err, called)
	}
}

// Every row of a session, subagent rows included, carries the account of the
// main transcript's root: the environment's under the own root, the map's
// under another.
func TestSessionAccountFollowsTheTranscriptsRootNotTheEnvironment(t *testing.T) {
	base := t.TempDir()
	own := filepath.Join(base, "own")
	other := filepath.Join(base, "other")
	identityEnv(t, map[string]string{
		usage.AccountUUIDEnv:      "env-acct",
		usage.OrganizationUUIDEnv: "env-org",
		usage.UserEmailEnv:        "env@example.com",
		usage.ConfigDirEnv:        own,
	})
	accounts := usage.AccountMap{other: usage.NewAccount("map-acct", "map-org", "map@example.com")}
	for _, tc := range []struct {
		root  string
		acct  string
		email string
	}{
		{own, "env-acct", "env@example.com"},
		{other, "map-acct", "map@example.com"},
	} {
		dir := filepath.Join(tc.root, "projects", "-work-example")
		transcript(t, filepath.Join("testdata", "trailing_stopped.jsonl"), filepath.Join(dir, "s.jsonl"), "")
		transcript(t, filepath.Join("testdata", "trailing_stopped.jsonl"), filepath.Join(dir, "s", "subagents", "agent-a.jsonl"), "")
		res, err := usage.ParseSession(filepath.Join(dir, "s.jsonl"), opts, accounts)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Rows) != 4 {
			t.Fatalf("rows = %d, want 4", len(res.Rows))
		}
		for i, r := range res.Rows {
			wantPtr(t, fmt.Sprintf("%s row %d AccountUUID", tc.root, i), r.AccountUUID, ptr(tc.acct))
			wantPtr(t, fmt.Sprintf("%s row %d UserEmail", tc.root, i), r.UserEmail, ptr(tc.email))
		}
	}
}

func TestParseFileLeavesIdentityUnset(t *testing.T) {
	identityEnv(t, map[string]string{
		usage.ProjectEnv:          "billing",
		usage.RemoteEnv:           "true",
		usage.AccountUUIDEnv:      "acct-1",
		usage.OrganizationUUIDEnv: "org-1",
		usage.UserEmailEnv:        "dev@example.com",
	})
	rows := parse(t, "trailing_stopped.jsonl").Rows
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	for _, r := range rows {
		if !reflect.DeepEqual(r.Identity, usage.Identity{}) {
			t.Errorf("%s Identity = %+v, want the zero value", r.MessageID, r.Identity)
		}
	}
}

func TestEmptyFileYieldsNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "e.jsonl")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := usage.ParseFile(path, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 0 || len(res.Held) != 0 || res.Skipped != 0 {
		t.Errorf("res = %+v, want empty", res)
	}
}

func TestMissingFileIsAnError(t *testing.T) {
	if _, err := usage.ParseFile(filepath.Join(t.TempDir(), "nope.jsonl"), opts); err == nil {
		t.Fatal("want an error")
	}
}

func TestAnEndedContextStopsTheParseAndReturnsNoRows(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := usage.ParseFileContext(ctx, filepath.Join("testdata", "split.jsonl"), opts)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if len(res.Rows) != 0 || len(res.Held) != 0 {
		t.Errorf("res = %+v, want empty", res)
	}
}

func TestALiveContextParsesTheSameRowsAsParseFile(t *testing.T) {
	got, err := usage.ParseFileContext(context.Background(), filepath.Join("testdata", "split.jsonl"), opts)
	if err != nil {
		t.Fatal(err)
	}
	if want := parse(t, "split.jsonl"); !reflect.DeepEqual(got, want) {
		t.Errorf("ParseFileContext = %+v, want %+v", got, want)
	}
}

func TestParsingTheSameFileTwiceYieldsEqualResults(t *testing.T) {
	for _, name := range []string{"split.jsonl", "trailing_held.jsonl", "skipped.jsonl"} {
		if a, b := parse(t, name), parse(t, name); !reflect.DeepEqual(a, b) {
			t.Errorf("%s: results differ:\n%+v\n%+v", name, a, b)
		}
	}
}

func copyFile(t *testing.T, src, dst string) {
	t.Helper()
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// copyTree copies the directory src into dst, creating dst.
func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}
