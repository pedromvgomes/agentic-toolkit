package sessioninit_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/pedromvgomes/agentic-toolkit/internal/sessioninit"
	"github.com/pedromvgomes/agentic-toolkit/internal/sessionreg"
)

func env(vars map[string]string) func(string) string {
	return func(name string) string { return vars[name] }
}

func ptr(s string) *string { return &s }

// unread fails a test that reads stdin.
func unread() io.Reader { return iotest.ErrReader(errors.New("stdin was read")) }

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestEachSourceSetsTheVariableItsOwnWay(t *testing.T) {
	for _, tc := range []struct {
		name, source  string
		id            *string
		stdin         string
		vars          map[string]string
		wantID        string
		wantFile      string
		wantStdout    string
		readsNoStdin  bool
		stdinTerminal bool
	}{
		{name: "claude from the hook input", source: "CLAUDE", stdin: `{"session_id":"abc-1"}`, wantID: "abc-1", wantFile: "export AGTK_SESSION_ID=abc-1\n"},
		{name: "claude with an id", source: "CLAUDE", id: ptr("given"), readsNoStdin: true, stdinTerminal: true, wantID: "given", wantFile: "export AGTK_SESSION_ID=given\n"},
		{name: "gha from the run", source: "GHA", readsNoStdin: true, vars: map[string]string{"GITHUB_RUN_ID": "42"}, wantID: "42", wantFile: "AGTK_SESSION_ID=42\n"},
		{name: "gha with an id", source: "GHA", id: ptr("A.z_0:-"), readsNoStdin: true, vars: map[string]string{"GITHUB_RUN_ID": "42"}, wantID: "A.z_0:-", wantFile: "AGTK_SESSION_ID=A.z_0:-\n"},
		{name: "shell with an id", source: "SHELL", id: ptr("mine"), readsNoStdin: true, wantID: "mine", wantStdout: "export AGTK_SESSION_ID=mine\n"},
		{name: "the longest id", source: "SHELL", id: ptr(strings.Repeat("a", 200)), readsNoStdin: true, wantID: strings.Repeat("a", 200), wantStdout: "export AGTK_SESSION_ID=" + strings.Repeat("a", 200) + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "env")
			vars := map[string]string{"CLAUDE_ENV_FILE": file, "GITHUB_ENV": file}
			for k, v := range tc.vars {
				vars[k] = v
			}
			stdin := io.Reader(strings.NewReader(tc.stdin))
			if tc.readsNoStdin {
				stdin = unread()
			}
			var stdout bytes.Buffer
			body, err := sessioninit.Run(tc.source, tc.id, sessioninit.Options{
				Stdin: stdin, StdinIsTerminal: tc.stdinTerminal, Stdout: &stdout, Getenv: env(vars), Dir: "/work",
			})
			if err != nil {
				t.Fatal(err)
			}
			want := sessionreg.RegistrationBody{SessionID: tc.wantID, Cwd: "/work", MonitoringEnvironment: "LOCAL", Source: tc.source}
			if body != want {
				t.Errorf("body = %+v, want %+v", body, want)
			}
			if stdout.String() != tc.wantStdout {
				t.Errorf("stdout = %q, want %q", stdout.String(), tc.wantStdout)
			}
			if tc.wantFile == "" {
				if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("a file was written: %v", err)
				}
				return
			}
			if got := read(t, file); got != tc.wantFile {
				t.Errorf("file = %q, want %q", got, tc.wantFile)
			}
			info, err := os.Stat(file)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0o600 {
				t.Errorf("mode = %o, want 600", info.Mode().Perm())
			}
		})
	}
}

func TestShellMakesANewIDEachRun(t *testing.T) {
	var ids [2]string
	for i := range ids {
		var stdout bytes.Buffer
		body, err := sessioninit.Run("SHELL", nil, sessioninit.Options{Stdin: unread(), Stdout: &stdout, Getenv: env(nil)})
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = body.SessionID
		if !regexp.MustCompile(`^[A-Z0-9]{26}$`).MatchString(body.SessionID) {
			t.Errorf("id = %q", body.SessionID)
		}
		if want := "export AGTK_SESSION_ID=" + body.SessionID + "\n"; stdout.String() != want {
			t.Errorf("stdout = %q, want %q", stdout.String(), want)
		}
	}
	if ids[0] == ids[1] {
		t.Errorf("both runs gave %q", ids[0])
	}
}

func TestARefusedIDIsNeverWritten(t *testing.T) {
	for _, bad := range []string{"a\nb", "abc\n", "$(id)", "a;b", `a"b`, "a'b", "a b", "a/b", "", strings.Repeat("a", 201)} {
		for _, tc := range []struct {
			name, source string
			id           *string
			stdin        string
			vars         map[string]string
			usage        bool
		}{
			{name: "argument", source: "CLAUDE", id: ptr(bad), usage: true},
			{name: "hook input", source: "CLAUDE", stdin: `{"session_id":` + strconv.Quote(bad) + `}`},
			{name: "run id", source: "GHA", vars: map[string]string{"GITHUB_RUN_ID": bad}},
		} {
			t.Run(tc.name+" "+strconv.Quote(bad), func(t *testing.T) {
				file := filepath.Join(t.TempDir(), "env")
				vars := map[string]string{"CLAUDE_ENV_FILE": file, "GITHUB_ENV": file}
				for k, v := range tc.vars {
					vars[k] = v
				}
				var stdout bytes.Buffer
				body, err := sessioninit.Run(tc.source, tc.id, sessioninit.Options{
					Stdin: strings.NewReader(tc.stdin), Stdout: &stdout, Getenv: env(vars),
				})
				if err == nil {
					t.Fatal("accepted")
				}
				if got := errors.Is(err, sessioninit.ErrUsage); got != tc.usage {
					t.Errorf("usage error = %v, want %v: %v", got, tc.usage, err)
				}
				if strings.Contains(err.Error(), "\n") {
					t.Errorf("the error breaks its line: %q", err)
				}
				if body != (sessionreg.RegistrationBody{}) || stdout.Len() != 0 {
					t.Errorf("body = %+v, stdout = %q", body, stdout.String())
				}
				if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("a file was written: %v", err)
				}
			})
		}
	}
}

func TestAnUnknownSourceIsAUsageError(t *testing.T) {
	for _, source := range []string{"", "claude", "CLAUDE ", "a\nb"} {
		var stdout bytes.Buffer
		body, err := sessioninit.Run(source, ptr("x"), sessioninit.Options{Stdout: &stdout, Getenv: env(nil)})
		if !errors.Is(err, sessioninit.ErrUsage) || strings.Contains(err.Error(), "\n") {
			t.Errorf("source %q: err = %v", source, err)
		}
		if body != (sessionreg.RegistrationBody{}) || stdout.Len() != 0 {
			t.Errorf("source %q: body = %+v, stdout = %q", source, body, stdout.String())
		}
	}
}

func TestHookInputThatGivesNoIDFails(t *testing.T) {
	// An object whose closing brace lies past the bound.
	long := `{"session_id":"abc","pad":"` + strings.Repeat("a", 2<<20) + `"}`
	source := strings.NewReader(long)
	for _, tc := range []struct {
		name     string
		stdin    io.Reader
		terminal bool
		want     string
	}{
		{name: "terminal", stdin: unread(), terminal: true, want: "terminal"},
		{name: "read error", stdin: unread(), want: "stdin was read"},
		{name: "not JSON", stdin: strings.NewReader("nope"), want: "parse the hook input"},
		{name: "empty", stdin: strings.NewReader(""), want: "parse the hook input"},
		{name: "over the bound", stdin: source, want: "parse the hook input"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, err := sessioninit.Run("CLAUDE", nil, sessioninit.Options{
				Stdin: tc.stdin, StdinIsTerminal: tc.terminal, Getenv: env(nil),
			})
			if err == nil || !strings.Contains(err.Error(), tc.want) || errors.Is(err, sessioninit.ErrUsage) {
				t.Errorf("err = %v, want a failure saying %q", err, tc.want)
			}
			if body != (sessionreg.RegistrationBody{}) {
				t.Errorf("body = %+v", body)
			}
		})
	}
	if got := len(long) - source.Len(); got != 1<<20 {
		t.Errorf("read %d bytes, want %d", got, 1<<20)
	}
}

func TestTheMonitoringEnvironment(t *testing.T) {
	for _, tc := range []struct {
		name string
		vars map[string]string
		want string
	}{
		{"nothing set", nil, "LOCAL"},
		{"set by the user", map[string]string{"AGTK_MONITORING_ENVIRONMENT": " AGENTIC_FACTORY\n", "GITHUB_ACTIONS": "true"}, "AGENTIC_FACTORY"},
		{"an unknown value is passed on", map[string]string{"AGTK_MONITORING_ENVIRONMENT": "nowhere"}, "nowhere"},
		{"blank counts as unset", map[string]string{"AGTK_MONITORING_ENVIRONMENT": "  ", "GITHUB_ACTIONS": "true"}, "GHA"},
		{"actions before cloud", map[string]string{"GITHUB_ACTIONS": "true", "CLAUDE_CODE_REMOTE": "true"}, "GHA"},
		{"cloud", map[string]string{"CLAUDE_CODE_REMOTE": "true"}, "CLAUDE_CLOUD"},
		{"only true counts", map[string]string{"GITHUB_ACTIONS": "false", "CLAUDE_CODE_REMOTE": "1"}, "LOCAL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, err := sessioninit.Run("SHELL", ptr("x"), sessioninit.Options{Getenv: env(tc.vars)})
			if err != nil {
				t.Fatal(err)
			}
			if body.MonitoringEnvironment != tc.want {
				t.Errorf("environment = %q, want %q", body.MonitoringEnvironment, tc.want)
			}
		})
	}
}

func TestParentCwdAndProject(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		id           *string
		stdin        string
		vars         map[string]string
		wantParent   string
		wantCwd      string
		wantProject  string
	}{
		{name: "another id is the parent", source: "CLAUDE", stdin: `{"session_id":"me"}`, vars: map[string]string{"AGTK_SESSION_ID": "up"}, wantParent: "up", wantCwd: "/proc-dir"},
		{name: "its own id is no parent", source: "CLAUDE", stdin: `{"session_id":"me"}`, vars: map[string]string{"AGTK_SESSION_ID": "me"}, wantCwd: "/proc-dir"},
		{name: "a given id has a parent", source: "CLAUDE", id: ptr("me"), vars: map[string]string{"AGTK_SESSION_ID": "up"}, wantParent: "up", wantCwd: "/proc-dir"},
		{name: "gha has no parent and its own cwd", source: "GHA", id: ptr("me"), vars: map[string]string{"AGTK_SESSION_ID": "up", "CLAUDE_PROJECT_DIR": "/project"}, wantCwd: "/proc-dir"},
		{name: "shell has no parent", source: "SHELL", id: ptr("me"), vars: map[string]string{"AGTK_SESSION_ID": "up"}, wantCwd: "/proc-dir"},
		{name: "the project directory first", source: "CLAUDE", stdin: `{"session_id":"me","cwd":"/hook"}`, vars: map[string]string{"CLAUDE_PROJECT_DIR": "/project"}, wantCwd: "/project"},
		{name: "then the hook input", source: "CLAUDE", stdin: `{"session_id":"me","cwd":"/hook"}`, wantCwd: "/hook"},
		{name: "a given id leaves the hook input unread", source: "CLAUDE", id: ptr("me"), stdin: `{"session_id":"me","cwd":"/hook"}`, wantCwd: "/proc-dir"},
		{name: "project", source: "SHELL", id: ptr("me"), vars: map[string]string{"AGTK_PROJECT": "thing"}, wantCwd: "/proc-dir", wantProject: "thing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "env")
			vars := map[string]string{"CLAUDE_ENV_FILE": file, "GITHUB_ENV": file}
			for k, v := range tc.vars {
				vars[k] = v
			}
			body, err := sessioninit.Run(tc.source, tc.id, sessioninit.Options{
				Stdin: strings.NewReader(tc.stdin), Getenv: env(vars), Dir: "/proc-dir",
			})
			if err != nil {
				t.Fatal(err)
			}
			if body.ParentSessionID != tc.wantParent || body.Cwd != tc.wantCwd || body.Project != tc.wantProject {
				t.Errorf("body = %+v, want parent %q, cwd %q, project %q", body, tc.wantParent, tc.wantCwd, tc.wantProject)
			}
		})
	}
}

func TestTheZeroOptionsUseTheProcess(t *testing.T) {
	file := filepath.Join(t.TempDir(), "env")
	t.Setenv("CLAUDE_ENV_FILE", file)
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	stdin, err := os.CreateTemp(t.TempDir(), "stdin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stdin.WriteString(`{"session_id":"from-stdin"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := stdin.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	old := os.Stdin
	os.Stdin = stdin
	t.Cleanup(func() { os.Stdin = old })

	body, err := sessioninit.Run("CLAUDE", nil, sessioninit.Options{})
	if err != nil {
		t.Fatal(err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if body.SessionID != "from-stdin" || body.Cwd != wd {
		t.Errorf("body = %+v, want id from-stdin and cwd %q", body, wd)
	}
	if got := read(t, file); got != "export AGTK_SESSION_ID=from-stdin\n" {
		t.Errorf("file = %q", got)
	}
}

func TestAnExistingFileKeepsItsContent(t *testing.T) {
	for _, before := range []string{"", "A=1\n", "A=1", "\n"} {
		t.Run(strconv.Quote(before), func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "env")
			if err := os.WriteFile(file, []byte(before), 0o600); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if _, err := sessioninit.Run("GHA", ptr("x"), sessioninit.Options{Getenv: env(map[string]string{"GITHUB_ENV": file})}); err != nil {
					t.Fatal(err)
				}
			}
			want := before
			if want != "" && !strings.HasSuffix(want, "\n") {
				want += "\n"
			}
			want += "AGTK_SESSION_ID=x\nAGTK_SESSION_ID=x\n"
			if got := read(t, file); got != want {
				t.Errorf("file = %q, want %q", got, want)
			}
		})
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("closed pipe") }

func TestAFailedWriteKeepsTheRegistration(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		name, source string
		vars         map[string]string
		want         string
	}{
		{name: "no claude file named", source: "CLAUDE", want: "CLAUDE_ENV_FILE is not set"},
		{name: "no actions file named", source: "GHA", want: "GITHUB_ENV is not set"},
		{name: "a file that cannot be opened", source: "CLAUDE", vars: map[string]string{"CLAUDE_ENV_FILE": dir}, want: "write CLAUDE_ENV_FILE"},
		{name: "stdout closed", source: "SHELL", want: "closed pipe"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout io.Writer = brokenWriter{}
			var printed bytes.Buffer
			if tc.source != "SHELL" {
				stdout = &printed
			}
			body, err := sessioninit.Run(tc.source, ptr("me"), sessioninit.Options{Stdout: stdout, Getenv: env(tc.vars), Dir: "/work"})
			if err == nil || !strings.Contains(err.Error(), tc.want) || errors.Is(err, sessioninit.ErrUsage) {
				t.Errorf("err = %v, want a failure saying %q", err, tc.want)
			}
			want := sessionreg.RegistrationBody{SessionID: "me", Cwd: "/work", MonitoringEnvironment: "LOCAL", Source: tc.source}
			if body != want {
				t.Errorf("body = %+v, want %+v", body, want)
			}
			if printed.Len() != 0 {
				t.Errorf("stdout = %q", printed.String())
			}
		})
	}
}

func TestAMissingRunIDFailsNamingIt(t *testing.T) {
	body, err := sessioninit.Run("GHA", nil, sessioninit.Options{Getenv: env(nil)})
	if err == nil || !strings.Contains(err.Error(), "GITHUB_RUN_ID is not set") || errors.Is(err, sessioninit.ErrUsage) {
		t.Errorf("err = %v", err)
	}
	if body != (sessionreg.RegistrationBody{}) {
		t.Errorf("body = %+v", body)
	}
}
