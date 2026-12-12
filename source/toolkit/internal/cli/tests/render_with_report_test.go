package tests

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// A skill an ephemeral stack names beats the consumer's own scanned skill of
// the same name, and stderr names both sides; stdout carries only the
// adapters' per-file lines.
func TestRenderWithReportsACollisionWithScannedContent(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	writeFile(t, filepath.Join(work, ".agentic-toolkit", "definitions", "skills", "dup", "SKILL.md"),
		"---\ndescription: Own dup\n---\n\nOwn dup body.\n")
	kit := skillKit(t, "dup", "Ephemeral dup")

	stdout, stderr, err := runCLI(t, work, "render", "--cache", cache, "--with", kit)
	if err != nil {
		t.Fatalf("render --with: %v", err)
	}
	want := "skills/dup from --with " + kit + " beats the one from the entry manifest"
	if !strings.Contains(stderr, want) {
		t.Errorf("stderr does not report the collision %q:\n%s", want, stderr)
	}
	if strings.Contains(stdout, "--with") {
		t.Errorf("the report reached stdout:\n%s", stdout)
	}
	if got := readFile(t, filepath.Join(work, ".claude/skills/dup/SKILL.md")); !strings.Contains(got, "Ephemeral dup body") {
		t.Errorf("the ephemeral skill did not win:\n%s", got)
	}
}

// A skill an ephemeral stack names beats the one a composed repository stack
// supplies, and stderr names that stack.
func TestRenderWithReportsACollisionWithARepositoryStack(t *testing.T) {
	work, cache, url, _ := withWorkdir(t)
	kit := skillKit(t, "foo", "Ephemeral foo")

	_, stderr, err := runCLI(t, work, "render", "--cache", cache, "--with", kit)
	if err != nil {
		t.Fatalf("render --with: %v", err)
	}
	line := reportLine(stderr, "skills/foo from --with "+kit)
	if line == "" {
		t.Fatalf("stderr does not report the collision over foo:\n%s", stderr)
	}
	if !strings.Contains(line, "beats the one from "+url) {
		t.Errorf("the collision does not name the repository stack %s: %q", url, line)
	}
}

// An ephemeral stack re-applying the closure the entry manifest composes
// displaces only its own earlier copies: nothing is reported, and a render
// without --with reports nothing either.
func TestRenderWithReportsNothingForAReappliedClosure(t *testing.T) {
	work, cache, url, _ := withWorkdir(t)
	try := filepath.Join(t.TempDir(), "try.yaml")
	writeFile(t, try, "extends:\n  - "+url+"/.agentic-toolkit/catalog/stacks/default.yaml@main\n")

	_, stderr, err := runCLI(t, work, "render", "--cache", cache, "--with", try)
	if err != nil {
		t.Fatalf("render --with: %v", err)
	}
	if strings.Contains(stderr, "--with") {
		t.Errorf("a re-applied closure was reported:\n%s", stderr)
	}

	_, stderr, err = runCLI(t, work, "render", "--cache", cache)
	if err != nil {
		t.Fatalf("plain render: %v", err)
	}
	if strings.Contains(stderr, "--with") {
		t.Errorf("a render without --with reported:\n%s", stderr)
	}
}

// A hook or MCP server the entry manifest's closure already renders is not
// listed as added when an ephemeral stack re-applies that closure; its
// settings are, because re-applying one moves it later in the merge order.
func TestRenderWithListsNoHookOrServerAReappliedClosureCarries(t *testing.T) {
	url, sha := fixtureRepoFromDir(t, "testdata/allcategories")
	work := t.TempDir()
	cache := t.TempDir()
	stackRef := url + "/.agentic-toolkit/catalog/stacks/default.yaml@main"
	writeFile(t, filepath.Join(work, ".agentic-toolkit", "manifest.yaml"), "stacks:\n  - "+stackRef+"\n")
	writeLockfile(t, filepath.Join(work, ".agentic-toolkit", "lock.yaml"), url, "main", sha)
	try := filepath.Join(t.TempDir(), "try.yaml")
	writeFile(t, try, "extends:\n  - "+stackRef+"\n")

	_, stderr, err := runCLI(t, work, "render", "--cache", cache, "--with", try)
	if err != nil {
		t.Fatalf("render --with: %v", err)
	}
	for _, absent := range []string{"hooks/guard", "mcp/ctx", "beats the one from"} {
		if strings.Contains(stderr, absent) {
			t.Errorf("stderr reports %q for a re-applied closure:\n%s", absent, stderr)
		}
	}
	for _, want := range []string{"settings/base (setting)", "settings/claude-only (setting)"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr does not list %q:\n%s", want, stderr)
		}
	}
}

// A re-applied setting is listed even though the entry manifest's closure
// already renders it: settings merge in stack order, so it takes the
// ephemeral stack's later position and overtakes a differently named setting
// that writes the same key.
func TestRenderWithListsAReappliedSettingThatOvertakesALaterOne(t *testing.T) {
	work := t.TempDir()
	cache := t.TempDir()
	stacks := filepath.Join(work, ".agentic-toolkit", "catalog", "stacks")
	settings := filepath.Join(work, ".agentic-toolkit", "catalog", "settings")
	writeFile(t, filepath.Join(work, ".agentic-toolkit", "manifest.yaml"),
		"stacks:\n  - ./.agentic-toolkit/catalog/stacks/a.yaml\n  - ./.agentic-toolkit/catalog/stacks/b.yaml\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit", "lock.yaml"), emptyLockfile)
	writeFile(t, filepath.Join(stacks, "a.yaml"), "settings:\n  - first\n")
	writeFile(t, filepath.Join(stacks, "b.yaml"), "settings:\n  - second\n")
	writeFile(t, filepath.Join(settings, "first.yaml"), "description: First.\nvalue:\n  model: from-a\n")
	writeFile(t, filepath.Join(settings, "second.yaml"), "description: Second.\nvalue:\n  model: from-b\n")
	withA := filepath.Join(stacks, "a.yaml")

	_, stderr, err := runCLI(t, work, "render", "--cache", cache, "--with", withA)
	if err != nil {
		t.Fatalf("render --with: %v", err)
	}
	if want := "settings/first (setting) from --with " + withA; !strings.Contains(stderr, want) {
		t.Errorf("stderr does not list %q:\n%s", want, stderr)
	}
	if strings.Contains(stderr, "settings/second") {
		t.Errorf("stderr lists settings/second, which no --with stack added:\n%s", stderr)
	}
	if got := readFile(t, filepath.Join(work, ".claude", "settings.json")); !strings.Contains(got, "from-a") {
		t.Errorf("the re-applied setting did not overtake the later one:\n%s", got)
	}
}

// Every hook, MCP server and setting an ephemeral stack's closure adds is
// listed with the stack that added it, including one reached through the
// stack's own `extends:`, and a definition that runs nothing is not.
func TestRenderWithListsTheExecutableContentItsClosureAdds(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	kit := allCategoriesKit(t)
	wrapper := filepath.Join(filepath.Dir(kit), "wrapper.yaml")
	writeFile(t, wrapper, "extends:\n  - ./default.yaml\n")

	_, stderr, err := runCLI(t, work, "render", "--cache", cache, "--with", wrapper)
	if err != nil {
		t.Fatalf("render --with: %v", err)
	}
	if !strings.Contains(stderr, "--with adds 4 definitions that run code:") {
		t.Errorf("stderr does not head the executable listing:\n%s", stderr)
	}
	from := "local:.agentic-toolkit/catalog/stacks/default.yaml (extended by --with " + wrapper + ")"
	for _, want := range []string{
		"hooks/guard (hook) from " + from,
		"mcp/ctx (mcp-server) from " + from,
		"settings/base (setting) from " + from,
		"settings/claude-only (setting) from " + from,
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr does not list %q:\n%s", want, stderr)
		}
	}
	for _, absent := range []string{"skills/review", "rules/style", "instructions/house-style"} {
		if strings.Contains(stderr, absent) {
			t.Errorf("stderr lists %s, which runs nothing:\n%s", absent, stderr)
		}
	}
}

// A skill an ephemeral stack takes from a repository by URL keeps its foreign
// frontmatter, so a `hooks:` key there is listed as executable.
func TestRenderWithListsAURLSkillCarryingHooks(t *testing.T) {
	src := filepath.Join(t.TempDir(), "src")
	if err := copyTree("testdata/primary", src); err != nil {
		t.Fatalf("copy fixture: %v", err)
	}
	writeFile(t, filepath.Join(src, ".agentic-toolkit", "catalog", "skills", "gated", "SKILL.md"),
		"---\nname: gated\ndescription: Runs a hook.\nhooks:\n  PreToolUse:\n    - matcher: Bash\n      hooks:\n        - type: command\n          command: ./check.sh\n---\n\nGated body.\n")
	url, sha := fixtureRepoFromDir(t, src)
	work := t.TempDir()
	cache := t.TempDir()
	writeFile(t, filepath.Join(work, ".agentic-toolkit", "manifest.yaml"),
		"stacks:\n  - "+url+"/.agentic-toolkit/catalog/stacks/default.yaml@main\n")
	writeLockfile(t, filepath.Join(work, ".agentic-toolkit", "lock.yaml"), url, "main", sha)
	try := filepath.Join(t.TempDir(), "try.yaml")
	writeFile(t, try, "skills:\n  - "+url+"/.agentic-toolkit/catalog/skills/gated@main\n")

	_, stderr, err := runCLI(t, work, "render", "--cache", cache, "--with", try)
	if err != nil {
		t.Fatalf("render --with: %v", err)
	}
	if want := "skills/gated (skill-hooks) from --with " + try; !strings.Contains(stderr, want) {
		t.Errorf("stderr does not list %q:\n%s", want, stderr)
	}
}

// --dry-run prints the collision and the executable listing, and writes
// nothing.
func TestRenderWithDryRunReportsAndWritesNothing(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	writeFile(t, filepath.Join(work, ".agentic-toolkit", "definitions", "skills", "review", "SKILL.md"),
		"---\ndescription: Own review\n---\n\nOwn review body.\n")
	kit := allCategoriesKit(t)
	before := snapshotTree(t, work)

	stdout, stderr, err := runCLI(t, work, "render", "--cache", cache, "--dry-run", "--with", kit)
	if err != nil {
		t.Fatalf("render --dry-run --with: %v", err)
	}
	for _, want := range []string{
		"skills/review from --with " + kit + " beats the one from the entry manifest",
		"hooks/guard (hook) from --with " + kit,
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("--dry-run does not report %q:\n%s", want, stderr)
		}
	}
	if strings.Contains(stdout, "beats the one from") || strings.Contains(stdout, "run code") {
		t.Errorf("the report reached stdout:\n%s", stdout)
	}
	if after := snapshotTree(t, work); !reflect.DeepEqual(before, after) {
		t.Errorf("--dry-run wrote: %v", diffTrees(before, after))
	}
}

// reportLine returns the first line of out containing substr, or "".
func reportLine(out, substr string) string {
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, substr) {
			return line
		}
	}
	return ""
}

// A newline in the file name of a stack a --with stack extends stays on its
// line in the collision report, so a file name cannot forge a line that reads
// as agtk's own output. (A newline in the --with path itself never reaches
// the command: the flag splits its value there.)
func TestRenderWithKeepsANewlineInAnExtendedStackNameOnOneReportLine(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	writeFile(t, filepath.Join(work, ".agentic-toolkit", "definitions", "skills", "dup", "SKILL.md"),
		"---\ndescription: Own dup\n---\n\nOwn dup body.\n")
	kit := t.TempDir()
	writeFile(t, filepath.Join(kit, ".agentic-toolkit", "catalog", "skills", "dup", "SKILL.md"),
		"---\ndescription: Ephemeral dup\n---\n\nEphemeral dup body.\n")
	stacks := filepath.Join(kit, ".agentic-toolkit", "catalog", "stacks")
	if err := os.MkdirAll(stacks, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stacks, "child\nforged: line.yaml"), []byte("skills:\n  - dup\n"), 0o644); err != nil {
		t.Skipf("filesystem refuses a newline in a file name: %v", err)
	}
	wrapper := filepath.Join(stacks, "wrapper.yaml")
	writeFile(t, wrapper, "extends:\n  - \"./child\\nforged: line.yaml\"\n")

	_, stderr, err := runCLI(t, work, "render", "--cache", cache, "--with", wrapper)
	if err != nil {
		t.Fatalf("render --with: %v", err)
	}
	if !strings.Contains(stderr, `child\nforged: line.yaml`) {
		t.Errorf("stderr does not carry the escaped name:\n%s", stderr)
	}
	for _, line := range strings.Split(stderr, "\n") {
		if strings.HasPrefix(line, "forged: line.yaml") {
			t.Errorf("a line starts inside the name: %q", line)
		}
	}
}

// hookKit writes a toolkit checkout holding one stack that lists a hook named
// guard running command, with the given extra hook fields, and returns the
// stack's path.
func hookKit(t *testing.T, command, extra string) string {
	t.Helper()
	kit := t.TempDir()
	writeFile(t, filepath.Join(kit, ".agentic-toolkit", "catalog", "hooks", "guard.yaml"),
		"description: Guard shell commands.\nevent: PreToolUse\nmatcher: Bash\nhandler:\n  type: command\n  command: "+command+"\n"+extra)
	stackPath := filepath.Join(kit, ".agentic-toolkit", "catalog", "stacks", "try.yaml")
	writeFile(t, stackPath, "hooks:\n  - guard\n")
	return stackPath
}

// A hook a later --with stack narrows to claude leaves an earlier --with
// stack's hook of the same name rendering for codex: the listing names the
// earlier one with the platform it renders for, and the collision says the
// displaced hook still renders there.
func TestRenderWithListsAnEphemeralFallbackThatRunsCodeOnAnExcludedPlatform(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	a := hookKit(t, "./from-a.sh", "")
	b := hookKit(t, "./from-b.sh", "platforms: [claude]\n")

	_, stderr, err := runCLI(t, work, "render", "--cache", cache, "--with", a, "--with", b)
	if err != nil {
		t.Fatalf("render --with: %v", err)
	}
	if want := "hooks/guard (hook, renders for codex) from --with " + a; !strings.Contains(stderr, want) {
		t.Errorf("stderr does not list the fallback %q:\n%s", want, stderr)
	}
	if want := "hooks/guard (hook) from --with " + b; !strings.Contains(stderr, want) {
		t.Errorf("stderr does not list the winner %q:\n%s", want, stderr)
	}
	if !strings.Contains(stderr, "--with adds 2 definitions that run code:") {
		t.Errorf("stderr does not count the fallback:\n%s", stderr)
	}
	line := reportLine(stderr, "hooks/guard from --with "+b+" beats the one from --with "+a)
	if line == "" {
		t.Fatalf("stderr does not report the collision:\n%s", stderr)
	}
	if !strings.Contains(line, "still renders for codex") {
		t.Errorf("the collision does not say the displaced hook still renders for codex: %q", line)
	}
	if got := readFile(t, filepath.Join(work, ".codex", "config.toml")); !strings.Contains(got, "from-a.sh") {
		t.Errorf("codex does not render the earlier --with stack's hook:\n%s", got)
	}
}

// The report is two blocks, each a counted header and one line per entry: a
// collision whose loser renders nowhere else says nothing about platforms,
// and the executable listing starts on a line of its own.
func TestRenderWithReportsCollisionsAndExecutableContentAsSeparateBlocks(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	writeFile(t, filepath.Join(work, ".agentic-toolkit", "definitions", "skills", "dup", "SKILL.md"),
		"---\ndescription: Own dup\n---\n\nOwn dup body.\n")
	kit := hookKit(t, "./guard.sh", "")
	writeFile(t, filepath.Join(filepath.Dir(filepath.Dir(kit)), "skills", "dup", "SKILL.md"),
		"---\ndescription: Ephemeral dup\n---\n\nEphemeral dup body.\n")
	writeFile(t, filepath.Join(filepath.Dir(filepath.Dir(kit)), "hooks", "lint.yaml"),
		"description: Lint edits.\nevent: PostToolUse\nmatcher: Edit\nhandler:\n  type: command\n  command: ./lint.sh\n")
	writeFile(t, kit, "skills:\n  - dup\nhooks:\n  - guard\n  - lint\n")

	_, stderr, err := runCLI(t, work, "render", "--cache", cache, "--with", kit)
	if err != nil {
		t.Fatalf("render --with: %v", err)
	}
	want := "--with overrides 1 definition:\n" +
		"  skills/dup from --with " + kit + " beats the one from the entry manifest\n" +
		"--with adds 2 definitions that run code:\n" +
		"  hooks/guard (hook) from --with " + kit + "\n" +
		"  hooks/lint (hook) from --with " + kit + "\n"
	if !strings.Contains(stderr, want) {
		t.Errorf("stderr does not carry the report\n%s\ngot:\n%s", want, stderr)
	}
}

// A displaced --with skill a later Claude-only --with skill leaves rendering
// on Codex runs nothing, so the collision names where it still renders and
// nothing is listed as running code.
func TestRenderWithListsNoEphemeralFallbackThatRunsNothing(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	first := skillKit(t, "dup", "First dup")
	second := t.TempDir()
	writeFile(t, filepath.Join(second, ".agentic-toolkit", "catalog", "skills", "dup", "SKILL.md"),
		"---\ndescription: Claude dup\nplatforms: [claude]\n---\n\nClaude dup body.\n")
	stackPath := filepath.Join(second, ".agentic-toolkit", "catalog", "stacks", "try.yaml")
	writeFile(t, stackPath, "skills:\n  - dup\n")

	_, stderr, err := runCLI(t, work, "render", "--cache", cache, "--with", first, "--with", stackPath)
	if err != nil {
		t.Fatalf("render --with: %v", err)
	}
	line := reportLine(stderr, "skills/dup from --with "+stackPath+" beats the one from --with "+first)
	if !strings.HasSuffix(line, ", which still renders for codex") {
		t.Errorf("the collision does not say the displaced skill still renders for codex: %q\n%s", line, stderr)
	}
	if strings.Contains(stderr, "run code") {
		t.Errorf("a skill that runs nothing is listed as running code:\n%s", stderr)
	}
	if got := readFile(t, filepath.Join(work, ".agents", "skills", "dup", "SKILL.md")); !strings.Contains(got, "First dup body") {
		t.Errorf("codex does not render the displaced skill:\n%s", got)
	}
}
