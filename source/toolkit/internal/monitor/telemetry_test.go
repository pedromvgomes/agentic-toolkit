package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const testEndpoint = "http://127.0.0.1:43180/v1/logs"

// reach is what every accepted run says about where the data goes.
const reach = ": logs go to " + testEndpoint + ", or to BETA_TRACING_ENDPOINT instead while Claude Code's detailed beta tracing is active" +
	"; telemetry is also on for traces and metrics you export yourself" +
	"; logs and traces carry tool inputs such as command text wherever they go" +
	"; managed settings can override all of this; running sessions keep their old settings"

func envOf(vars map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		v, ok := vars[name]
		return v, ok
	}
}

// recentClaude reads a version that is accepted, without running a claude.
func recentClaude(context.Context) (string, error) { return "2.1.217", nil }

func initIn(dir string, env map[string]string) (Outcome, error) {
	return InitTelemetry(context.Background(), TelemetryConfig{Dir: dir, Port: 43180, LookupEnv: envOf(env), ClaudeVersion: recentClaude})
}

// settingsDirWith is a settings directory whose file holds content.
func settingsDirWith(t *testing.T, content string) (dir, path string) {
	t.Helper()
	dir = t.TempDir()
	path = filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, path
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func settingsEnv(t *testing.T, path string) map[string]any {
	t.Helper()
	var s struct {
		Env map[string]any `json:"env"`
	}
	if err := json.Unmarshal([]byte(readFile(t, path)), &s); err != nil {
		t.Fatal(err)
	}
	return s.Env
}

func checkSet(t *testing.T, path string, port int) {
	t.Helper()
	env := settingsEnv(t, path)
	for name, want := range map[string]string{
		"CLAUDE_CODE_ENABLE_TELEMETRY":     "1",
		"OTEL_LOGS_EXPORTER":               "otlp",
		"OTEL_EXPORTER_OTLP_LOGS_PROTOCOL": "http/json",
		"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT": "http://127.0.0.1:" + strconv.Itoa(port) + "/v1/logs",
		"OTEL_LOGS_EXPORT_INTERVAL":        "1000",
		"OTEL_LOG_TOOL_DETAILS":            "1",
	} {
		if env[name] != want {
			t.Errorf("%s = %#v, want %q", name, env[name], want)
		}
	}
}

func TestTelemetryCreatesAMissingFileOwnerOnly(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", ".claude")
	out, err := initIn(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "settings.json")
	checkSet(t, path, 43180)
	if want := "telemetry written to " + path + reach; out.Message != want {
		t.Errorf("message = %q, want %q", out.Message, want)
	}
	for p, mode := range map[string]os.FileMode{path: 0o600, dir: 0o700} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != mode {
			t.Errorf("%s has mode %o, want %o", p, info.Mode().Perm(), mode)
		}
	}
}

func TestTelemetryReadsABlankFileAsNoSettings(t *testing.T) {
	for _, content := range []string{"", "\n"} {
		dir, path := settingsDirWith(t, content)
		if _, err := initIn(dir, nil); err != nil {
			t.Fatalf("%q: %v", content, err)
		}
		checkSet(t, path, 43180)
	}
}

func TestTelemetryKeepsEverythingElse(t *testing.T) {
	dir, path := settingsDirWith(t, `{"model":"opus","big":9007199254740993,"cmd":"a < b > c && d",
		"permissions":{"allow":["Read"]},"env":{"MINE":"yes","OTEL_METRICS_EXPORTER":"otlp"}}`)
	if _, err := initIn(dir, nil); err != nil {
		t.Fatal(err)
	}
	checkSet(t, path, 43180)
	got := readFile(t, path)
	for _, want := range []string{
		`"model": "opus"`, `9007199254740993`, `"a < b > c && d"`, `"Read"`,
		`"MINE": "yes"`, `"OTEL_METRICS_EXPORTER": "otlp"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("file lacks %s:\n%s", want, got)
		}
	}
}

func TestTelemetryWritesNothingWhenAlreadySet(t *testing.T) {
	dir, path := settingsDirWith(t, "")
	if _, err := initIn(dir, nil); err != nil {
		t.Fatal(err)
	}
	// A layout no write produces, so a rewrite of the same values shows.
	content := strings.ReplaceAll(readFile(t, path), "\n", "")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	out, err := initIn(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if readFile(t, path) != content || !info.ModTime().Equal(old) {
		t.Error("a second run rewrote the file")
	}
	if !strings.Contains(out.Message, "already set in "+path) || strings.Contains(out.Message, "replaced") {
		t.Errorf("message = %q", out.Message)
	}
}

func TestTelemetryAppliesAChangedPort(t *testing.T) {
	dir, path := settingsDirWith(t, "")
	if _, err := initIn(dir, nil); err != nil {
		t.Fatal(err)
	}
	// The environment still holds the Collector's values for the old port.
	env := map[string]string{"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT": testEndpoint, "OTEL_LOGS_EXPORTER": "otlp"}
	out, err := InitTelemetry(context.Background(), TelemetryConfig{Dir: dir, Port: 5000, LookupEnv: envOf(env), ClaudeVersion: recentClaude})
	if err != nil {
		t.Fatal(err)
	}
	checkSet(t, path, 5000)
	want := `; replaced OTEL_EXPORTER_OTLP_LOGS_ENDPOINT (was "` + testEndpoint + `")`
	if !strings.HasSuffix(out.Message, want) {
		t.Errorf("message = %q, want suffix %q", out.Message, want)
	}
}

// A loopback endpoint on another port can be a collector of the person's own.
func TestTelemetryNamesAnotherLoopbackCollectorItTakesOver(t *testing.T) {
	const (
		theirs   = "http://127.0.0.1:4318/v1/logs"
		protocol = "http/protobuf"
	)
	vars := map[string]string{"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT": theirs, "OTEL_EXPORTER_OTLP_LOGS_PROTOCOL": protocol}
	inFile, err := json.Marshal(map[string]any{"env": vars})
	if err != nil {
		t.Fatal(err)
	}
	for source, tc := range map[string]struct {
		content string
		env     map[string]string
		want    string
	}{
		"file": {content: string(inFile), want: `; replaced OTEL_EXPORTER_OTLP_LOGS_PROTOCOL (was "` + protocol +
			`"), OTEL_EXPORTER_OTLP_LOGS_ENDPOINT (was "` + theirs + `")`},
		"environment": {content: `{}`, env: vars, want: `; overrode OTEL_EXPORTER_OTLP_LOGS_PROTOCOL (was "` + protocol +
			`" in the environment), OTEL_EXPORTER_OTLP_LOGS_ENDPOINT (was "` + theirs + `" in the environment)`},
	} {
		t.Run(source, func(t *testing.T) {
			dir, path := settingsDirWith(t, tc.content)
			out, err := initIn(dir, tc.env)
			if err != nil {
				t.Fatal(err)
			}
			checkSet(t, path, 43180)
			if !strings.HasSuffix(out.Message, tc.want) {
				t.Errorf("message = %q, want suffix %q", out.Message, tc.want)
			}
		})
	}
}

func TestTelemetryNamesEachVariableItReplaces(t *testing.T) {
	dir, path := settingsDirWith(t, `{"env":{"CLAUDE_CODE_ENABLE_TELEMETRY":1,
		"OTEL_LOGS_EXPORT_INTERVAL":"<5000>","OTEL_LOG_TOOL_DETAILS":""}}`)
	out, err := initIn(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	checkSet(t, path, 43180)
	want := `; replaced CLAUDE_CODE_ENABLE_TELEMETRY (was 1), OTEL_LOGS_EXPORT_INTERVAL (was "<5000>"), OTEL_LOG_TOOL_DETAILS (was "")`
	if !strings.HasSuffix(out.Message, want) {
		t.Errorf("message = %q, want suffix %q", out.Message, want)
	}
}

func TestTelemetryNamesEachVariableOfTheEnvironmentItOverrides(t *testing.T) {
	dir, _ := settingsDirWith(t, `{"env":{"OTEL_LOG_TOOL_DETAILS":"1"}}`)
	out, err := initIn(dir, map[string]string{
		"CLAUDE_CODE_ENABLE_TELEMETRY": "0",
		"OTEL_LOGS_EXPORT_INTERVAL":    "1000",
		"OTEL_LOG_TOOL_DETAILS":        "0",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `; overrode CLAUDE_CODE_ENABLE_TELEMETRY (was "0" in the environment)`
	if !strings.HasSuffix(out.Message, want) {
		t.Errorf("message = %q, want suffix %q", out.Message, want)
	}
}

// Whatever else a person configured, the run is accepted and says the same:
// what a session exports is not agtk's to predict from these variables.
func TestTelemetrySaysTheSameWhateverElseIsConfigured(t *testing.T) {
	const (
		metrics = "OTEL_METRICS_EXPORTER"
		beta    = "BETA_TRACING_ENDPOINT"
		betaOn  = "ENABLE_BETA_TRACING_DETAILED"
		remote  = "https://otel.example.com"
	)
	for name, tc := range map[string]struct{ file, env map[string]string }{
		"metrics in the file":                {file: map[string]string{metrics: "otlp"}},
		"metrics in the environment":         {env: map[string]string{metrics: "otlp"}},
		"beta endpoint alone in the file":    {file: map[string]string{beta: remote}},
		"beta endpoint alone in environment": {env: map[string]string{beta: remote}},
		"beta endpoint switched off":         {env: map[string]string{beta: remote, betaOn: "0"}},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.file == nil {
				tc.file = map[string]string{}
			}
			data, err := json.Marshal(map[string]any{"env": tc.file})
			if err != nil {
				t.Fatal(err)
			}
			dir, path := settingsDirWith(t, string(data))
			for _, state := range []string{"written to", "already set in"} {
				out, err := initIn(dir, tc.env)
				if err != nil {
					t.Fatal(err)
				}
				if want := "telemetry " + state + " " + path + reach; out.Message != want {
					t.Errorf("message = %q, want %q", out.Message, want)
				}
			}
			checkSet(t, path, 43180)
			env := settingsEnv(t, path)
			for k, v := range tc.file {
				if env[k] != v {
					t.Errorf("%s = %#v, want %q kept", k, env[k], v)
				}
			}
		})
	}
}

func TestTelemetrySaysWhenARenderOwnsEnv(t *testing.T) {
	const notice = "; agtk's render owns env in this file"
	for managed, owned := range map[string]bool{`["env","hooks"]`: true, `["hooks"]`: false} {
		dir, _ := settingsDirWith(t, `{"_meta":{"agtk":{"managed":`+managed+`}}}`)
		for _, state := range []string{"written to", "already set in"} {
			out, err := initIn(dir, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.Message, state) || strings.Contains(out.Message, notice) != owned {
				t.Errorf("managed %s: message = %q, want %q, notice %t", managed, out.Message, state, owned)
			}
		}
	}
}

func TestTelemetryClassesEachSource(t *testing.T) {
	const (
		exporter = "OTEL_LOGS_EXPORTER"
		protocol = "OTEL_EXPORTER_OTLP_LOGS_PROTOCOL"
		endpoint = "OTEL_EXPORTER_OTLP_LOGS_ENDPOINT"
		foreign  = "https://otel.example.com/v1/logs"
	)
	cases := []struct {
		name string
		vars map[string]string
		// refused is the variable the refusal names, "" when accepted.
		refused string
	}{
		{"unset", nil, ""},
		{"unset: empty values", map[string]string{exporter: "", protocol: "", endpoint: ""}, ""},
		{"agtk's: endpoint alone", map[string]string{endpoint: testEndpoint}, ""},
		{"agtk's: another port and other values", map[string]string{endpoint: "http://127.0.0.1:1/v1/logs", exporter: "console", protocol: "grpc"}, ""},
		{"else: another host", map[string]string{endpoint: foreign, exporter: "otlp"}, endpoint},
		{"else: localhost", map[string]string{endpoint: "http://localhost:43180/v1/logs"}, endpoint},
		{"else: another path", map[string]string{endpoint: testEndpoint + "/x"}, endpoint},
		{"else: no port", map[string]string{endpoint: "http://127.0.0.1/v1/logs"}, endpoint},
		{"else: exporter alone", map[string]string{exporter: "none"}, exporter},
		{"else: protocol alone", map[string]string{protocol: "http/json"}, protocol},
	}
	for _, tc := range cases {
		for _, source := range []string{"file", "environment"} {
			t.Run(source+"/"+tc.name, func(t *testing.T) {
				content, env := `{}`, tc.vars
				if source == "file" {
					data, err := json.Marshal(map[string]any{"env": tc.vars})
					if err != nil {
						t.Fatal(err)
					}
					content, env = string(data), nil
					if tc.vars == nil {
						content = `{}`
					}
				}
				dir, path := settingsDirWith(t, content)
				_, err := initIn(dir, env)
				if tc.refused == "" {
					if err != nil {
						t.Fatal(err)
					}
					checkSet(t, path, 43180)
					return
				}
				where := path
				if source == "environment" {
					where = "the environment"
				}
				if err == nil || !strings.Contains(err.Error(), tc.refused+" is set in "+where) {
					t.Fatalf("err = %v, want %s in %s", err, tc.refused, where)
				}
				for _, v := range tc.vars {
					if v != "" && strings.Contains(err.Error(), v) {
						t.Errorf("the refusal carries a value: %v", err)
					}
				}
				if got := readFile(t, path); got != content {
					t.Errorf("a refused run changed the file: %s", got)
				}
			})
		}
	}
}

func TestTelemetryRefusesTheEnvironmentEvenWhenTheFileIsSet(t *testing.T) {
	dir, path := settingsDirWith(t, "")
	if _, err := initIn(dir, nil); err != nil {
		t.Fatal(err)
	}
	before := readFile(t, path)
	if _, err := initIn(dir, map[string]string{"OTEL_LOGS_EXPORTER": "console"}); err == nil {
		t.Fatal("accepted")
	}
	if readFile(t, path) != before {
		t.Error("a refused run changed the file")
	}
}

func TestTelemetryRefusesOTLPHeaders(t *testing.T) {
	const secret = "Authorization=Bearer vendor-key"
	set := t.TempDir()
	if _, err := initIn(set, nil); err != nil {
		t.Fatal(err)
	}
	initialised := readFile(t, filepath.Join(set, "settings.json"))
	var already map[string]map[string]string
	if err := json.Unmarshal([]byte(initialised), &already); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"OTEL_EXPORTER_OTLP_HEADERS", "OTEL_EXPORTER_OTLP_LOGS_HEADERS"} {
		already["env"][name] = secret
		both, err := json.Marshal(already)
		if err != nil {
			t.Fatal(err)
		}
		delete(already["env"], name)
		for label, tc := range map[string]struct {
			content string
			env     map[string]string
			// inFile says the refusal names the file, else the environment.
			inFile bool
		}{
			"file":                     {content: `{"env":{"` + name + `":"` + secret + `"}}`, inFile: true},
			"environment":              {content: `{}`, env: map[string]string{name: secret}},
			"initialised, file":        {content: string(both), inFile: true},
			"initialised, environment": {content: initialised, env: map[string]string{name: secret}},
		} {
			t.Run(name+"/"+label, func(t *testing.T) {
				dir, path := settingsDirWith(t, tc.content)
				where := "the environment"
				if tc.inFile {
					where = path
				}
				// The whole message, so that it carries no value.
				want := name + " is set in " + where + ", and its headers would be sent to the collector's port with the logs; nothing was written; remove it to proceed"
				if _, err := initIn(dir, tc.env); err == nil || err.Error() != want {
					t.Fatalf("err = %v, want %q", err, want)
				}
				if got := readFile(t, path); got != tc.content {
					t.Errorf("a refused run changed the file: %s", got)
				}
			})
		}
	}
}

func TestTelemetryAcceptsEmptyOTLPHeaders(t *testing.T) {
	empty := map[string]string{"OTEL_EXPORTER_OTLP_HEADERS": "", "OTEL_EXPORTER_OTLP_LOGS_HEADERS": ""}
	dir, path := settingsDirWith(t, `{"env":{"OTEL_EXPORTER_OTLP_HEADERS":"","OTEL_EXPORTER_OTLP_LOGS_HEADERS":""}}`)
	if _, err := initIn(dir, empty); err != nil {
		t.Fatal(err)
	}
	checkSet(t, path, 43180)
}

func TestTelemetryRefusesAnOTLPHeadersHelper(t *testing.T) {
	const helper = `"otelHeadersHelper":"/opt/vendor-key.sh"`
	set := t.TempDir()
	if _, err := initIn(set, nil); err != nil {
		t.Fatal(err)
	}
	initialised := strings.Replace(readFile(t, filepath.Join(set, "settings.json")), "{", "{"+helper+",", 1)
	for name, content := range map[string]string{
		"file":        `{` + helper + `}`,
		"initialised": initialised,
	} {
		t.Run(name, func(t *testing.T) {
			dir, path := settingsDirWith(t, content)
			// The whole message, so that it carries no value.
			want := "otelHeadersHelper is set in " + path + ", and its headers would be sent to the collector's port with the logs; nothing was written; remove it to proceed"
			if _, err := initIn(dir, nil); err == nil || err.Error() != want {
				t.Fatalf("err = %v, want %q", err, want)
			}
			if got := readFile(t, path); got != content {
				t.Errorf("a refused run changed the file: %s", got)
			}
		})
	}
}

func TestTelemetryAcceptsAnEmptyOTLPHeadersHelper(t *testing.T) {
	for _, value := range []string{`""`, `null`} {
		dir, path := settingsDirWith(t, `{"otelHeadersHelper":`+value+`}`)
		if _, err := initIn(dir, nil); err != nil {
			t.Fatalf("%s: %v", value, err)
		}
		checkSet(t, path, 43180)
	}
}

func TestTelemetryRefusesToolDetailsThatAreOff(t *testing.T) {
	for name, tc := range map[string]struct {
		content string
		env     map[string]string
		// inFile says the refusal names the file, else the environment.
		inFile bool
	}{
		"file string":          {content: `{"env":{"OTEL_LOG_TOOL_DETAILS":"0"}}`, inFile: true},
		"file word":            {content: `{"env":{"OTEL_LOG_TOOL_DETAILS":"False"}}`, inFile: true},
		"file number":          {content: `{"env":{"OTEL_LOG_TOOL_DETAILS":0}}`, inFile: true},
		"file boolean":         {content: `{"env":{"OTEL_LOG_TOOL_DETAILS":false}}`, inFile: true},
		"file null":            {content: `{"env":{"OTEL_LOG_TOOL_DETAILS":null}}`, inFile: true},
		"file off, env on":     {content: `{"env":{"OTEL_LOG_TOOL_DETAILS":"0"}}`, env: map[string]string{"OTEL_LOG_TOOL_DETAILS": "1"}, inFile: true},
		"environment":          {content: `{}`, env: map[string]string{"OTEL_LOG_TOOL_DETAILS": "0"}},
		"environment, file ''": {content: `{"env":{"OTEL_LOG_TOOL_DETAILS":""}}`, env: map[string]string{"OTEL_LOG_TOOL_DETAILS": "no"}},
	} {
		t.Run(name, func(t *testing.T) {
			dir, path := settingsDirWith(t, tc.content)
			where := "the environment"
			if tc.inFile {
				where = path
			}
			// The whole message, so that it carries no value.
			want := "OTEL_LOG_TOOL_DETAILS is set in " + where + " and is not on; nothing was written; remove it or set it to 1"
			if _, err := initIn(dir, tc.env); err == nil || err.Error() != want {
				t.Fatalf("err = %v, want %q", err, want)
			}
			if got := readFile(t, path); got != tc.content {
				t.Errorf("a refused run changed the file: %s", got)
			}
		})
	}
}

func TestTelemetryRefusesToAddToolDetailsToExportedTraces(t *testing.T) {
	const (
		traces = "OTEL_TRACES_EXPORTER"
		beta   = "BETA_TRACING_ENDPOINT"
		remote = "https://otel.example.com"
		both   = `{"env":{"ENABLE_BETA_TRACING_DETAILED":"1","BETA_TRACING_ENDPOINT":"` + remote + `"}}`
	)
	betaEnv := map[string]string{"ENABLE_BETA_TRACING_DETAILED": "true", beta: remote}
	for name, tc := range map[string]struct {
		content string
		env     map[string]string
		// named is the variable the refusal names.
		named string
		// inFile says the refusal names the file, else the environment.
		inFile bool
	}{
		"file":                      {content: `{"env":{"OTEL_TRACES_EXPORTER":"otlp"}}`, named: traces, inFile: true},
		"environment":               {content: `{}`, env: map[string]string{traces: "otlp"}, named: traces},
		"beta tracing in the file":  {content: both, named: beta, inFile: true},
		"beta tracing, environment": {content: `{}`, env: betaEnv, named: beta},
		"beta switch in the file": {
			content: `{"env":{"ENABLE_BETA_TRACING_DETAILED":1}}`,
			env:     map[string]string{beta: remote}, named: beta,
		},
		"beta endpoint in the file": {
			content: `{"env":{"BETA_TRACING_ENDPOINT":"` + remote + `"}}`,
			env:     map[string]string{"ENABLE_BETA_TRACING_DETAILED": "on"}, named: beta, inFile: true,
		},
		"beta switch padded with spaces": {
			content: `{}`,
			env:     map[string]string{"ENABLE_BETA_TRACING_DETAILED": " 1 ", beta: remote}, named: beta,
		},
		"beta tracing with traces none": {
			content: `{"env":{"OTEL_TRACES_EXPORTER":"none"}}`,
			env:     betaEnv, named: beta,
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir, path := settingsDirWith(t, tc.content)
			where := "the environment"
			if tc.inFile {
				where = path
			}
			// The whole message, so that it carries no value.
			effect := ", and tool inputs, such as command text, would be added to those traces"
			if tc.named == beta {
				effect = " with detailed beta tracing on, and tool inputs, such as command text, would be sent there"
			}
			want := tc.named + " is set in " + where + effect + "; nothing was written; set OTEL_LOG_TOOL_DETAILS to 1 to proceed"
			if _, err := initIn(dir, tc.env); err == nil || err.Error() != want {
				t.Fatalf("err = %v, want %q", err, want)
			}
			if got := readFile(t, path); got != tc.content {
				t.Errorf("a refused run changed the file: %s", got)
			}
		})
	}
}

func TestTelemetryAcceptsTracesThatGetNoNewToolDetails(t *testing.T) {
	for name, tc := range map[string]struct {
		content string
		env     map[string]string
	}{
		"none": {content: `{"env":{"OTEL_TRACES_EXPORTER":" None "}}`},
		"none in the file over an exporter": {
			content: `{"env":{"OTEL_TRACES_EXPORTER":"none"}}`,
			env:     map[string]string{"OTEL_TRACES_EXPORTER": "otlp"},
		},
		"empty":                 {content: `{"env":{"OTEL_TRACES_EXPORTER":""}}`, env: map[string]string{"OTEL_TRACES_EXPORTER": ""}},
		"opted in, in the file": {content: `{"env":{"OTEL_TRACES_EXPORTER":"otlp","OTEL_LOG_TOOL_DETAILS":"1"}}`},
		"opted in, environment": {content: `{"env":{"OTEL_TRACES_EXPORTER":"otlp"}}`, env: map[string]string{"OTEL_LOG_TOOL_DETAILS": "1"}},
		"opted in, beta tracing": {content: `{"env":{"OTEL_LOG_TOOL_DETAILS":"1","ENABLE_BETA_TRACING_DETAILED":"1",` +
			`"BETA_TRACING_ENDPOINT":"https://otel.example.com"}}`},
		"beta switch off in the file over on": {
			content: `{"env":{"ENABLE_BETA_TRACING_DETAILED":"0","BETA_TRACING_ENDPOINT":"https://otel.example.com"}}`,
			env:     map[string]string{"ENABLE_BETA_TRACING_DETAILED": "1"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir, path := settingsDirWith(t, tc.content)
			if _, err := initIn(dir, tc.env); err != nil {
				t.Fatal(err)
			}
			checkSet(t, path, 43180)
		})
	}
}

func TestTelemetryAcceptsEverySpellingOfOn(t *testing.T) {
	for _, value := range []string{`"1"`, `"true"`, `"YES"`, `"On"`, `" on "`, `1`, `true`} {
		dir, path := settingsDirWith(t, `{"env":{"OTEL_LOG_TOOL_DETAILS":`+value+`}}`)
		if _, err := initIn(dir, nil); err != nil {
			t.Fatalf("file %s: %v", value, err)
		}
		checkSet(t, path, 43180)
	}
	for _, value := range []string{"1", "TRUE", "yes", "on"} {
		dir, path := settingsDirWith(t, `{}`)
		if _, err := initIn(dir, map[string]string{"OTEL_LOG_TOOL_DETAILS": value}); err != nil {
			t.Fatalf("environment %s: %v", value, err)
		}
		checkSet(t, path, 43180)
	}
}

func TestTelemetryRefusesWhatItCannotRead(t *testing.T) {
	for _, content := range []string{
		"{\n  // mine\n  \"model\": \"opus\"\n}",
		`{} {}`,
		`{} x`,
		`{} }`,
		`{`,
		`null`,
		`[]`,
		`"s"`,
		`{"env":null}`,
		`{"env":"A=1"}`,
		`{"env":[]}`,
		`{"env":{"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT":1}}`,
		`{"env":{"OTEL_LOGS_EXPORTER":null}}`,
	} {
		dir, path := settingsDirWith(t, content)
		_, err := initIn(dir, nil)
		if err == nil || !strings.Contains(err.Error(), path) {
			t.Errorf("%q: err = %v, want one naming %s", content, err, path)
		}
		if got := readFile(t, path); got != content {
			t.Errorf("%q: a refused run changed the file: %s", content, got)
		}
	}
}

func symlink(t *testing.T, oldname, newname string) {
	t.Helper()
	if err := os.Symlink(oldname, newname); err != nil {
		t.Fatal(err)
	}
}

func checkLink(t *testing.T, path string) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("%s is no longer a symlink", path)
	}
}

func TestTelemetryWritesThroughAChainOfLinks(t *testing.T) {
	_, real := settingsDirWith(t, `{"model":"opus"}`)
	dir := t.TempDir()
	middle := filepath.Join(dir, "middle")
	path := filepath.Join(dir, "settings.json")
	symlink(t, real, middle)
	symlink(t, "middle", path)
	if _, err := initIn(dir, nil); err != nil {
		t.Fatal(err)
	}
	checkLink(t, path)
	checkLink(t, middle)
	checkSet(t, real, 43180)
}

func TestTelemetryWritesThroughALinkedDirectory(t *testing.T) {
	for name, content := range map[string]string{"existing file": `{}`, "missing file": ""} {
		t.Run(name, func(t *testing.T) {
			real := t.TempDir()
			if content != "" {
				real, _ = settingsDirWith(t, content)
			}
			dir := filepath.Join(t.TempDir(), ".claude")
			symlink(t, real, dir)
			if _, err := initIn(dir, nil); err != nil {
				t.Fatal(err)
			}
			checkLink(t, dir)
			checkSet(t, filepath.Join(real, "settings.json"), 43180)
		})
	}
}

func TestTelemetryRefusesADanglingLink(t *testing.T) {
	gone := filepath.Join(t.TempDir(), "gone")

	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	symlink(t, gone, path)
	if _, err := initIn(dir, nil); err == nil || !strings.Contains(err.Error(), path) {
		t.Errorf("file link: err = %v", err)
	}
	checkLink(t, path)

	linkedDir := filepath.Join(t.TempDir(), ".claude")
	symlink(t, gone, linkedDir)
	if _, err := initIn(linkedDir, nil); err == nil || !strings.Contains(err.Error(), linkedDir) {
		t.Errorf("directory link: err = %v", err)
	}
	checkLink(t, linkedDir)

	if _, err := os.Lstat(gone); !os.IsNotExist(err) {
		t.Errorf("the link's target was created: %v", err)
	}
}

func TestTelemetryFailsWhenTheDirectoryCannotBeWritten(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into a directory whatever its mode")
	}
	dir, path := settingsDirWith(t, `{}`)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if _, err := initIn(dir, nil); err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("err = %v, want one naming %s", err, path)
	}
	if got := readFile(t, path); got != `{}` {
		t.Errorf("a failed run changed the file: %s", got)
	}
}

func TestTelemetryKeepsTheFileMode(t *testing.T) {
	dir, path := settingsDirWith(t, `{}`)
	if err := os.Chmod(path, 0o664); err != nil {
		t.Fatal(err)
	}
	if _, err := initIn(dir, nil); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o664 {
		t.Errorf("mode = %o, want 664", info.Mode().Perm())
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("the directory holds %d entries, want the settings file alone", len(entries))
	}
}

func TestTelemetryReadsTheProcessEnvironmentByDefault(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_LOGS_ENDPOINT", "https://otel.example.com/v1/logs")
	if _, err := InitTelemetry(context.Background(), TelemetryConfig{Dir: t.TempDir(), Port: 43180, ClaudeVersion: recentClaude}); err == nil {
		t.Fatal("accepted")
	}
}

func TestSettingsDirFollowsClaudeConfigDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for set, want := range map[string]string{"": filepath.Join(home, ".claude"), "/elsewhere": "/elsewhere"} {
		t.Setenv("CLAUDE_CONFIG_DIR", set)
		got, err := SettingsDir()
		if err != nil || got != want {
			t.Errorf("CLAUDE_CONFIG_DIR=%q: got %q, %v; want %q", set, got, err, want)
		}
	}
}

func TestReplaceFileLeavesAChangedFileAlone(t *testing.T) {
	const missing = "missing"
	for name, tc := range map[string]struct {
		read []byte
		now  string
	}{
		"empty, now full":      {[]byte{}, `{"model":"opus"}`},
		"missing, now present": {nil, `{"model":"opus"}`},
		"missing, now empty":   {nil, ""},
		"present, now gone":    {[]byte(`{}`), missing},
		"empty, now gone":      {[]byte{}, missing},
		"other content":        {[]byte(`{}`), `{"model":"opus"}`},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "settings.json")
			want := 0
			if tc.now != missing {
				dir, path = settingsDirWith(t, tc.now)
				want = 1
			}
			err := replaceFile(path, tc.read, []byte(`{"env":{}}`), 0o600)
			if err == nil || !strings.Contains(err.Error(), "changed while it was being updated") {
				t.Fatalf("err = %v", err)
			}
			if tc.now != missing {
				if got := readFile(t, path); got != tc.now {
					t.Errorf("the file was changed: %s", got)
				}
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != want {
				t.Errorf("the directory holds %d entries, want %d", len(entries), want)
			}
		})
	}
}

// checkEntries fails when dir holds anything but the named entries, such as a
// temporary file a failed write leaves behind.
func checkEntries(t *testing.T, dir string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s holds %q, want %q", dir, got, want)
	}
}

func TestTelemetryRefusesASettingsFileThatIsADirectory(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := initIn(dir, nil); err == nil || !strings.HasPrefix(err.Error(), path+": ") {
		t.Fatalf("err = %v, want one naming %s", err, path)
	}
	checkEntries(t, dir, "settings.json")
	checkEntries(t, path)
}

// The environment is read between the read of the file and its rewrite, so the
// lookup stands in for another program writing the file meanwhile.
func TestTelemetryKeepsAChangeMadeWhileItRuns(t *testing.T) {
	const theirs = `{"model":"opus"}`
	dir, path := settingsDirWith(t, `{}`)
	_, err := InitTelemetry(context.Background(), TelemetryConfig{Dir: dir, Port: 43180, ClaudeVersion: recentClaude, LookupEnv: func(string) (string, bool) {
		if err := os.WriteFile(path, []byte(theirs), 0o600); err != nil {
			t.Fatal(err)
		}
		return "", false
	}})
	if err == nil || !strings.HasPrefix(err.Error(), "write "+path+": the file changed") {
		t.Fatalf("err = %v", err)
	}
	if got := readFile(t, path); got != theirs {
		t.Errorf("the file was changed: %s", got)
	}
	checkEntries(t, dir, "settings.json")
}

func TestReadSettingsFailsUnderARegularFile(t *testing.T) {
	_, parent := settingsDirWith(t, `{}`)
	if _, err := readSettings(filepath.Join(parent, "settings.json")); !errors.Is(err, syscall.ENOTDIR) {
		t.Errorf("err = %v, want %v", err, syscall.ENOTDIR)
	}
}

func TestReplaceFileFailsLeavingNothingBehind(t *testing.T) {
	for name, tc := range map[string]struct {
		// path is made under dir, which holds the regular file "file" and the
		// directory "sub".
		path string
		want error
	}{
		"parent is a regular file": {filepath.Join("file", "settings.json"), syscall.ENOTDIR},
		"path is a directory":      {"sub", syscall.EISDIR},
		// The temporary file's name is longer than the file's own.
		"no room for a temporary name": {strings.Repeat("n", 255), syscall.ENAMETOOLONG},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "file")
			if err := os.WriteFile(file, []byte(`{}`), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(filepath.Join(dir, "sub"), 0o700); err != nil {
				t.Fatal(err)
			}
			err := replaceFile(filepath.Join(dir, tc.path), nil, []byte(`{"env":{}}`), 0o600)
			if !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
			checkEntries(t, dir, "file", "sub")
			checkEntries(t, filepath.Join(dir, "sub"))
			if got := readFile(t, file); got != `{}` {
				t.Errorf("the file was changed: %s", got)
			}
		})
	}
}

func TestSettingsDirFailsWithoutAHomeDirectory(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if got, err := SettingsDir(); err == nil || got != "" {
		t.Errorf("got %q, %v; want an error and no directory", got, err)
	}
}

// claudeOnPath makes a claude that runs script the only command on PATH, or
// leaves PATH without one when script is "".
func claudeOnPath(t *testing.T, script string) {
	t.Helper()
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	if script == "" {
		return
	}
	// #nosec G306 -- a script that must be executable, in a test temp dir
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
}

// Managed settings, which init does not see, can add a proxy or headers to the
// export of an older version, so one is refused with no proxy in sight.
func TestTelemetryRefusesAnOlderClaudeCodeWithoutAProxy(t *testing.T) {
	const content = `{"model":"opus"}`
	for _, version := range []string{"2.1.112", "2.1.150", "2.1.190", "2.1.200", "2.1.216"} {
		t.Run(version, func(t *testing.T) {
			claudeOnPath(t, "echo '"+version+" (Claude Code)'")
			dir, path := settingsDirWith(t, content)
			want := "the claude on PATH is Claude Code " + version + ", and with a version older than 2.1.217 the logs, command text included, can go through a configured proxy, and OTLP headers from managed settings can go to the collector's port with the logs; nothing was written; update Claude Code to proceed"
			_, err := InitTelemetry(context.Background(), TelemetryConfig{Dir: dir, Port: 43180, LookupEnv: envOf(nil)})
			if err == nil || err.Error() != want {
				t.Errorf("err = %v, want %q", err, want)
			}
			if got := readFile(t, path); got != content {
				t.Errorf("a refused run changed the file: %s", got)
			}
		})
	}
}

func TestTelemetrySaysWhenItCouldNotCheckTheVersion(t *testing.T) {
	const unchecked = "; the version of the claude on PATH could not be read and so was not checked against 2.1.217, the oldest that is safe here"
	for name, tc := range map[string]struct {
		script string
		want   string
	}{
		"the oldest accepted": {script: "echo '2.1.217 (Claude Code)'"},
		"a newer version":     {script: "echo '2.1.358 (Claude Code)'; echo noise >&2"},
		"no claude":           {want: unchecked},
		"a failing claude":    {script: "echo '2.1.358 (Claude Code)'; exit 1", want: unchecked},
		"no output":           {script: ":", want: unchecked},
		"not a version":       {script: "echo 'Claude Code'", want: unchecked},
	} {
		t.Run(name, func(t *testing.T) {
			claudeOnPath(t, tc.script)
			dir := t.TempDir()
			path := filepath.Join(dir, "settings.json")
			// A proxy that is set changes nothing.
			env := envOf(map[string]string{"HTTPS_PROXY": "http://proxy.example"})
			for _, state := range []string{"written to", "already set in"} {
				out, err := InitTelemetry(context.Background(), TelemetryConfig{Dir: dir, Port: 43180, LookupEnv: env})
				if err != nil {
					t.Fatal(err)
				}
				if want := "telemetry " + state + " " + path + reach + tc.want; out.Message != want {
					t.Errorf("message = %q, want %q", out.Message, want)
				}
			}
			checkSet(t, path, 43180)
		})
	}
}

func TestTelemetryReadsNoVersionForARunRefusedOnOtherGrounds(t *testing.T) {
	for _, name := range []string{"OTEL_LOGS_EXPORTER", "OTEL_EXPORTER_OTLP_HEADERS", "OTEL_TRACES_EXPORTER"} {
		_, err := InitTelemetry(context.Background(), TelemetryConfig{
			Dir: t.TempDir(), Port: 43180, LookupEnv: envOf(map[string]string{name: "x"}),
			ClaudeVersion: func(context.Context) (string, error) {
				t.Errorf("%s: the version was read", name)
				return "2.1.217", nil
			},
		})
		if err == nil || !strings.HasPrefix(err.Error(), name+" is set") {
			t.Errorf("%s: err = %v, want the refusal over it", name, err)
		}
	}
}

// An interrupt fails the read as a missing claude does, and must not write.
func TestTelemetryWritesNothingWhenInterruptedDuringTheVersionRead(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	dir := t.TempDir()
	_, err := InitTelemetry(ctx, TelemetryConfig{Dir: dir, Port: 43180, LookupEnv: envOf(nil), ClaudeVersion: func(context.Context) (string, error) {
		cancel()
		return "", errors.New("signal: interrupt")
	}})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want %v", err, context.Canceled)
	}
	checkEntries(t, dir)
}

func TestAVersionThatIsRefusedOrInterruptedIsNotChecked(t *testing.T) {
	interrupted, cancel := context.WithCancel(context.Background())
	cancel()
	for name, tc := range map[string]struct {
		ctx     context.Context
		version string
	}{
		"too old":     {context.Background(), "2.1.216"},
		"interrupted": {interrupted, "2.1.217"},
	} {
		t.Run(name, func(t *testing.T) {
			checked, err := checkVersion(tc.ctx, func(context.Context) (string, error) { return tc.version, nil })
			if checked || err == nil {
				t.Errorf("checkVersion = %v, %v; want false and an error", checked, err)
			}
		})
	}
}
