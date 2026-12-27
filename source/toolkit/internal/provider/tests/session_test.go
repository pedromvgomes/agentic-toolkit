package tests

import (
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	agentic "go.pedromvgomes.dev/agentic-driver"
	"go.pedromvgomes.dev/agentic-driver/claudecode"

	"github.com/pedromvgomes/agentic-toolkit/internal/provider"
	"github.com/pedromvgomes/agentic-toolkit/internal/sessioninit"
)

const sessionID = "0b6f9a52-3c1e-4d7a-9f10-5a2b8c4d6e7f"

var telemetry = map[string]string{
	"CLAUDE_CODE_ENABLE_TELEMETRY":      "1",
	"OTEL_LOGS_EXPORTER":                "otlp",
	"OTEL_METRICS_EXPORTER":             "none",
	"OTEL_LOGS_EXPORT_INTERVAL":         "1000",
	"OTEL_EXPORTER_OTLP_LOGS_PROTOCOL":  "http/json",
	"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT":  "http://127.0.0.1:4318/v1/logs",
	"OTEL_EXPORTER_OTLP_HEADERS":        "",
	"OTEL_EXPORTER_OTLP_LOGS_HEADERS":   "",
	"OTEL_EXPORTER_OTLP_TRACES_HEADERS": "",
}

var request = agentic.Request{Prompt: "x", AllowedTools: []string{"Read"}, DisallowedTools: []string{"Bash"}}

func command(t *testing.T, name string, session provider.Session) agentic.Invocation {
	t.Helper()
	p, err := provider.New(name, session)
	if err != nil {
		t.Fatal(err)
	}
	req := request
	if name == "codex" {
		req = agentic.Request{Prompt: "x"}
	}
	inv, err := p.StreamCommand(req)
	if err != nil {
		t.Fatal(err)
	}
	return inv
}

// A run started inside another session inherits that session's id, so the
// child's is set on the invocation and this process keeps its own.
func TestAClaudeRunIsGivenItsSession(t *testing.T) {
	t.Setenv("AGTK_SESSION_ID", "parent")
	t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", "")
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_HEADERS", "")
	defer func() {
		if got := os.Getenv("AGTK_SESSION_ID"); got != "parent" {
			t.Errorf("this process's AGTK_SESSION_ID = %q", got)
		}
	}()
	plain := command(t, "claudecode", provider.Session{})
	for _, registered := range []bool{false, true} {
		inv := command(t, "claudecode", provider.Session{ID: sessionID, Registered: registered, CollectorPort: 4318})
		if want := append(slices.Clone(plain.Args), "--session-id", sessionID); !slices.Equal(inv.Args, want) {
			t.Errorf("registered=%v: args = %q, want %q", registered, inv.Args, want)
		}
		want := map[string]string{sessioninit.EnvSessionID: sessionID}
		for k, v := range plain.Env {
			want[k] = v
		}
		if registered {
			for k, v := range telemetry {
				want[k] = v
			}
		}
		if !reflect.DeepEqual(inv.Env, want) {
			t.Errorf("registered=%v: env = %v, want %v", registered, inv.Env, want)
		}
	}
}

// export is where Claude Code sends one signal, and with what.
type export struct {
	endpoint, protocol string
	headers            map[string]string
}

// exportOf resolves a signal's settings as Claude Code does: the signal's own
// endpoint and protocol win over the generic ones, a generic endpoint gets the
// signal's path, and the headers of both are merged, the generic value winning.
func exportOf(env map[string]string, signal string) export {
	own := "OTEL_EXPORTER_OTLP_" + strings.ToUpper(signal) + "_"
	e := export{env[own+"ENDPOINT"], env[own+"PROTOCOL"], map[string]string{}}
	if generic := env["OTEL_EXPORTER_OTLP_ENDPOINT"]; e.endpoint == "" && generic != "" {
		e.endpoint = generic + "/v1/" + signal
	}
	if e.protocol == "" {
		e.protocol = env["OTEL_EXPORTER_OTLP_PROTOCOL"]
	}
	for _, list := range []string{env[own+"HEADERS"], env["OTEL_EXPORTER_OTLP_HEADERS"]} {
		for _, pair := range strings.Split(list, ",") {
			if k, v, ok := strings.Cut(pair, "="); ok {
				e.headers[k] = v
			}
		}
	}
	return e
}

// Whatever the shell exports, a registered run's logs go to the collector
// without the shell's headers, and its traces go where they would have gone.
func TestARegisteredRunRedirectsItsLogsAndNothingElse(t *testing.T) {
	const prefix = "OTEL_EXPORTER_OTLP_"
	names := []string{prefix + "ENDPOINT", prefix + "PROTOCOL", prefix + "HEADERS"}
	for _, signal := range []string{"LOGS_", "TRACES_"} {
		names = append(names, prefix+signal+"ENDPOINT", prefix+signal+"PROTOCOL", prefix+signal+"HEADERS")
	}
	const token = "Authorization=Bearer t"
	for name, shell := range map[string]map[string]string{
		"nothing exported": {},
		"logs backend": {
			prefix + "HEADERS": token, prefix + "LOGS_HEADERS": "x-key=l",
			prefix + "LOGS_ENDPOINT": "https://vendor.example/v1/logs", prefix + "LOGS_PROTOCOL": "grpc",
		},
		"traces endpoint, generic headers": {
			prefix + "HEADERS": token, prefix + "PROTOCOL": "grpc", prefix + "TRACES_ENDPOINT": "https://traces.example/v1/traces",
		},
		"generic endpoint, traces headers":  {prefix + "ENDPOINT": "https://backend.example", prefix + "TRACES_HEADERS": token},
		"generic endpoint, generic headers": {prefix + "ENDPOINT": "https://backend.example", prefix + "HEADERS": token},
		"traces endpoint, no protocol":      {prefix + "TRACES_ENDPOINT": "https://traces.example/v1/traces"},
		"both headers": {
			prefix + "ENDPOINT": "https://backend.example",
			prefix + "HEADERS":  token + ",x-key=generic", prefix + "TRACES_HEADERS": "x-key=traces,x-own=1",
		},
	} {
		t.Run(name, func(t *testing.T) {
			child := map[string]string{}
			for _, k := range names {
				t.Setenv(k, shell[k])
				child[k] = shell[k]
			}
			for k, v := range command(t, "claudecode", provider.Session{ID: sessionID, Registered: true, CollectorPort: 4318}).Env {
				child[k] = v
			}
			if got, want := exportOf(child, "logs"), (export{"http://127.0.0.1:4318/v1/logs", "http/json", map[string]string{}}); !reflect.DeepEqual(got, want) {
				t.Errorf("logs = %v, want %v", got, want)
			}
			if got, want := exportOf(child, "traces"), exportOf(shell, "traces"); !reflect.DeepEqual(got, want) {
				t.Errorf("traces = %v, want %v", got, want)
			}
		})
	}
}

func TestARunWithoutASessionIsUnchanged(t *testing.T) {
	p, err := claudecode.NewOnPath()
	if err != nil {
		t.Fatal(err)
	}
	want, err := p.StreamCommand(request)
	if err != nil {
		t.Fatal(err)
	}
	if got := command(t, "claudecode", provider.Session{}); !reflect.DeepEqual(got, want) {
		t.Errorf("claudecode: %v, want %v", got, want)
	}
	session := provider.Session{ID: sessionID, Registered: true, CollectorPort: 4318}
	if got, want := command(t, "codex", session), command(t, "codex", provider.Session{}); !reflect.DeepEqual(got, want) {
		t.Errorf("codex: %v, want %v", got, want)
	}
}

// The driver finds what a provider can do by type assertion, so a session must
// neither hide a capability nor add one.
func TestASessionKeepsTheProvidersCapabilities(t *testing.T) {
	capabilities := func(session provider.Session) []bool {
		p, err := provider.New("claudecode", session)
		if err != nil {
			t.Fatal(err)
		}
		_, isolator := p.(agentic.Isolator)
		_, models := p.(agentic.ModelResolver)
		_, limiter := p.(agentic.ConcurrencyLimiter)
		_, resumer := p.(agentic.Resumer)
		_, agents := p.(agentic.AgentDefiner)
		_, permitter := p.(agentic.Permitter)
		_, disallower := p.(agentic.Disallower)
		_, turns := p.(agentic.TurnLimiter)
		_, schema := p.(agentic.SchemaConstrainer)
		_, pinner := p.(agentic.Pinner)
		_, installer := p.(agentic.Installer)
		_, blocks := p.(agentic.BlockReporter)
		return []bool{isolator, models, limiter, resumer, agents, permitter, disallower, turns, schema, pinner, installer, blocks}
	}
	with, without := capabilities(provider.Session{ID: sessionID}), capabilities(provider.Session{})
	if !slices.Equal(with, without) {
		t.Errorf("capabilities with a session = %v, without = %v", with, without)
	}
}
