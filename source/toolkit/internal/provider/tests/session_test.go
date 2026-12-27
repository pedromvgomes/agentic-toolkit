package tests

import (
	"os"
	"reflect"
	"slices"
	"testing"

	agentic "go.pedromvgomes.dev/agentic-driver"
	"go.pedromvgomes.dev/agentic-driver/claudecode"

	"github.com/pedromvgomes/agentic-toolkit/internal/provider"
	"github.com/pedromvgomes/agentic-toolkit/internal/sessioninit"
)

const sessionID = "0b6f9a52-3c1e-4d7a-9f10-5a2b8c4d6e7f"

var telemetry = map[string]string{
	"CLAUDE_CODE_ENABLE_TELEMETRY":     "1",
	"OTEL_LOGS_EXPORTER":               "otlp",
	"OTEL_METRICS_EXPORTER":            "none",
	"OTEL_EXPORTER_OTLP_PROTOCOL":      "http/json",
	"OTEL_EXPORTER_OTLP_ENDPOINT":      "http://127.0.0.1:4318",
	"OTEL_LOGS_EXPORT_INTERVAL":        "1000",
	"OTEL_EXPORTER_OTLP_LOGS_PROTOCOL": "http/json",
	"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT": "http://127.0.0.1:4318/v1/logs",
	"OTEL_EXPORTER_OTLP_HEADERS":       "",
	"OTEL_EXPORTER_OTLP_LOGS_HEADERS":  "",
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
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "")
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

// The generic headers and protocol a registered run sets reach every signal
// that names none of its own, the user's traces backend included.
func TestARegisteredRunKeepsTheTracesBackendsSettings(t *testing.T) {
	const endpoint = "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT"
	const headers, protocol = "OTEL_EXPORTER_OTLP_TRACES_HEADERS", "OTEL_EXPORTER_OTLP_TRACES_PROTOCOL"
	t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", "Authorization=Bearer t")
	t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", "grpc")
	for _, c := range []struct {
		name, endpoint, set string
		want                map[string]string
	}{
		{"inherited", "https://traces.example/v1/traces", "", map[string]string{headers: "Authorization=Bearer t", protocol: "grpc"}},
		{"named for traces", "https://traces.example/v1/traces", "own", map[string]string{}},
		{"no traces endpoint", "", "", map[string]string{}},
	} {
		t.Setenv(endpoint, c.endpoint)
		t.Setenv(headers, c.set)
		t.Setenv(protocol, c.set)
		env := command(t, "claudecode", provider.Session{ID: sessionID, Registered: true, CollectorPort: 4318}).Env
		got := map[string]string{}
		for _, k := range []string{headers, protocol} {
			if v, ok := env[k]; ok {
				got[k] = v
			}
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: traces variables = %v, want %v", c.name, got, c.want)
		}
		for _, k := range []string{"OTEL_EXPORTER_OTLP_HEADERS", "OTEL_EXPORTER_OTLP_LOGS_HEADERS"} {
			if v, ok := env[k]; !ok || v != "" {
				t.Errorf("%s: %s = %q, set=%v, want it blanked", c.name, k, v, ok)
			}
		}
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
