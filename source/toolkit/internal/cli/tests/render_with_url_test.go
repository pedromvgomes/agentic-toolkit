package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// skillRepo creates a bare repository whose default stack lists one skill
// carrying body, and returns its URL and head commit. The stack holds
// nothing that runs code.
func skillRepo(t *testing.T, name, body string) (url, sha string) {
	t.Helper()
	src := t.TempDir()
	writeSkillStack(t, src, "default", name, body)
	return fixtureRepoFromDir(t, src)
}

// writeSkillStack writes into the checkout at root a stack named stack that
// lists one skill, name, carrying body.
func writeSkillStack(t *testing.T, root, stack, name, body string) {
	t.Helper()
	writeFile(t, filepath.Join(root, ".agentic-toolkit/catalog/skills", name, "SKILL.md"),
		"---\ndescription: A skill.\n---\n\n"+body+"\n")
	writeFile(t, filepath.Join(root, ".agentic-toolkit/catalog/stacks", stack+".yaml"), "skills:\n  - "+name+"\n")
}

// pushToBare commits the files, a path to its content, on top of the bare
// repository's main branch, pushes them to branch, and returns the new
// commit. A branch other than main is created from the new commit.
func pushToBare(t *testing.T, url string, files map[string]string, branch string) string {
	t.Helper()
	clone := filepath.Join(t.TempDir(), "clone")
	runGitOK(t, "", "clone", "--quiet", url, clone)
	for rel, body := range files {
		writeFile(t, filepath.Join(clone, rel), body)
	}
	runGitOK(t, clone, "add", ".")
	runGitOK(t, clone, "-c", "user.email=t@t", "-c", "user.name=t", "-c", "commit.gpgsign=false",
		"commit", "--quiet", "-m", "move on")
	runGitOK(t, clone, "push", "--quiet", "origin", "HEAD:refs/heads/"+branch)
	return strings.TrimSpace(runGitOut(t, clone, "rev-parse", "HEAD"))
}

// entryFiles returns the entry manifest and lockfile of work.
func entryFiles(t *testing.T, work string) (manifest, lock string) {
	t.Helper()
	return readFile(t, filepath.Join(work, ".agentic-toolkit/manifest.yaml")),
		readFile(t, filepath.Join(work, ".agentic-toolkit/lock.yaml"))
}

// requireEntryUnchanged fails when the entry manifest or lockfile of work
// differs from what entryFiles returned before.
func requireEntryUnchanged(t *testing.T, work, manifest, lock string) {
	t.Helper()
	m, l := entryFiles(t, work)
	if m != manifest {
		t.Errorf("the entry manifest changed:\n%s", m)
	}
	if l != lock {
		t.Errorf("the lockfile changed:\n%s", l)
	}
}

// A URL stack resolves live on every run: the commit is printed, and a push
// between two runs is rendered by the second.
func TestRenderWithAURLPicksUpALaterPush(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	url, first := skillRepo(t, "fresh", "First body.")
	arg := url + "#default.yaml@main"
	manifest, lock := entryFiles(t, work)

	_, stderr, err := runCLI(t, work, "render", "--cache", cache, "--with", arg)
	if err != nil {
		t.Fatalf("first run: %v\n%s", err, stderr)
	}
	if !strings.Contains(stderr, url+"@main live at "+first) {
		t.Errorf("the first run does not print its commit %s:\n%s", first, stderr)
	}
	if got := readFile(t, filepath.Join(work, ".claude/skills/fresh/SKILL.md")); !strings.Contains(got, "First body.") {
		t.Errorf("the first run did not render the skill:\n%s", got)
	}

	second := pushToBare(t, url, map[string]string{
		".agentic-toolkit/catalog/skills/fresh/SKILL.md": "---\ndescription: A skill.\n---\n\nSecond body.\n",
	}, "main")
	_, stderr, err = runCLI(t, work, "render", "--cache", cache, "--with", arg)
	if err != nil {
		t.Fatalf("second run: %v\n%s", err, stderr)
	}
	if !strings.Contains(stderr, url+"@main live at "+second) || strings.Contains(stderr, first) {
		t.Errorf("the second run does not print the new commit %s:\n%s", second, stderr)
	}
	if got := readFile(t, filepath.Join(work, ".claude/skills/fresh/SKILL.md")); !strings.Contains(got, "Second body.") {
		t.Errorf("the second run did not pick up the push:\n%s", got)
	}
	requireEntryUnchanged(t, work, manifest, lock)
}

// A ref the manifest composes keeps its locked commit while a --with URL at
// the same repository and ref resolves to the branch's head.
func TestRenderWithAURLResolvesLiveWhereAComposedRefStaysLocked(t *testing.T) {
	work, cache, url, sha := withWorkdir(t)
	head := pushToBare(t, url, map[string]string{
		".agentic-toolkit/catalog/skills/foo/SKILL.md":   "---\ndescription: Moved on.\n---\n\nA body nobody locked.\n",
		".agentic-toolkit/catalog/skills/fresh/SKILL.md": "---\ndescription: A skill.\n---\n\nFresh body.\n",
		".agentic-toolkit/catalog/stacks/fresh.yaml":     "skills:\n  - fresh\n",
	}, "main")
	manifest, lock := entryFiles(t, work)

	_, stderr, err := runCLI(t, work, "render", "--cache", cache, "--with", url+"#fresh.yaml@main")
	if err != nil {
		t.Fatalf("render --with: %v\n%s", err, stderr)
	}
	if !strings.Contains(stderr, url+"@main live at "+head) || strings.Contains(stderr, sha) {
		t.Errorf("the render does not print the head %s and only it:\n%s", head, stderr)
	}
	if got := readFile(t, filepath.Join(work, ".claude/skills/fresh/SKILL.md")); !strings.Contains(got, "Fresh body.") {
		t.Errorf("the live stack was not rendered:\n%s", got)
	}
	if got := readFile(t, filepath.Join(work, ".claude/skills/foo/SKILL.md")); !strings.Contains(got, "Body of the foo skill") {
		t.Errorf("the composed ref left its locked commit:\n%s", got)
	}
	requireEntryUnchanged(t, work, manifest, lock)
}

// A URL stack that runs code is confirmed at a terminal: a yes writes, and
// anything else exits 1 with the tree untouched.
func TestRenderWithAURLAsksBeforeWritingLiveCode(t *testing.T) {
	for name, tc := range map[string]struct {
		answer string
		code   int
	}{
		"y":     {"y\n", 0},
		"n":     {"n\n", 1},
		"empty": {"\n", 1},
		"maybe": {"maybe\n", 1},
		"eof":   {"", 1},
	} {
		t.Run(name, func(t *testing.T) {
			work, cache, _, _ := withWorkdir(t)
			url, _ := fixtureRepoFromDir(t, "testdata/allcategories")
			before := snapshotTree(t, work)

			code, _, stderr := runRenderAtTerminal(t, work, tc.answer,
				"render", "--cache", cache, "--with", url+"#default.yaml@main")
			if code != tc.code {
				t.Fatalf("exit %d, want %d:\n%s", code, tc.code, stderr)
			}
			list, ask := strings.Index(stderr, "hooks/guard"), strings.Index(stderr, "Proceed? [y/N]")
			if list < 0 || ask < list {
				t.Errorf("the question does not follow the list on stderr:\n%s", stderr)
			}
			diff := diffTrees(before, snapshotTree(t, work))
			if (len(diff) != 0) != (tc.code == 0) {
				t.Errorf("answer %q: changes = %v", tc.answer, diff)
			}
			if tc.code != 0 {
				manifest, lock := before[".agentic-toolkit/manifest.yaml"], before[".agentic-toolkit/lock.yaml"]
				requireEntryUnchanged(t, work, manifest, lock)
			}
		})
	}
}

// Without a terminal and without --yes, a URL stack that runs code exits 1
// and leaves the tree byte-identical; --yes then proceeds.
func TestRenderWithAURLThatRunsCodeNeedsYesWithoutATerminal(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	url, _ := fixtureRepoFromDir(t, "testdata/allcategories")
	arg := url + "#default.yaml@main"
	before := snapshotTree(t, work)

	_, stderr, err := runCLI(t, work, "render", "--cache", cache, "--with", arg)
	if code := exitCodeOf(t, err); code != 1 {
		t.Fatalf("exit %d, want 1: %v", code, err)
	}
	if !strings.Contains(stderr, "hooks/guard") || strings.Contains(stderr, "Proceed?") {
		t.Errorf("the refusal does not list the hook, or asks:\n%s", stderr)
	}
	if diff := diffTrees(before, snapshotTree(t, work)); len(diff) != 0 {
		t.Errorf("a refused render wrote: %v", diff)
	}

	if _, stderr, err := runCLI(t, work, "render", "--cache", cache, "--with", arg, "--yes"); err != nil {
		t.Fatalf("--yes: %v\n%s", err, stderr)
	}
	if got := readFile(t, filepath.Join(work, ".claude/settings.json")); !strings.Contains(got, "guard.sh") {
		t.Errorf("--yes did not render the hook:\n%s", got)
	}
	requireEntryUnchanged(t, work, before[".agentic-toolkit/manifest.yaml"], before[".agentic-toolkit/lock.yaml"])
}

// A URL that cannot be fetched writes nothing, at a terminal too.
func TestRenderWithAnUnreachableURLAtATerminalWritesNothing(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	before := snapshotTree(t, work)
	missing := "file://" + filepath.Join(t.TempDir(), "absent.git") + "#default.yaml"

	code, _, stderr := runRenderAtTerminal(t, work, "y\n", "render", "--cache", cache, "--with", missing)
	if code == 0 {
		t.Fatalf("render --with an unreachable URL succeeded:\n%s", stderr)
	}
	if strings.Contains(stderr, "Proceed?") {
		t.Errorf("an unreachable URL reached the prompt:\n%s", stderr)
	}
	if diff := diffTrees(before, snapshotTree(t, work)); len(diff) != 0 {
		t.Errorf("a failed render --with wrote: %v", diff)
	}
}

// --dry-run fetches, lists the live code with its commit and writes nothing,
// at a terminal or without one, and never asks.
func TestRenderWithAURLDryRunListsAndWritesNothing(t *testing.T) {
	url, sha := fixtureRepoFromDir(t, "testdata/allcategories")
	arg := url + "#default.yaml@main"
	for name, atTerminal := range map[string]bool{"no terminal": false, "terminal": true} {
		t.Run(name, func(t *testing.T) {
			work, cache, _, _ := withWorkdir(t)
			before := snapshotTree(t, work)
			args := []string{"render", "--cache", cache, "--dry-run", "--with", arg}

			var stderr string
			if atTerminal {
				code, _, errOut := runRenderAtTerminal(t, work, "", args...)
				if code != 0 {
					t.Fatalf("exit %d:\n%s", code, errOut)
				}
				stderr = errOut
			} else {
				var err error
				if _, stderr, err = runCLI(t, work, args...); err != nil {
					t.Fatalf("dry run: %v\n%s", err, stderr)
				}
			}
			if !strings.Contains(stderr, "hooks/guard") || !strings.Contains(stderr, sha) || strings.Contains(stderr, "Proceed?") {
				t.Errorf("the dry run does not list the hook with its commit, or asks:\n%s", stderr)
			}
			if diff := diffTrees(before, snapshotTree(t, work)); len(diff) != 0 {
				t.Errorf("--dry-run wrote: %v", diff)
			}
		})
	}
}

// A local file's executable content is listed and rendered without a
// prompt, with no terminal and no --yes.
func TestRenderWithALocalPathListsItsCodeWithoutAsking(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	kit := allCategoriesKit(t)

	_, stderr, err := runCLI(t, work, "render", "--cache", cache, "--with", kit)
	if err != nil {
		t.Fatalf("render --with: %v\n%s", err, stderr)
	}
	if !strings.Contains(stderr, "hooks/guard") || strings.Contains(stderr, "Proceed?") {
		t.Errorf("the hook is not listed, or the render asked:\n%s", stderr)
	}
	if got := readFile(t, filepath.Join(work, ".claude/settings.json")); !strings.Contains(got, "guard.sh") {
		t.Errorf("the hook was not rendered:\n%s", got)
	}
}

// A URL stack with nothing that runs code renders at no terminal, without
// --yes and without asking.
func TestRenderWithAURLWithoutCodeRendersWithoutAsking(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	url, sha := skillRepo(t, "fresh", "Plain body.")

	_, stderr, err := runCLI(t, work, "render", "--cache", cache, "--with", url+"#default.yaml@main")
	if err != nil {
		t.Fatalf("render --with: %v\n%s", err, stderr)
	}
	if !strings.Contains(stderr, "live at "+sha) || strings.Contains(stderr, "Proceed?") || strings.Contains(stderr, "run code") {
		t.Errorf("unexpected report for content that runs no code:\n%s", stderr)
	}
}

// readIfExists returns the content of rel under work, empty when the file is
// absent: a render may delete a file it emptied.
func readIfExists(work, rel string) string {
	b, err := os.ReadFile(filepath.Join(work, rel))
	if err != nil {
		return ""
	}
	return string(b)
}

// A URL stack's hook, MCP server, setting and instruction are all removed
// from every file that carried them by the next plain render.
func TestRenderWithAURLIsFullyPrunedByAPlainRender(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	url, _ := fixtureRepoFromDir(t, "testdata/allcategories")
	manifest, lock := entryFiles(t, work)

	if _, _, err := runCLI(t, work, "render", "--cache", cache); err != nil {
		t.Fatalf("plain render: %v", err)
	}
	if _, stderr, err := runCLI(t, work, "render", "--cache", cache, "--with", url+"#default.yaml@main", "--yes"); err != nil {
		t.Fatalf("render --with: %v\n%s", err, stderr)
	}
	traces := map[string]string{
		".claude/settings.json": "guard.sh",
		".mcp.json":             "context7-mcp",
		".codex/config.toml":    "mcp_servers.ctx",
		"CLAUDE.md":             "Write it the way the neighbours wrote it.",
		"AGENTS.md":             "Write it the way the neighbours wrote it.",
	}
	for rel, want := range traces {
		if got := readFile(t, filepath.Join(work, rel)); !strings.Contains(got, want) {
			t.Fatalf("%s does not carry %q after render --with:\n%s", rel, want, got)
		}
	}
	for _, rel := range []string{".claude/settings.json", ".codex/config.toml"} {
		if got := readFile(t, filepath.Join(work, rel)); !strings.Contains(got, "gpt-5-codex") {
			t.Fatalf("%s does not carry the fragment's setting:\n%s", rel, got)
		}
	}

	if _, _, err := runCLI(t, work, "render", "--cache", cache); err != nil {
		t.Fatalf("plain re-render: %v", err)
	}
	for rel, gone := range traces {
		if got := readIfExists(work, rel); strings.Contains(got, gone) {
			t.Errorf("%s still carries %q after a plain render:\n%s", rel, gone, got)
		}
	}
	for _, rel := range []string{".claude/settings.json", ".codex/config.toml"} {
		if got := readIfExists(work, rel); strings.Contains(got, "gpt-5-codex") {
			t.Errorf("%s still carries the fragment's setting:\n%s", rel, got)
		}
	}
	requireEntryUnchanged(t, work, manifest, lock)
}

// A local --with file whose extends URL names a ref the lockfile does not pin
// brings that repository's hook in live, so the render asks.
func TestRenderWithALocalFileExtendingAnUnpinnedURLAsks(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	try, _, _ := unpinnedHookStack(t)
	before := snapshotTree(t, work)

	code, _, stderr := runRenderAtTerminal(t, work, "n\n", "render", "--cache", cache, "--with", try)
	if code != 1 || !strings.Contains(stderr, "Proceed? [y/N]") {
		t.Fatalf("exit %d, want 1 after a question:\n%s", code, stderr)
	}
	if diff := diffTrees(before, snapshotTree(t, work)); len(diff) != 0 {
		t.Errorf("a refused render wrote: %v", diff)
	}
}

// Several --with render together: a path and a URL, and one stack at two
// refs, the later naming the skill the earlier also does.
func TestRenderWithSeveralStacksMixesPathsAndURLs(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	url, _ := skillRepo(t, "shared", "Main body.")
	pushToBare(t, url, map[string]string{
		".agentic-toolkit/catalog/skills/shared/SKILL.md": "---\ndescription: A skill.\n---\n\nAlt body.\n",
	}, "alt")
	local := skillKit(t, "local-skill", "A local skill")
	manifest, lock := entryFiles(t, work)

	_, stderr, err := runCLI(t, work, "render", "--cache", cache,
		"--with", local, "--with", url+"#default.yaml@main", "--with", url+"#default.yaml@alt")
	if err != nil {
		t.Fatalf("render --with ×3: %v\n%s", err, stderr)
	}
	if _, err := os.Stat(filepath.Join(work, ".claude/skills/local-skill/SKILL.md")); err != nil {
		t.Errorf("the local stack was not rendered: %v", err)
	}
	if got := readFile(t, filepath.Join(work, ".claude/skills/shared/SKILL.md")); !strings.Contains(got, "Alt body.") {
		t.Errorf("the later ref does not win:\n%s", got)
	}
	for _, ref := range []string{"@main live at", "@alt live at"} {
		if !strings.Contains(stderr, ref) {
			t.Errorf("the render does not name %q:\n%s", ref, stderr)
		}
	}
	requireEntryUnchanged(t, work, manifest, lock)
}

// status after a URL render reports drift and exits non-zero until a plain
// render clears it.
func TestStatusReportsAURLRenderUntilAPlainRender(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	url, _ := skillRepo(t, "fresh", "Plain body.")
	arg := url + "#default.yaml@main"

	if _, _, err := runCLI(t, work, "render", "--cache", cache); err != nil {
		t.Fatalf("plain render: %v", err)
	}
	if _, _, err := runCLI(t, work, "render", "--cache", cache, "--with", arg); err != nil {
		t.Fatalf("render --with: %v", err)
	}
	stdout, _, err := runCLI(t, work, "status", "--cache", cache)
	if err == nil || exitCodeOf(t, err) == 0 {
		t.Fatalf("status exited 0 with a URL stack live: %q", stdout)
	}
	if !strings.Contains(stdout, "ephemeral stack live: "+arg) {
		t.Errorf("status does not name the stack as given:\n%s", stdout)
	}
	if _, _, err := runCLI(t, work, "render", "--cache", cache); err != nil {
		t.Fatalf("plain render: %v", err)
	}
	if stdout, _, err := runCLI(t, work, "status", "--cache", cache); err != nil {
		t.Errorf("status after a plain render: %v\n%s", err, stdout)
	}
}
