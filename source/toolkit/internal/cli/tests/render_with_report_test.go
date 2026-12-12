package tests

import (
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

// A hook, MCP server or setting the entry manifest's closure already renders
// is not listed as added when an ephemeral stack re-applies that closure.
func TestRenderWithListsNoExecutableContentAReappliedClosureCarries(t *testing.T) {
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
	if strings.Contains(stderr, "--with") {
		t.Errorf("a re-applied closure's executable content was listed:\n%s", stderr)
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
