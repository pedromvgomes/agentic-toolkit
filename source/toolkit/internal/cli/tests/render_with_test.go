package tests

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// withWorkdir stages a consumer composing the primary fixture's default
// stack, locked, opted into both platforms, and returns it with an empty
// cache, the fixture's URL and its locked commit.
func withWorkdir(t *testing.T) (work, cache, url, sha string) {
	t.Helper()
	url, sha = fixtureRepoFromDir(t, "testdata/primary")
	work = t.TempDir()
	cache = t.TempDir()
	body := "stacks:\n  - " + url + "/.agentic-toolkit/catalog/stacks/default.yaml@main\n" +
		"platforms:\n  - claude\n  - codex\n"
	writeFile(t, filepath.Join(work, ".agentic-toolkit", "manifest.yaml"), body)
	writeLockfile(t, filepath.Join(work, ".agentic-toolkit", "lock.yaml"), url, "main", sha)
	return work, cache, url, sha
}

// allCategoriesKit copies the every-category fixture to a directory of its
// own and returns the path of its default stack, a stack whose filesystem is
// rooted at the copy's Toolkit namespace.
func allCategoriesKit(t *testing.T) string {
	t.Helper()
	kit := filepath.Join(t.TempDir(), "kit")
	if err := copyTree("testdata/allcategories", kit); err != nil {
		t.Fatalf("copy fixture: %v", err)
	}
	return filepath.Join(kit, ".agentic-toolkit", "catalog", "stacks", "default.yaml")
}

// skillKit writes a toolkit checkout holding one stack that lists the skill
// name with the given description, and returns the stack's path.
func skillKit(t *testing.T, name, description string) string {
	t.Helper()
	kit := t.TempDir()
	writeFile(t, filepath.Join(kit, ".agentic-toolkit", "catalog", "skills", name, "SKILL.md"),
		"---\ndescription: "+description+"\n---\n\n"+description+" body.\n")
	stackPath := filepath.Join(kit, ".agentic-toolkit", "catalog", "stacks", "try.yaml")
	writeFile(t, stackPath, "skills:\n  - "+name+"\n")
	return stackPath
}

// diffTrees names every path the two snapshots disagree on.
func diffTrees(before, after map[string]string) []string {
	var out []string
	for p, b := range before {
		a, ok := after[p]
		switch {
		case !ok:
			out = append(out, "removed "+p)
		case a != b:
			out = append(out, "changed "+p)
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			out = append(out, "added "+p)
		}
	}
	return out
}

// The ephemeral stack's content reaches every destination on both platforms,
// the entry manifest and lockfile stay byte-identical, and the next render
// without --with removes all of it: a skill, an agent, a rule, an instruction
// region, a hook, an MCP server and a setting, from both layouts.
func TestRenderWithAddsForOneRenderAndAPlainRenderPrunesIt(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	kit := allCategoriesKit(t)

	if _, _, err := runCLI(t, work, "render", "--cache", cache); err != nil {
		t.Fatalf("plain render: %v", err)
	}
	plain := snapshotTree(t, work)

	if _, _, err := runCLI(t, work, "render", "--cache", cache, "--with", kit); err != nil {
		t.Fatalf("render --with: %v", err)
	}
	withRendered := snapshotTree(t, work)
	for _, rel := range []string{".agentic-toolkit/manifest.yaml", ".agentic-toolkit/lock.yaml"} {
		if withRendered[rel] != plain[rel] {
			t.Errorf("render --with changed %s:\n%s", rel, withRendered[rel])
		}
	}
	for _, c := range []struct{ rel, want string }{
		{".claude/skills/review/SKILL.md", "Authored skill body"},
		{"CLAUDE.md", "Write it the way the neighbours wrote it."},
		{".claude/settings.json", "guard.sh"},
		{".claude/settings.json", "gpt-5-codex"},
		{".mcp.json", "context7-mcp"},
		{".agents/skills/review/SKILL.md", "Authored skill body"},
		{"AGENTS.md", "Write it the way the neighbours wrote it."},
		{".codex/config.toml", "[mcp_servers.ctx]"},
		{".codex/config.toml", "[[hooks.PreToolUse]]"},
		{".codex/config.toml", "gpt-5-codex"},
		{".claude/skills/foo/SKILL.md", "Body of the foo skill"},
	} {
		if got := withRendered[c.rel]; !strings.Contains(got, c.want) {
			t.Errorf("render --with: %s does not carry %q:\n%s", c.rel, c.want, got)
		}
	}

	if _, _, err := runCLI(t, work, "render", "--cache", cache); err != nil {
		t.Fatalf("plain re-render: %v", err)
	}
	// A file the plain render never wrote may stay behind emptied: an adapter
	// clears its managed region or JSON keys rather than deleting the file. It
	// carries nothing of the ephemeral stack either way.
	after := snapshotTree(t, work)
	for _, d := range diffTrees(plain, after) {
		rel, emptied := strings.CutPrefix(d, "added ")
		if body := strings.TrimSpace(after[rel]); !emptied || (body != "" && body != "{}") {
			t.Errorf("a plain re-render left the ephemeral stack behind: %s\n%s", d, after[rel])
		}
	}
	for _, rel := range []string{
		".claude/skills/review/SKILL.md", ".agents/skills/review/SKILL.md",
		".claude/agents/helper/AGENT.md", ".codex/agents/helper.toml",
		".claude/rules/style.md", ".agents/rules/style.md",
	} {
		if _, err := os.Stat(filepath.Join(work, rel)); !os.IsNotExist(err) {
			t.Errorf("%s survived a plain re-render (err=%v)", rel, err)
		}
	}
	for rel, gone := range map[string]string{
		"CLAUDE.md":             "Write it the way the neighbours wrote it.",
		"AGENTS.md":             "Write it the way the neighbours wrote it.",
		".claude/settings.json": "guard.sh",
		".codex/config.toml":    "mcp_servers.ctx",
		".mcp.json":             "context7-mcp",
	} {
		if b, err := os.ReadFile(filepath.Join(work, rel)); err == nil && strings.Contains(string(b), gone) {
			t.Errorf("%s still carries %q after a plain re-render:\n%s", rel, gone, b)
		}
	}
	for _, rel := range []string{".claude/settings.json", ".codex/config.toml"} {
		if b, err := os.ReadFile(filepath.Join(work, rel)); err == nil && strings.Contains(string(b), "gpt-5-codex") {
			t.Errorf("the ephemeral setting survived a plain re-render in %s:\n%s", rel, b)
		}
	}
}

// With two --with naming the same skill, the later one's is rendered.
func TestRenderWithALaterStackBeatsAnEarlierOne(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	first := skillKit(t, "dup", "First dup")
	second := skillKit(t, "dup", "Second dup")

	if _, _, err := runCLI(t, work, "render", "--cache", cache, "--with", first, "--with", second); err != nil {
		t.Fatalf("render --with --with: %v", err)
	}
	if got := readFile(t, filepath.Join(work, ".claude/skills/dup/SKILL.md")); !strings.Contains(got, "Second dup body") {
		t.Errorf("the later --with did not win:\n%s", got)
	}

	if _, _, err := runCLI(t, work, "render", "--cache", cache, "--with", second, "--with", first); err != nil {
		t.Fatalf("render --with --with: %v", err)
	}
	if got := readFile(t, filepath.Join(work, ".claude/skills/dup/SKILL.md")); !strings.Contains(got, "First dup body") {
		t.Errorf("the later --with did not win:\n%s", got)
	}
}

// A --with path resolves against the working directory, and a stack outside
// any Toolkit namespace resolves its paths from its own directory.
func TestRenderWithResolvesARelativePathAgainstTheWorkingDirectory(t *testing.T) {
	work, cache, url, _ := withWorkdir(t)
	writeFile(t, filepath.Join(work, "extra", "base.yaml"),
		"extends:\n  - "+url+"/.agentic-toolkit/catalog/stacks/default.yaml@main\nskills:\n  - ./skills/relonly\n")
	writeFile(t, filepath.Join(work, "extra", "skills", "relonly", "SKILL.md"),
		"---\ndescription: Only the relative extends reaches this.\n---\n\nRelative-only body.\n")
	writeFile(t, filepath.Join(work, "extra", "try.yaml"), "extends:\n  - ./base.yaml\n")

	if _, _, err := runCLI(t, work, "render", "--cache", cache, "--with", "extra/try.yaml"); err != nil {
		t.Fatalf("render --with: %v", err)
	}
	if _, err := os.Stat(filepath.Join(work, ".claude/skills/foo/SKILL.md")); err != nil {
		t.Errorf("foo not rendered: %v", err)
	}
	if got := readFile(t, filepath.Join(work, ".claude/skills/relonly/SKILL.md")); !strings.Contains(got, "Relative-only body.") {
		t.Errorf("the skill reached through the ./ extends was not rendered:\n%s", got)
	}
}

// A ref the entry manifest already composes resolves through the lockfile, so
// the ephemeral stack gets the locked commit and not the branch's head.
func TestRenderWithUsesTheLockedCommitOfARefTheManifestComposes(t *testing.T) {
	work, cache, url, _ := withWorkdir(t)

	clone := filepath.Join(t.TempDir(), "clone")
	runGitOK(t, "", "clone", "--quiet", url, clone)
	writeFile(t, filepath.Join(clone, ".agentic-toolkit/catalog/skills/foo/SKILL.md"),
		"---\ndescription: Moved on.\n---\n\nA body nobody locked.\n")
	runGitOK(t, clone, "-c", "user.email=t@t", "-c", "user.name=t", "-c", "commit.gpgsign=false",
		"commit", "--quiet", "-am", "move on")
	runGitOK(t, clone, "push", "--quiet", "origin", "HEAD:main")

	try := filepath.Join(t.TempDir(), "try.yaml")
	writeFile(t, try, "extends:\n  - "+url+"/.agentic-toolkit/catalog/stacks/default.yaml@main\n")

	if _, _, err := runCLI(t, work, "render", "--cache", cache, "--with", try); err != nil {
		t.Fatalf("render --with: %v", err)
	}
	got := readFile(t, filepath.Join(work, ".claude/skills/foo/SKILL.md"))
	if !strings.Contains(got, "Body of the foo skill") || strings.Contains(got, "nobody locked") {
		t.Errorf("the ephemeral stack did not use the locked commit:\n%s", got)
	}
}

// A ref only the ephemeral stack reaches is pinned by no lockfile, so the
// render fails naming it and writes nothing.
func TestRenderWithAnUnpinnedRefFails(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	other, _ := fixtureRepoFromDir(t, "testdata/allcategories")
	try := filepath.Join(t.TempDir(), "try.yaml")
	writeFile(t, try, "extends:\n  - "+other+"/.agentic-toolkit/catalog/stacks/default.yaml@main\n")
	before := snapshotTree(t, work)

	_, _, err := runCLI(t, work, "render", "--cache", cache, "--with", try)
	if err == nil {
		t.Fatal("render --with an unpinned ref succeeded")
	}
	if !strings.Contains(err.Error(), other) {
		t.Errorf("the failure does not name the unpinned ref %s: %v", other, err)
	}
	if diff := diffTrees(before, snapshotTree(t, work)); len(diff) != 0 {
		t.Errorf("a failed render --with wrote: %v", diff)
	}
}

// --with is refused, as a usage error, in user scope, beside --source or
// --stack, and when two name the same file. The refusal comes before any file
// is read: the working directory holds no manifest.
func TestRenderWithRefusesCombinationsItCannotHonour(t *testing.T) {
	work := t.TempDir()
	source := t.TempDir()
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"user scope": {[]string{"--with", "try.yaml", "--scope", "user"}, "--scope user"},
		"source":     {[]string{"--with", "try.yaml", "--source", source}, "--source"},
		"stack":      {[]string{"--with", "try.yaml", "--stack", "default"}, "--stack"},
		"duplicate":  {[]string{"--with", "try.yaml", "--with", "./sub/../try.yaml"}, "names the same file"},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := runCLI(t, work, append([]string{"render"}, tc.args...)...)
			if code := exitCodeOf(t, err); code != 2 {
				t.Errorf("exit %d, want 2: %v", code, err)
			}
			if !strings.Contains(err.Error(), "--with") {
				t.Errorf("the refusal does not name --with: %v", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("the refusal does not say %q: %v", tc.want, err)
			}
		})
	}
}

// A missing file and an entry manifest each fail the render naming the path
// as given.
func TestRenderWithFailsOnAFileThatIsNotAStack(t *testing.T) {
	work, cache, url, _ := withWorkdir(t)
	elsewhere := filepath.Join(t.TempDir(), "consumer.yaml")
	writeFile(t, elsewhere, "stacks:\n  - "+url+"/.agentic-toolkit/catalog/stacks/default.yaml@main\n")

	for name, path := range map[string]string{
		"missing":                   "nope/try.yaml",
		"the entry manifest":        ".agentic-toolkit/manifest.yaml",
		"an entry manifest by body": elsewhere,
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := runCLI(t, work, "render", "--cache", cache, "--with", path)
			if err == nil {
				t.Fatal("render succeeded")
			}
			if !strings.Contains(err.Error(), path) {
				t.Errorf("the failure does not name %s: %v", path, err)
			}
			if name != "missing" && !strings.Contains(err.Error(), "entry manifest") {
				t.Errorf("the failure does not say the file is an entry manifest: %v", err)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(work, ".claude")); !os.IsNotExist(err) {
		t.Errorf("a failed render --with wrote .claude/ (err=%v)", err)
	}
}

// --dry-run with --with writes nothing.
func TestRenderWithDryRunWritesNothing(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	kit := allCategoriesKit(t)
	before := snapshotTree(t, work)

	stdout, _, err := runCLI(t, work, "render", "--cache", cache, "--dry-run", "--with", kit)
	if err != nil {
		t.Fatalf("render --dry-run --with: %v", err)
	}
	if !strings.Contains(stdout, "would write") || !strings.Contains(stdout, "review") {
		t.Errorf("dry run does not report the ephemeral stack's content: %q", stdout)
	}
	if after := snapshotTree(t, work); !reflect.DeepEqual(before, after) {
		t.Errorf("--dry-run wrote: %v", diffTrees(before, after))
	}
}

// --with beside --config resolves the --with path against the working
// directory, not the manifest's directory.
func TestRenderWithBesideConfigResolvesAgainstTheWorkingDirectory(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	kit := skillKit(t, "extra", "Extra skill")
	rel, err := filepath.Rel(work, kit)
	if err != nil {
		t.Fatal(err)
	}

	if _, _, err := runCLI(t, work, "render", "--cache", cache,
		"--config", filepath.Join(work, ".agentic-toolkit", "manifest.yaml"), "--with", rel); err != nil {
		t.Fatalf("render --config --with: %v", err)
	}
	if _, err := os.Stat(filepath.Join(work, ".claude/skills/extra/SKILL.md")); err != nil {
		t.Errorf("the --with skill was not rendered: %v", err)
	}
}

// mcpOnlyKit writes a toolkit checkout holding one stack that adds a single
// MCP server and no file agtk tracks, and returns the stack's path.
func mcpOnlyKit(t *testing.T) string {
	t.Helper()
	kit := t.TempDir()
	writeFile(t, filepath.Join(kit, ".agentic-toolkit", "catalog", "mcp", "extra.yaml"),
		"description: Extra server.\ntransport: stdio\ncommand: echo\nargs:\n  - extra\n")
	stackPath := filepath.Join(kit, ".agentic-toolkit", "catalog", "stacks", "try.yaml")
	writeFile(t, stackPath, "mcp:\n  - extra\n")
	return stackPath
}

// A live ephemeral stack that changes no tracked file still makes status
// exit 1 and name it, and a plain render clears the marker.
func TestStatusReportsALiveEphemeralStackUntilAPlainRender(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	kit := mcpOnlyKit(t)

	if _, _, err := runCLI(t, work, "render", "--cache", cache); err != nil {
		t.Fatalf("plain render: %v", err)
	}
	if _, _, err := runCLI(t, work, "status", "--cache", cache); err != nil {
		t.Fatalf("status before --with: %v", err)
	}
	if _, _, err := runCLI(t, work, "render", "--cache", cache, "--with", kit); err != nil {
		t.Fatalf("render --with: %v", err)
	}
	stdout, _, err := runCLI(t, work, "status", "--cache", cache)
	if err == nil {
		t.Fatalf("status exited 0 with an ephemeral stack live: %q", stdout)
	}
	if !strings.Contains(stdout, "ephemeral stack live: "+kit) || !strings.Contains(stdout, "agtk render") {
		t.Errorf("status does not name the live stack and the way out: %q", stdout)
	}

	jsonOut, _, err := runCLI(t, work, "status", "--cache", cache, "--json")
	if err == nil {
		t.Errorf("status --json exited 0 with an ephemeral stack live")
	}
	var parsed struct {
		Version int
		Clean   bool
		Drift   struct{ Render []string }
	}
	if jerr := json.Unmarshal([]byte(jsonOut), &parsed); jerr != nil {
		t.Fatalf("parse --json: %v\n%s", jerr, jsonOut)
	}
	if parsed.Clean || len(parsed.Drift.Render) != 1 || !strings.Contains(parsed.Drift.Render[0], "ephemeral stack live") {
		t.Errorf("--json does not carry the line: %+v", parsed)
	}

	if _, _, err := runCLI(t, work, "render", "--cache", cache); err != nil {
		t.Fatalf("plain render: %v", err)
	}
	if stdout, _, err := runCLI(t, work, "status", "--cache", cache); err != nil {
		t.Errorf("status after a plain render: %v\n%s", err, stdout)
	}
}

// --dry-run never writes the marker.
func TestRenderWithDryRunLeavesNoEphemeralMarker(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	kit := mcpOnlyKit(t)

	if _, _, err := runCLI(t, work, "render", "--cache", cache); err != nil {
		t.Fatalf("plain render: %v", err)
	}
	if _, _, err := runCLI(t, work, "render", "--cache", cache, "--dry-run", "--with", kit); err != nil {
		t.Fatalf("render --dry-run --with: %v", err)
	}
	if stdout, _, err := runCLI(t, work, "status", "--cache", cache); err != nil {
		t.Errorf("status after a dry run: %v\n%s", err, stdout)
	}
}

// A --with path that is not a regular file is refused without being opened,
// so a FIFO with no writer cannot hang the command.
func TestRenderWithRefusesANonRegularFileWithoutOpeningIt(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	fifo := filepath.Join(t.TempDir(), "pipe.yaml")
	if out, err := exec.Command("mkfifo", fifo).CombinedOutput(); err != nil {
		t.Skipf("mkfifo unavailable: %v: %s", err, out)
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := runCLI(t, work, "render", "--cache", cache, "--with", fifo)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("render --with a FIFO succeeded")
		}
		if !strings.Contains(err.Error(), fifo) || !strings.Contains(err.Error(), "not a regular file") {
			t.Errorf("error does not name the path and the refusal: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("render --with a FIFO blocked")
	}
}
