package tests

import (
	"fmt"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

func TestParseEntryManifestBytes_AllFields(t *testing.T) {
	body := `description: example consumer
root: ./agentic
context: this repo builds a CLI
platforms:
  - claude
  - codex
memory:
  root: .memory
  agent: claudecode
stacks:
  - github.com/foo/bar.git/stacks/default.yaml@main
  - ./local/stack.yaml
`
	m, err := stack.ParseEntryManifestBytes("t.yaml", []byte(body))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if m.Description != "example consumer" {
		t.Errorf("description = %q", m.Description)
	}
	if m.Context != "this repo builds a CLI" {
		t.Errorf("context = %q", m.Context)
	}
	if m.MemoryRoot() != ".memory" {
		t.Errorf("MemoryRoot() = %q", m.MemoryRoot())
	}
	if m.MemoryAgent() != "claudecode" {
		t.Errorf("MemoryAgent() = %q", m.MemoryAgent())
	}
	got := m.EffectivePlatforms()
	if len(got) != 2 || got[0] != definitions.PlatformClaude || got[1] != definitions.PlatformCodex {
		t.Errorf("EffectivePlatforms() = %v, want [claude codex]", got)
	}
	if len(m.Stacks) != 2 {
		t.Fatalf("stacks = %+v", m.Stacks)
	}
	if m.Stacks[0].Kind != stack.RefURL || m.Stacks[0].URL != "github.com/foo/bar.git/stacks/default.yaml" {
		t.Errorf("stacks[0] = %+v", m.Stacks[0])
	}
	if m.Stacks[1].Kind != stack.RefPath || m.Stacks[1].Path != "local/stack.yaml" {
		t.Errorf("stacks[1] = %+v", m.Stacks[1])
	}
}

func TestParseEntryManifestBytes_DefaultRoot(t *testing.T) {
	m, err := stack.ParseEntryManifestBytes("t.yaml", []byte("description: empty\n"))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if m.EffectiveRoot() != stack.DefaultLocalRoot {
		t.Errorf("EffectiveRoot() = %q, want %q", m.EffectiveRoot(), stack.DefaultLocalRoot)
	}
	if stack.DefaultLocalRoot != "agentic" {
		t.Errorf("DefaultLocalRoot = %q, want %q", stack.DefaultLocalRoot, "agentic")
	}
}

func TestParseEntryManifestBytes_UnknownFieldRejected(t *testing.T) {
	body := "description: typo\nunknown_field: true\n"
	_, err := stack.ParseEntryManifestBytes("t.yaml", []byte(body))
	if err == nil {
		t.Fatal("expected error for unknown field")
	}
}

func TestParseEntryManifestBytes_UnknownPlatformRejected(t *testing.T) {
	body := "description: typo\nplatforms:\n  - cluade\n"
	_, err := stack.ParseEntryManifestBytes("t.yaml", []byte(body))
	if err == nil {
		t.Fatal("expected error for unknown platform")
	}
	if !stack.IsKind(err, stack.ErrUnknownPlatform) {
		t.Errorf("error kind != unknown_platform: %v", err)
	}
}

// An entry manifest names no definitions of its own: its workflows, like
// every other category, come from scanning <root>/workflows/, so a
// `workflows:` list is an unknown field there.
func TestParseEntryManifestBytes_WorkflowsListRejected(t *testing.T) {
	_, err := stack.ParseEntryManifestBytes("t.yaml", []byte("workflows:\n  - triage\n"))
	if err == nil {
		t.Fatal("expected error for a workflows list on an entry manifest")
	}
	if !stack.IsKind(err, stack.ErrUnknownField) {
		t.Errorf("error kind != unknown_field: %v", err)
	}
}

func TestParseEntryManifestBytes_BumpCooldownDays(t *testing.T) {
	cases := []struct {
		name string
		body string
		want int
	}{
		{"omitted", "description: x\n", 7},
		{"empty block", "bump: {}\n", 7},
		{"zero disables", "bump:\n  cooldown_days: 0\n", 0},
		{"explicit", "bump:\n  cooldown_days: 14\n", 14},
		{"the largest count", fmt.Sprintf("bump:\n  cooldown_days: %d\n", stack.MaxBumpCooldownDays), stack.MaxBumpCooldownDays},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, err := stack.ParseEntryManifestBytes("t.yaml", []byte(c.body))
			if err != nil {
				t.Fatalf("err: %v", err)
			}
			if got := m.BumpCooldownDays(); got != c.want {
				t.Errorf("BumpCooldownDays() = %d, want %d", got, c.want)
			}
		})
	}
}

func TestParseEntryManifestBytes_BumpRejectsNegativeAndUnknownKeys(t *testing.T) {
	for name, body := range map[string]string{
		"negative":             "bump:\n  cooldown_days: -1\n",
		"overflows a duration": "bump:\n  cooldown_days: 200000\n",
		"one past the limit":   fmt.Sprintf("bump:\n  cooldown_days: %d\n", stack.MaxBumpCooldownDays+1),
		"unknown key":          "bump:\n  cooldown: 3\n",
		"not a count":          "bump:\n  cooldown_days: soon\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := stack.ParseEntryManifestBytes("t.yaml", []byte(body)); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestParseEntryManifestBytes_BumpCatalog(t *testing.T) {
	m, err := stack.ParseEntryManifestBytes("t.yaml", []byte("bump:\n  catalog: source/catalog\n"))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if m.Bump == nil || m.Bump.Catalog != "source/catalog" {
		t.Errorf("Bump.Catalog = %+v, want source/catalog", m.Bump)
	}
	m, err = stack.ParseEntryManifestBytes("t.yaml", []byte("description: x\n"))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if m.Bump != nil {
		t.Errorf("Bump = %+v, want nil when omitted", m.Bump)
	}
}

func TestParseEntryManifestBytes_BumpCatalogMustStayInsideTheRepo(t *testing.T) {
	for name, body := range map[string]string{
		"absolute":       "bump:\n  catalog: /etc\n",
		"climbs out":     "bump:\n  catalog: ../elsewhere\n",
		"climbs midpath": "bump:\n  catalog: a/../../b\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := stack.ParseEntryManifestBytes("t.yaml", []byte(body))
			if !stack.IsKind(err, stack.ErrInvalidEntry) {
				t.Fatalf("error kind != invalid_entry: %v", err)
			}
		})
	}
}
