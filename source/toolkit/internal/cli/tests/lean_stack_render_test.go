package tests

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The lean stack keeps a session's output small: an instruction to write the least code
// that fully solves the task, and Claude Code's built-in Concise output style. The style
// depends on the `outputStyle` key reaching Claude's settings.json and staying out of Codex's
// config.toml, where an unknown top-level key becomes a stray entry.

const leanInstructionHeading = "Write the least code that fully solves the task"

// leanInstructionGuidance is guidance from the instruction's body, so a render that carries
// only the heading does not pass. The last two are its safeguards against cutting too much.
var leanInstructionGuidance = []string{
	"Take the first option that fully works",
	"Never cut validation at trust boundaries",
	"error handling that prevents data loss",
}

// leanInstructionBudget bounds the instruction's size: it lands in CLAUDE.md and AGENTS.md
// on every session of every consumer on the default stack.
const leanInstructionBudget = 2500

func TestTheLeanStackSelectsTheConciseOutputStyleAndCarriesTheInstruction(t *testing.T) {
	apply := renderStack(t, "lean")

	assertOutputStyle(t, filepath.Join(apply, ".claude/settings.json"), "Concise")
	assertLeanInstruction(t, filepath.Join(apply, "CLAUDE.md"))
}

// The default stack extends the lean stack, so a consumer on the default stack gets both.
func TestTheDefaultStackSelectsTheConciseOutputStyleAndCarriesTheInstruction(t *testing.T) {
	apply := renderDefaultStack(t)

	assertOutputStyle(t, filepath.Join(apply, ".claude/settings.json"), "Concise")
	assertLeanInstruction(t, filepath.Join(apply, "CLAUDE.md"))
}

func TestTheLeanStacksOutputStyleDoesNotReachCodexButItsInstructionDoes(t *testing.T) {
	work, cache := leanAndSharedWorkdir(t, nil)

	if _, stderr, err := runCLI(t, work, "render", "--cache", cache); err != nil {
		t.Fatalf("render: %v\nstderr:\n%s", err, stderr)
	}

	// The un-narrowed fragment in the same run proves Codex's config exists and is being
	// written, so the absence below is the platform narrowing and not a missing file.
	cfg := readFile(t, filepath.Join(work, ".codex/config.toml"))
	if !strings.Contains(cfg, "gpt-5-codex") {
		t.Fatalf("codex config.toml was not rendered from the shared fragment:\n%s", cfg)
	}
	if strings.Contains(cfg, "outputStyle") || strings.Contains(cfg, "Concise") {
		t.Errorf("a claude-only output style reached config.toml:\n%s", cfg)
	}

	assertOutputStyle(t, filepath.Join(work, ".claude/settings.json"), "Concise")
	assertLeanInstruction(t, filepath.Join(work, "AGENTS.md"))
}

// A settings definition the consumer owns sorts after every stack, so its `outputStyle` wins.
func TestAConsumerSettingsDefinitionTakesTheOutputStyleBack(t *testing.T) {
	work, cache := leanAndSharedWorkdir(t, map[string]string{
		".agentic-toolkit/definitions/settings/own-style.yaml": "name: own-style\n" +
			"description: The consumer's own output style.\n" +
			"platforms: [claude]\n" +
			"value:\n  outputStyle: Explanatory\n",
	})

	if _, stderr, err := runCLI(t, work, "render", "--cache", cache); err != nil {
		t.Fatalf("render: %v\nstderr:\n%s", err, stderr)
	}

	assertOutputStyle(t, filepath.Join(work, ".claude/settings.json"), "Explanatory")
}

// A hand-written `outputStyle` in settings.json is overwritten once a definition owns the
// key; settings.local.json is never read or written.
func TestRenderOverwritesAHandWrittenOutputStyleAndLeavesSettingsLocalAlone(t *testing.T) {
	local := "{\n  \"outputStyle\": \"Learning\"\n}\n"
	work, cache := leanAndSharedWorkdir(t, map[string]string{
		".claude/settings.json":       "{\n  \"outputStyle\": \"Learning\",\n  \"theme\": \"dark\"\n}\n",
		".claude/settings.local.json": local,
	})

	if _, stderr, err := runCLI(t, work, "render", "--cache", cache); err != nil {
		t.Fatalf("render: %v\nstderr:\n%s", err, stderr)
	}

	settings := filepath.Join(work, ".claude/settings.json")
	assertOutputStyle(t, settings, "Concise")
	if !strings.Contains(readFile(t, settings), `"theme": "dark"`) {
		t.Errorf("a key no definition owns was not preserved:\n%s", readFile(t, settings))
	}
	if got := readFile(t, filepath.Join(work, ".claude/settings.local.json")); got != local {
		t.Errorf("settings.local.json changed:\n%s", got)
	}
}

// Once a key is managed, a render that no longer lists the definition removes it.
func TestRenderRemovesTheManagedOutputStyleWhenTheStackIsNoLongerListed(t *testing.T) {
	work, cache := leanAndSharedWorkdir(t, nil)

	if _, stderr, err := runCLI(t, work, "render", "--cache", cache); err != nil {
		t.Fatalf("render: %v\nstderr:\n%s", err, stderr)
	}
	settings := filepath.Join(work, ".claude/settings.json")
	assertOutputStyle(t, settings, "Concise")

	manifest := filepath.Join(work, ".agentic-toolkit", "manifest.yaml")
	body := readFile(t, manifest)
	var kept []string
	for _, line := range strings.Split(body, "\n") {
		if !strings.Contains(line, "stacks/lean.yaml") {
			kept = append(kept, line)
		}
	}
	writeFile(t, manifest, strings.Join(kept, "\n"))

	if _, stderr, err := runCLI(t, work, "render", "--cache", cache); err != nil {
		t.Fatalf("second render: %v\nstderr:\n%s", err, stderr)
	}
	if got, present := outputStyleOf(t, settings); present {
		t.Errorf("outputStyle = %q is still present after the stack was dropped, want the key removed", got)
	}
}

func TestTheLeanInstructionStaysWithinItsSizeBudget(t *testing.T) {
	body := readFile(t, filepath.Join(repoRoot(t), ".agentic-toolkit/catalog/instructions/write-less-code.md"))
	if len(body) > leanInstructionBudget {
		t.Errorf("write-less-code.md is %d bytes, over its %d-byte budget", len(body), leanInstructionBudget)
	}
}

// assertLeanInstruction checks that a rendered instruction file carries the instruction's
// heading and guidance from its body.
func assertLeanInstruction(t *testing.T, path string) {
	t.Helper()

	got := readFile(t, path)
	for _, want := range append([]string{leanInstructionHeading}, leanInstructionGuidance...) {
		if !strings.Contains(got, want) {
			t.Errorf("%s does not carry %q:\n%s", filepath.Base(path), want, got)
		}
	}
}

// assertOutputStyle checks that a Claude settings file carries the key with the given value.
func assertOutputStyle(t *testing.T, path, want string) {
	t.Helper()

	got, present := outputStyleOf(t, path)
	if !present || got != want {
		t.Errorf("%s: outputStyle = %q (present=%v), want %q", filepath.Base(path), got, present, want)
	}
}

// outputStyleOf returns the `outputStyle` key of a Claude settings file and whether the key is
// present as a string. A key that is absent, null or not a string reports present as false, so
// a renderer that blanks the key instead of deleting it is distinguishable from one that
// removes it only through the value.
func outputStyleOf(t *testing.T, path string) (value string, present bool) {
	t.Helper()

	raw := readFile(t, path)
	var settings map[string]any
	if err := json.Unmarshal([]byte(raw), &settings); err != nil {
		t.Fatalf("%s is not JSON: %v\n%s", path, err, raw)
	}
	if _, ok := settings["outputStyle"]; ok {
		value, present = settings["outputStyle"].(string)
		if !present {
			t.Fatalf("%s: outputStyle is present but is not a string:\n%s", path, raw)
		}
	}
	return value, present
}

// leanAndSharedWorkdir stages the real lean stack beside a fixture stack carrying a setting
// both platforms read, as a consumer opted into both platforms. extra maps paths under the
// consumer's working directory to content written before the first render.
func leanAndSharedWorkdir(t *testing.T, extra map[string]string) (work, cache string) {
	t.Helper()

	repo := repoRoot(t)
	catalog := ".agentic-toolkit/catalog/"
	src := t.TempDir()
	for _, f := range []string{
		"stacks/lean.yaml",
		"settings/output-style-concise.yaml",
		"instructions/write-less-code.md",
	} {
		writeFile(t, filepath.Join(src, catalog, f), readFile(t, filepath.Join(repo, catalog, f)))
	}
	writeFile(t, filepath.Join(src, catalog, "stacks/shared.yaml"), "description: A setting both platforms read.\nsettings:\n  - base\n")
	writeFile(t, filepath.Join(src, catalog, "settings/base.yaml"),
		"description: Baseline settings fragment.\nvalue:\n  model: gpt-5-codex\n")

	url, sha := fixtureRepoFromDir(t, src)
	work = t.TempDir()
	cache = t.TempDir()
	writeFile(t, filepath.Join(work, ".agentic-toolkit", "manifest.yaml"),
		"stacks:\n  - "+url+"/"+catalog+"stacks/lean.yaml@main\n  - "+url+"/"+catalog+"stacks/shared.yaml@main\n"+
			"platforms:\n  - claude\n  - codex\n")
	writeLockfile(t, filepath.Join(work, ".agentic-toolkit", "lock.yaml"), url, "main", sha)
	for rel, content := range extra {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(work, rel)), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(work, rel), content)
	}
	return work, cache
}
