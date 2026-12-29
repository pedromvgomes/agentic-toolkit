package tests

import (
	"encoding/json"
	"strings"
	"testing"
)

// The usage stack is opt-in: it registers two Claude hooks that report a session to the
// Collector. It writes no `env` key, since the telemetry variables belong in the person's
// own settings, which `agtk monitor init` writes.

type usageHookEntry struct {
	Matcher *string `json:"matcher"`
	Hooks   []struct {
		Command string `json:"command"`
		Timeout int    `json:"timeout"`
		Async   bool   `json:"async"`
	} `json:"hooks"`
}

func usageSettings(t *testing.T, apply string) (hooks map[string][]usageHookEntry, keys map[string]json.RawMessage) {
	t.Helper()

	raw := []byte(readRendered(t, apply, ".claude/settings.json"))
	var settings struct {
		Hooks map[string][]usageHookEntry `json:"hooks"`
	}
	if err := json.Unmarshal(raw, &settings); err != nil {
		t.Fatalf("settings.json: %v", err)
	}
	if err := json.Unmarshal(raw, &keys); err != nil {
		t.Fatalf("settings.json: %v", err)
	}
	return settings.Hooks, keys
}

// usageHookCommands returns the commands the usage stack renders for its two events.
func usageHookCommands(t *testing.T) (sessionStart, promptSubmit string) {
	t.Helper()

	hooks, _ := usageSettings(t, renderStack(t, "usage"))
	for _, event := range []string{"SessionStart", "UserPromptSubmit"} {
		if len(hooks[event]) != 1 || len(hooks[event][0].Hooks) != 1 {
			t.Fatalf("the usage stack renders %+v for %s, want one hook", hooks[event], event)
		}
	}
	return hooks["SessionStart"][0].Hooks[0].Command, hooks["UserPromptSubmit"][0].Hooks[0].Command
}

func TestTheUsageStackRendersItsTwoHooksAndNoEnv(t *testing.T) {
	hooks, keys := usageSettings(t, renderStack(t, "usage"))

	if len(hooks) != 2 {
		t.Errorf("the usage stack renders %d events, want 2: %+v", len(hooks), hooks)
	}
	for _, want := range []struct {
		event, call string
		timeout     int
	}{
		{"SessionStart", "agtk session init CLAUDE", 30},
		{"UserPromptSubmit", "agtk session prompt", 5},
	} {
		entries := hooks[want.event]
		if len(entries) != 1 || len(entries[0].Hooks) != 1 {
			t.Errorf("%s: %+v, want one hook", want.event, entries)
			continue
		}
		if m := entries[0].Matcher; m != nil && *m != "" {
			t.Errorf("%s: matcher %q, want none", want.event, *m)
		}
		h := entries[0].Hooks[0]
		if !strings.Contains(h.Command, want.call) {
			t.Errorf("%s: the command does not run %q:\n%s", want.event, want.call, h.Command)
		}
		if h.Timeout != want.timeout {
			t.Errorf("%s: timeout %d, want %d", want.event, h.Timeout, want.timeout)
		}
		if h.Async {
			t.Errorf("%s: the hook is async", want.event)
		}
	}
	if env, ok := keys["env"]; ok {
		t.Errorf("the usage stack writes an env key: %s", env)
	}
}

func TestTheDefaultStackRendersNeitherUsageHook(t *testing.T) {
	settings := readRendered(t, renderDefaultStack(t), ".claude/settings.json")

	for _, call := range []string{"agtk monitor start", "agtk session init", "agtk session prompt"} {
		if strings.Contains(settings, call) {
			t.Errorf("the default stack renders a hook that runs %q", call)
		}
	}
}
