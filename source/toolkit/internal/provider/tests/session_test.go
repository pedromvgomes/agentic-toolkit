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
	"OTEL_TRACES_EXPORTER":             "none",
	"OTEL_LOGS_EXPORT_INTERVAL":        "1000",
	"OTEL_EXPORTER_OTLP_LOGS_PROTOCOL": "http/json",
	"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT": "http://127.0.0.1:4318/v1/logs",
	"OTEL_EXPORTER_OTLP_LOGS_HEADERS":  "",
	"OTEL_EXPORTER_OTLP_HEADERS":       "",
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
// child's is set on the invocation and this process keeps its own. Whatever
// OTLP settings the shell exports, a registered run of a shell with telemetry
// off sets the ones named for logs, holds the metrics and traces exporters off,
// blanks the generic headers and sets no other.
func TestAClaudeRunIsGivenItsSession(t *testing.T) {
	t.Setenv("AGTK_SESSION_ID", "parent")
	defer func() {
		if got := os.Getenv("AGTK_SESSION_ID"); got != "parent" {
			t.Errorf("this process's AGTK_SESSION_ID = %q", got)
		}
	}()
	t.Setenv("CLAUDE_CODE_ENABLE_TELEMETRY", "")
	shell := map[string]string{"ENDPOINT": "https://backend.example", "PROTOCOL": "grpc", "HEADERS": "authorization=Bearer t"}
	for _, exported := range [][]string{
		{},
		{"ENDPOINT", "PROTOCOL", "HEADERS"},
		{"ENDPOINT", "TRACES_HEADERS"},
		{"TRACES_ENDPOINT"},
		{"TRACES_ENDPOINT", "PROTOCOL", "HEADERS"},
		{"ENDPOINT", "PROTOCOL", "HEADERS", "TRACES_ENDPOINT", "TRACES_PROTOCOL", "TRACES_HEADERS", "LOGS_ENDPOINT", "LOGS_PROTOCOL", "LOGS_HEADERS"},
	} {
		for _, signal := range []string{"", "TRACES_", "LOGS_"} {
			for name, value := range shell {
				if !slices.Contains(exported, signal+name) {
					value = ""
				}
				t.Setenv("OTEL_EXPORTER_OTLP_"+signal+name, value)
			}
		}
		plain := command(t, "claudecode", provider.Session{})
		for _, registered := range []bool{false, true} {
			inv := command(t, "claudecode", provider.Session{ID: sessionID, Registered: registered, CollectorPort: 4318})
			if want := append(slices.Clone(plain.Args), "--session-id", sessionID); !slices.Equal(inv.Args, want) {
				t.Errorf("exported=%q registered=%v: args = %q, want %q", exported, registered, inv.Args, want)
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
				t.Errorf("exported=%q registered=%v: env = %v, want %v", exported, registered, inv.Env, want)
			}
		}
	}
}

// The telemetry switch also starts metrics and traces, so a registered run holds
// them off only where the shell has it off. The headers those exporters use are
// blanked in the same case, and the ones named for logs always are.
func TestAClaudeRunLeavesTheUsersMetricsAndTraces(t *testing.T) {
	session := provider.Session{ID: sessionID, Registered: true, CollectorPort: 4318}
	for value, on := range map[string]bool{"": false, "0": false, "1": true, "true": true, " YES ": true, "On": true} {
		t.Setenv("CLAUDE_CODE_ENABLE_TELEMETRY", value)
		env := command(t, "claudecode", session).Env
		for _, name := range []string{"OTEL_METRICS_EXPORTER", "OTEL_TRACES_EXPORTER"} {
			got, set := env[name]
			if set == on || (set && got != "none") {
				t.Errorf("CLAUDE_CODE_ENABLE_TELEMETRY=%q: %s = %q, set %v", value, name, got, set)
			}
		}
		if got, set := env["OTEL_EXPORTER_OTLP_HEADERS"]; set == on || got != "" {
			t.Errorf("CLAUDE_CODE_ENABLE_TELEMETRY=%q: generic headers = %q, set %v", value, got, set)
		}
		if got, set := env["OTEL_EXPORTER_OTLP_LOGS_HEADERS"]; !set || got != "" {
			t.Errorf("CLAUDE_CODE_ENABLE_TELEMETRY=%q: logs headers = %q, set %v", value, got, set)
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
