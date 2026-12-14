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

// leanInstructionBudget bounds the instruction's size: it lands in CLAUDE.md and AGENTS.md
// on every session of every consumer on the default stack.
const leanInstructionBudget = 2500

func TestTheLeanStackSelectsTheConciseOutputStyleAndCarriesTheInstruction(t *testing.T) {
	apply := renderStack(t, "lean")

	if got := outputStyleOf(t, filepath.Join(apply, ".claude/settings.json")); got != "Concise" {
		t.Errorf("outputStyle = %q, want Concise", got)
	}
	if claude := readFile(t, filepath.Join(apply, "CLAUDE.md")); !strings.Contains(claude, leanInstructionHeading) {
		t.Errorf("the instruction did not reach CLAUDE.md:\n%s", claude)
	}
}

// The default stack extends the lean stack, so a consumer on the default stack gets both.
func TestTheDefaultStackSelectsTheConciseOutputStyleAndCarriesTheInstruction(t *testing.T) {
	apply := renderDefaultStack(t)

	if got := outputStyleOf(t, filepath.Join(apply, ".claude/settings.json")); got != "Concise" {
		t.Errorf("outputStyle = %q, want Concise", got)
	}
	if claude := readFile(t, filepath.Join(apply, "CLAUDE.md")); !strings.Contains(claude, leanInstructionHeading) {
		t.Errorf("the instruction did not reach CLAUDE.md:\n%s", claude)
	}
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

	if got := outputStyleOf(t, filepath.Join(work, ".claude/settings.json")); got != "Concise" {
		t.Errorf("claude: outputStyle = %q, want Concise", got)
	}
	if agents := readFile(t, filepath.Join(work, "AGENTS.md")); !strings.Contains(agents, leanInstructionHeading) {
		t.Errorf("the instruction did not reach AGENTS.md:\n%s", agents)
	}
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

	if got := outputStyleOf(t, filepath.Join(work, ".claude/settings.json")); got != "Explanatory" {
		t.Errorf("outputStyle = %q, want the consumer's Explanatory", got)
	}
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
	if got := outputStyleOf(t, settings); got != "Concise" {
		t.Errorf("outputStyle = %q, want Concise to replace the hand-written Learning", got)
	}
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
	if got := outputStyleOf(t, settings); got != "Concise" {
		t.Fatalf("outputStyle = %q before the stack was dropped, want Concise", got)
	}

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
	if got := outputStyleOf(t, settings); got != "" {
		t.Errorf("outputStyle = %q after the stack was dropped, want it removed", got)
	}
}

func TestTheLeanInstructionStaysWithinItsSizeBudget(t *testing.T) {
	body := readFile(t, filepath.Join(repoRoot(t), ".agentic-toolkit/catalog/instructions/write-less-code.md"))
	if len(body) > leanInstructionBudget {
		t.Errorf("write-less-code.md is %d bytes, over its %d-byte budget", len(body), leanInstructionBudget)
	}
}

// outputStyleOf returns the `outputStyle` key of a Claude settings file, or "" when it has none.
func outputStyleOf(t *testing.T, path string) string {
	t.Helper()

	raw := readFile(t, path)
	var settings map[string]any
	if err := json.Unmarshal([]byte(raw), &settings); err != nil {
		t.Fatalf("%s is not JSON: %v\n%s", path, err, raw)
	}
	got, _ := settings["outputStyle"].(string)
	return got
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
