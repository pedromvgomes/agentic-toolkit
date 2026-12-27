package tests

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/cli"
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

// unpinnedHookStack writes a local stack extending a repository the lockfile
// does not pin, whose default stack carries a hook, and returns the stack's
// path and the repository's URL and commit.
func unpinnedHookStack(t *testing.T) (try, url, sha string) {
	t.Helper()
	url, sha = fixtureRepoFromDir(t, "testdata/allcategories")
	try = filepath.Join(t.TempDir(), "try.yaml")
	writeFile(t, try, "extends:\n  - "+url+"/.agentic-toolkit/catalog/stacks/default.yaml@main\n")
	return try, url, sha
}

// runRenderAtTerminal runs args with stdin presented as the terminal a person
// types at, and returns the exit code and what the command wrote.
func runRenderAtTerminal(t *testing.T, workDir, stdin string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var outBuf, errBuf bytes.Buffer
	env := isolatedEnv(t, workDir, strings.NewReader(stdin), &outBuf, &errBuf)
	env.Terminal = func(s spec.Stream) bool { return s == spec.Stdin }
	code = cli.ExecuteApp(cli.Options{Env: env}, args)
	return code, outBuf.String(), errBuf.String()
}

// With --yes, a ref only the ephemeral stack reaches resolves live: the
// render names the commit and the hook it brings, and writes it.
func TestRenderWithYesResolvesAnUnpinnedRefLive(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	try, url, sha := unpinnedHookStack(t)

	_, stderr, err := runCLI(t, work, "render", "--cache", cache, "--with", try, "--yes")
	if err != nil {
		t.Fatalf("render --with --yes: %v\n%s", err, stderr)
	}
	if !strings.Contains(stderr, url+"@main live at "+sha) {
		t.Errorf("the render does not name the live commit %s of %s:\n%s", sha, url, stderr)
	}
	if !strings.Contains(stderr, "hooks/guard") || !strings.Contains(stderr, "at "+sha) {
		t.Errorf("the hook fetched live is not listed with its commit:\n%s", stderr)
	}
	if got := readFile(t, filepath.Join(work, ".claude/settings.json")); !strings.Contains(got, "guard.sh") {
		t.Errorf("the live hook was not rendered:\n%s", got)
	}
}

// Without a terminal and without --yes, a ref only the ephemeral stack
// reaches that brings code fails the render with exit 1 before anything is
// written.
func TestRenderWithAnUnpinnedRefThatRunsCodeFailsWithoutATerminal(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	try, _, _ := unpinnedHookStack(t)
	before := snapshotTree(t, work)

	_, stderr, err := runCLI(t, work, "render", "--cache", cache, "--with", try)
	if code := exitCodeOf(t, err); code != 1 {
		t.Fatalf("exit %d, want 1: %v", code, err)
	}
	if !strings.Contains(err.Error(), "--yes") {
		t.Errorf("the refusal does not name --yes: %v", err)
	}
	if !strings.Contains(stderr, "hooks/guard") {
		t.Errorf("the refusal does not list the hook:\n%s", stderr)
	}
	if diff := diffTrees(before, snapshotTree(t, work)); len(diff) != 0 {
		t.Errorf("a refused render --with wrote: %v", diff)
	}
}

// At a terminal the render asks, on stderr after the list; only a yes
// writes, and any other answer exits 1 with the tree unchanged.
func TestRenderWithAsksAtATerminalBeforeWritingLiveCode(t *testing.T) {
	for name, tc := range map[string]struct {
		answer string
		code   int
	}{
		"y":     {"y\n", 0},
		"YES":   {"YES\n", 0},
		"n":     {"n\n", 1},
		"empty": {"\n", 1},
		"eof":   {"", 1},
	} {
		t.Run(name, func(t *testing.T) {
			work, cache, _, _ := withWorkdir(t)
			try, _, _ := unpinnedHookStack(t)
			before := snapshotTree(t, work)

			code, _, stderr := runRenderAtTerminal(t, work, tc.answer, "render", "--cache", cache, "--with", try)
			if code != tc.code {
				t.Fatalf("exit %d, want %d:\n%s", code, tc.code, stderr)
			}
			list, ask := strings.Index(stderr, "hooks/guard"), strings.Index(stderr, "Proceed? [y/N]")
			if list < 0 || ask < list {
				t.Errorf("the question does not follow the list on stderr:\n%s", stderr)
			}
			wrote := len(diffTrees(before, snapshotTree(t, work))) != 0
			if wrote != (tc.code == 0) {
				t.Errorf("answer %q: wrote = %v", tc.answer, wrote)
			}
		})
	}
}

// --dry-run lists live code with its commit, never asks, needs no terminal,
// and writes nothing.
func TestRenderWithDryRunListsLiveCodeWithoutAsking(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	try, _, sha := unpinnedHookStack(t)
	before := snapshotTree(t, work)

	_, stderr, err := runCLI(t, work, "render", "--cache", cache, "--dry-run", "--with", try)
	if err != nil {
		t.Fatalf("render --dry-run --with: %v", err)
	}
	if !strings.Contains(stderr, "hooks/guard") || !strings.Contains(stderr, sha) || strings.Contains(stderr, "Proceed?") {
		t.Errorf("the dry run does not list the live hook with its commit, or asks:\n%s", stderr)
	}
	if diff := diffTrees(before, snapshotTree(t, work)); len(diff) != 0 {
		t.Errorf("--dry-run wrote: %v", diff)
	}
}

// A stack named by URL is fetched live and rendered once --yes confirms its
// own hook, and status names it as given.
func TestRenderWithAURLFetchesTheStackLive(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	url, sha := fixtureRepoFromDir(t, "testdata/allcategories")
	arg := url + "#default.yaml@main"

	_, _, err := runCLI(t, work, "render", "--cache", cache, "--with", arg)
	if code := exitCodeOf(t, err); code != 1 {
		t.Fatalf("a URL stack with a hook rendered without --yes or a terminal: exit %d", code)
	}
	_, stderr, err := runCLI(t, work, "render", "--cache", cache, "--with", arg, "--yes")
	if err != nil {
		t.Fatalf("render --with URL --yes: %v\n%s", err, stderr)
	}
	if !strings.Contains(stderr, url+"@main live at "+sha) {
		t.Errorf("the render does not print the stack's commit:\n%s", stderr)
	}
	if got := readFile(t, filepath.Join(work, ".claude/skills/review/SKILL.md")); !strings.Contains(got, "Authored skill body") {
		t.Errorf("the URL stack's skill was not rendered:\n%s", got)
	}
	stdout, _, _ := runCLI(t, work, "status", "--cache", cache)
	if !strings.Contains(stdout, "ephemeral stack live: "+arg+" ") {
		t.Errorf("status does not name the stack as given:\n%s", stdout)
	}
}

// A URL stack that cannot be fetched fails the render with nothing written.
func TestRenderWithAnUnreachableURLWritesNothing(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	before := snapshotTree(t, work)
	missing := "file://" + filepath.Join(t.TempDir(), "absent.git") + "#default.yaml"

	if _, _, err := runCLI(t, work, "render", "--cache", cache, "--with", missing, "--yes"); err == nil {
		t.Fatal("render --with an unreachable URL succeeded")
	}
	if diff := diffTrees(before, snapshotTree(t, work)); len(diff) != 0 {
		t.Errorf("a failed render --with wrote: %v", diff)
	}
}

// --with is refused, as a usage error, in user scope, beside --source or
// --stack, when two name the same file or the same stack of a repository at
// the same ref, when a URL carries userinfo, and when a URL names a
// repository and no stack file in it. The refusal comes before any file is
// read: the working directory holds no manifest.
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
		"duplicate URL": {[]string{"--with", "https://example.com/o/r.git#s.yaml@v1", "--with",
			"https://example.com/o/r.git/.agentic-toolkit/catalog/stacks/s.yaml@v1"}, "names the same stack"},
		"userinfo":  {[]string{"--with", "https://tok@example.com/o/r.git#s.yaml"}, "userinfo"},
		"bare repo": {[]string{"--with", "https://example.com/o/r.git@v1"}, "no stack file"},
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

// --yes without --with is a usage error.
func TestRenderRefusesYesWithoutWith(t *testing.T) {
	_, _, err := runCLI(t, t.TempDir(), "render", "--yes")
	if code := exitCodeOf(t, err); code != 2 {
		t.Fatalf("exit %d, want 2: %v", code, err)
	}
	if !strings.Contains(err.Error(), "--with") {
		t.Errorf("the refusal does not name --with: %v", err)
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

// skipWithoutPermissionChecks skips a test that needs a write to fail on a
// file mode: root ignores the mode, and Windows has no such bits.
func skipWithoutPermissionChecks(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("file modes do not refuse writes on windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores file modes")
	}
}

// chmodUntilCleanup sets path's mode and restores restore when the test
// ends, so the temporary directory can still be removed.
func chmodUntilCleanup(t *testing.T, path string, mode, restore os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("chmod %s: %v", path, err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, restore) })
}

// readClaudeSidecar parses the Claude scope root's manifest.
func readClaudeSidecar(t *testing.T, work string) (files map[string]string, ephemeral []string) {
	t.Helper()
	var m struct {
		Files     map[string]string `json:"files"`
		Ephemeral []string          `json:"ephemeral"`
	}
	if err := json.Unmarshal([]byte(readFile(t, filepath.Join(work, ".claude", ".agtk-manifest.json"))), &m); err != nil {
		t.Fatalf("parse sidecar: %v", err)
	}
	return m.Files, m.Ephemeral
}

// A stale ephemeral file a plain render cannot remove stays tracked, so the
// next render retries it and status keeps reporting the stack live.
func TestRenderKeepsTrackingAnEphemeralFileItCannotRemove(t *testing.T) {
	skipWithoutPermissionChecks(t)
	work, cache, _, _ := withWorkdir(t)
	kit := skillKit(t, "extra", "Extra skill")

	if _, _, err := runCLI(t, work, "render", "--cache", cache, "--with", kit); err != nil {
		t.Fatalf("render --with: %v", err)
	}
	skillDir := filepath.Join(work, ".claude", "skills", "extra")
	chmodUntilCleanup(t, skillDir, 0o555, 0o755)

	if _, _, err := runCLI(t, work, "render", "--cache", cache); err == nil {
		t.Fatal("a plain render that could not remove the stale skill succeeded")
	}
	files, ephemeral := readClaudeSidecar(t, work)
	if _, ok := files["skills/extra/SKILL.md"]; !ok {
		t.Errorf("the sidecar dropped the unremoved file: %v", files)
	}
	if len(ephemeral) != 1 || ephemeral[0] != kit {
		t.Errorf("the sidecar dropped the ephemeral marker: %v", ephemeral)
	}
	if stdout, _, err := runCLI(t, work, "status", "--cache", cache); err == nil || !strings.Contains(stdout, "ephemeral stack live: "+kit) {
		t.Errorf("status does not report the stack live (err=%v): %q", err, stdout)
	}

	if err := os.Chmod(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runCLI(t, work, "render", "--cache", cache); err != nil {
		t.Fatalf("plain render once removable: %v", err)
	}
	if _, err := os.Stat(filepath.Join(skillDir, "SKILL.md")); !os.IsNotExist(err) {
		t.Errorf("the retried render left the stale skill (err=%v)", err)
	}
	if stdout, _, err := runCLI(t, work, "status", "--cache", cache); err != nil {
		t.Errorf("status after a clean render: %v\n%s", err, stdout)
	}
}

// A plain render that fails to rewrite .mcp.json leaves the ephemeral
// server in it, so the marker stays and status keeps reporting the stack.
func TestRenderKeepsTheEphemeralMarkerWhenAStepFails(t *testing.T) {
	skipWithoutPermissionChecks(t)
	work, cache, _, _ := withWorkdir(t)
	kit := mcpOnlyKit(t)

	if _, _, err := runCLI(t, work, "render", "--cache", cache, "--with", kit); err != nil {
		t.Fatalf("render --with: %v", err)
	}
	mcp := filepath.Join(work, ".mcp.json")
	chmodUntilCleanup(t, mcp, 0o444, 0o644)

	if _, _, err := runCLI(t, work, "render", "--cache", cache); err == nil {
		t.Fatal("a plain render that could not write .mcp.json succeeded")
	}
	if !strings.Contains(readFile(t, mcp), "extra") {
		t.Fatalf(".mcp.json lost the ephemeral server despite its mode:\n%s", readFile(t, mcp))
	}
	if _, ephemeral := readClaudeSidecar(t, work); len(ephemeral) != 1 || ephemeral[0] != kit {
		t.Errorf("the sidecar dropped the ephemeral marker: %v", ephemeral)
	}
	if stdout, _, err := runCLI(t, work, "status", "--cache", cache); err == nil || !strings.Contains(stdout, "ephemeral stack live: "+kit) {
		t.Errorf("status does not report the stack live (err=%v): %q", err, stdout)
	}
}

// codexOnlyWorkdir stages withWorkdir's consumer opted into the codex
// platform alone.
func codexOnlyWorkdir(t *testing.T) (work, cache string) {
	t.Helper()
	work, cache, url, _ := withWorkdir(t)
	writeFile(t, filepath.Join(work, ".agentic-toolkit", "manifest.yaml"),
		"stacks:\n  - "+url+"/.agentic-toolkit/catalog/stacks/default.yaml@main\nplatforms:\n  - codex\n")
	return work, cache
}

// readCodexSidecar returns the ephemeral stacks the Codex sidecar records.
func readCodexSidecar(t *testing.T, work string) []string {
	t.Helper()
	var m struct {
		Ephemeral []string `json:"ephemeral"`
	}
	if err := json.Unmarshal([]byte(readFile(t, filepath.Join(work, ".agents", ".agtk-manifest.json"))), &m); err != nil {
		t.Fatalf("parse codex sidecar: %v", err)
	}
	return m.Ephemeral
}

// A Codex-only repository whose ephemeral stack reaches only config.toml
// still makes status exit 1 and name it, and a plain render clears it.
func TestStatusReportsALiveEphemeralStackInACodexOnlyRepository(t *testing.T) {
	work, cache := codexOnlyWorkdir(t)
	kit := mcpOnlyKit(t)

	if _, _, err := runCLI(t, work, "render", "--cache", cache); err != nil {
		t.Fatalf("plain render: %v", err)
	}
	if _, _, err := runCLI(t, work, "render", "--cache", cache, "--with", kit); err != nil {
		t.Fatalf("render --with: %v", err)
	}
	if !strings.Contains(readFile(t, filepath.Join(work, ".codex", "config.toml")), "extra") {
		t.Fatalf("config.toml does not carry the ephemeral server")
	}
	if _, err := os.Stat(filepath.Join(work, ".claude")); !os.IsNotExist(err) {
		t.Fatalf("a Codex-only render wrote .claude (err=%v)", err)
	}
	stdout, _, err := runCLI(t, work, "status", "--cache", cache)
	if err == nil {
		t.Fatalf("status exited 0 with an ephemeral stack live: %q", stdout)
	}
	if !strings.Contains(stdout, "ephemeral stack live: "+kit) {
		t.Errorf("status does not name the live stack: %q", stdout)
	}

	if _, _, err := runCLI(t, work, "render", "--cache", cache); err != nil {
		t.Fatalf("plain render: %v", err)
	}
	if got := readCodexSidecar(t, work); len(got) != 0 {
		t.Errorf("a plain render left the marker: %v", got)
	}
	if stdout, _, err := runCLI(t, work, "status", "--cache", cache); err != nil {
		t.Errorf("status after a plain render: %v\n%s", err, stdout)
	}
}

// --dry-run never writes the Codex marker.
func TestRenderWithDryRunLeavesNoCodexEphemeralMarker(t *testing.T) {
	work, cache := codexOnlyWorkdir(t)
	kit := mcpOnlyKit(t)

	if _, _, err := runCLI(t, work, "render", "--cache", cache); err != nil {
		t.Fatalf("plain render: %v", err)
	}
	if _, _, err := runCLI(t, work, "render", "--cache", cache, "--dry-run", "--with", kit); err != nil {
		t.Fatalf("render --dry-run --with: %v", err)
	}
	if got := readCodexSidecar(t, work); len(got) != 0 {
		t.Errorf("a dry run wrote the marker: %v", got)
	}
	if stdout, _, err := runCLI(t, work, "status", "--cache", cache); err != nil {
		t.Errorf("status after a dry run: %v\n%s", err, stdout)
	}
}

// A stack rendered for both platforms is recorded in both sidecars and
// named on one status line.
func TestStatusNamesAStackLiveOnBothPlatformsOnce(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	kit := mcpOnlyKit(t)

	if _, _, err := runCLI(t, work, "render", "--cache", cache, "--with", kit); err != nil {
		t.Fatalf("render --with: %v", err)
	}
	if _, claudeMarker := readClaudeSidecar(t, work); len(claudeMarker) != 1 {
		t.Errorf("claude sidecar marker: %v", claudeMarker)
	}
	if got := readCodexSidecar(t, work); len(got) != 1 || got[0] != kit {
		t.Errorf("codex sidecar marker: %v", got)
	}
	stdout, _, err := runCLI(t, work, "status", "--cache", cache)
	if err == nil {
		t.Fatalf("status exited 0 with an ephemeral stack live: %q", stdout)
	}
	if n := strings.Count(stdout, "ephemeral stack live"); n != 1 || strings.Count(stdout, kit) != 1 {
		t.Errorf("status names the stack %d times, want once: %q", n, stdout)
	}
}

// A plain render whose config.toml step fails leaves the ephemeral server
// in it, so the Codex sidecar keeps the marker and status keeps reporting it.
// The render removes a config.toml holding only agtk's keys, so it is the
// directory's mode that makes the step fail.
func TestCodexRenderKeepsTheEphemeralMarkerWhenAStepFails(t *testing.T) {
	skipWithoutPermissionChecks(t)
	work, cache := codexOnlyWorkdir(t)
	kit := mcpOnlyKit(t)

	if _, _, err := runCLI(t, work, "render", "--cache", cache, "--with", kit); err != nil {
		t.Fatalf("render --with: %v", err)
	}
	cfg := filepath.Join(work, ".codex", "config.toml")
	chmodUntilCleanup(t, filepath.Dir(cfg), 0o555, 0o755)
	chmodUntilCleanup(t, cfg, 0o444, 0o644)

	if _, _, err := runCLI(t, work, "render", "--cache", cache); err == nil {
		t.Fatal("a plain render that could not write config.toml succeeded")
	}
	if !strings.Contains(readFile(t, cfg), "extra") {
		t.Fatalf("config.toml lost the ephemeral server despite its mode:\n%s", readFile(t, cfg))
	}
	if got := readCodexSidecar(t, work); len(got) != 1 || got[0] != kit {
		t.Errorf("the codex sidecar dropped the ephemeral marker: %v", got)
	}
	if stdout, _, err := runCLI(t, work, "status", "--cache", cache); err == nil || !strings.Contains(stdout, "ephemeral stack live: "+kit) {
		t.Errorf("status does not report the stack live (err=%v): %q", err, stdout)
	}
}

// A --with definition narrowed to Claude overrides a shared one on Claude
// only: Codex keeps rendering the shared definition rather than pruning it,
// and a plain render afterwards puts Claude's copy back and removes nothing.
func TestRenderWithAClaudeOnlyOverrideLeavesCodexTheSharedDefinition(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	kit := t.TempDir()
	writeFile(t, filepath.Join(kit, ".agentic-toolkit", "catalog", "skills", "foo", "SKILL.md"),
		"---\ndescription: Claude foo\nplatforms: [claude]\n---\n\nClaude-only foo body.\n")
	stackPath := filepath.Join(kit, ".agentic-toolkit", "catalog", "stacks", "try.yaml")
	writeFile(t, stackPath, "skills:\n  - foo\n")

	if _, _, err := runCLI(t, work, "render", "--cache", cache); err != nil {
		t.Fatalf("plain render: %v", err)
	}
	plain := snapshotTree(t, work)
	for _, rel := range []string{".claude/skills/foo/SKILL.md", ".agents/skills/foo/SKILL.md"} {
		if !strings.Contains(plain[rel], "Body of the foo skill") {
			t.Fatalf("plain render: %s does not carry the shared foo:\n%s", rel, plain[rel])
		}
	}

	if _, _, err := runCLI(t, work, "render", "--cache", cache, "--with", stackPath); err != nil {
		t.Fatalf("render --with: %v", err)
	}
	if got := readFile(t, filepath.Join(work, ".claude/skills/foo/SKILL.md")); !strings.Contains(got, "Claude-only foo body") {
		t.Errorf("Claude did not get the --with foo:\n%s", got)
	}
	if got := readFile(t, filepath.Join(work, ".agents/skills/foo/SKILL.md")); !strings.Contains(got, "Body of the foo skill") {
		t.Errorf("Codex lost the shared foo to a Claude-only override:\n%s", got)
	}

	if _, _, err := runCLI(t, work, "render", "--cache", cache); err != nil {
		t.Fatalf("plain re-render: %v", err)
	}
	after := snapshotTree(t, work)
	for _, d := range diffTrees(plain, after) {
		t.Errorf("a plain re-render after --with differs from the first plain render: %s", d)
	}
}

// A file named like the entry manifest inside a Toolkit namespace is refused
// as one even when its body also parses as a stack: where it sits is what
// makes it the entry manifest of its checkout.
func TestRenderWithRefusesANamespacedManifestWhoseBodyIsAlsoAStack(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	kit := t.TempDir()
	writeFile(t, filepath.Join(kit, ".agentic-toolkit", "catalog", "skills", "dup", "SKILL.md"),
		"---\ndescription: Kit dup\n---\n\nKit dup body.\n")
	manifest := filepath.Join(kit, ".agentic-toolkit", "manifest.yaml")
	writeFile(t, manifest, "skills:\n  - dup\n")

	_, _, err := runCLI(t, work, "render", "--cache", cache, "--with", manifest)
	if err == nil {
		t.Fatal("render succeeded")
	}
	if !strings.Contains(err.Error(), "entry manifest") || !strings.Contains(err.Error(), manifest) {
		t.Errorf("the failure does not name %s as an entry manifest: %v", manifest, err)
	}
	if _, err := os.Stat(filepath.Join(work, ".claude", "skills", "dup")); !os.IsNotExist(err) {
		t.Errorf("the refused file's skill was rendered (err=%v)", err)
	}
}

// A stack file sitting directly in a Toolkit namespace, under any name but
// the entry manifest's, renders as a stack.
func TestRenderWithAcceptsAStackSittingDirectlyInANamespace(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	kit := t.TempDir()
	writeFile(t, filepath.Join(kit, ".agentic-toolkit", "catalog", "skills", "dup", "SKILL.md"),
		"---\ndescription: Kit dup\n---\n\nKit dup body.\n")
	try := filepath.Join(kit, ".agentic-toolkit", "try.yaml")
	writeFile(t, try, "skills:\n  - dup\n")

	if _, _, err := runCLI(t, work, "render", "--cache", cache, "--with", try); err != nil {
		t.Fatalf("render --with: %v", err)
	}
	if got := readFile(t, filepath.Join(work, ".claude", "skills", "dup", "SKILL.md")); !strings.Contains(got, "Kit dup body.") {
		t.Errorf("the namespaced stack's skill was not rendered:\n%s", got)
	}
}

// A directory given to --with fails the render naming the path as given.
func TestRenderWithRefusesADirectory(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	dir := t.TempDir()

	_, _, err := runCLI(t, work, "render", "--cache", cache, "--with", dir)
	if err == nil {
		t.Fatal("render succeeded")
	}
	if !strings.Contains(err.Error(), dir) || !strings.Contains(err.Error(), "is a directory") {
		t.Errorf("the failure does not name %s as a directory: %v", dir, err)
	}
}

// Status cannot say which ephemeral stacks are live when the Codex sidecar
// is unreadable, and reports that as drift rather than as clean.
func TestStatusReportsAnUnreadableCodexSidecar(t *testing.T) {
	work, cache := codexOnlyWorkdir(t)
	if _, _, err := runCLI(t, work, "render", "--cache", cache); err != nil {
		t.Fatalf("plain render: %v", err)
	}
	writeFile(t, filepath.Join(work, ".agents", ".agtk-manifest.json"), "{not json")

	stdout, _, err := runCLI(t, work, "status", "--cache", cache)
	if err == nil {
		t.Fatalf("status exited 0 over an unreadable sidecar: %q", stdout)
	}
	if !strings.Contains(stdout, "parse manifest") {
		t.Errorf("status does not report the unreadable sidecar: %q", stdout)
	}
}

// A platform taken out of `platforms:` is not rendered, so an ephemeral
// stack stays live there whatever later renders do, and status says so until
// the platform is put back and rendered.
func TestStatusReportsAnEphemeralStackLeftOnADroppedPlatform(t *testing.T) {
	for dropped, kept := range map[string]string{"codex": "claude", "claude": "codex"} {
		t.Run(dropped, func(t *testing.T) {
			work, cache, url, _ := withWorkdir(t)
			kit := mcpOnlyKit(t)
			manifest := filepath.Join(work, ".agentic-toolkit", "manifest.yaml")
			both := readFile(t, manifest)

			if _, _, err := runCLI(t, work, "render", "--cache", cache, "--with", kit); err != nil {
				t.Fatalf("render --with: %v", err)
			}
			writeFile(t, manifest, "stacks:\n  - "+url+"/.agentic-toolkit/catalog/stacks/default.yaml@main\nplatforms:\n  - "+kept+"\n")
			if _, _, err := runCLI(t, work, "render", "--cache", cache); err != nil {
				t.Fatalf("plain render: %v", err)
			}

			stdout, _, err := runCLI(t, work, "status", "--cache", cache)
			if err == nil {
				t.Fatalf("status exited 0 with the stack live on %s: %q", dropped, stdout)
			}
			want := "ephemeral stack live on " + dropped + ": " + kit + " — stays until an `agtk render` that includes " + dropped
			if !strings.Contains(stdout, want) || strings.Contains(stdout, "ephemeral stack live: ") {
				t.Errorf("status = %q, want the one line %q", stdout, want)
			}

			writeFile(t, manifest, both)
			if _, _, err := runCLI(t, work, "render", "--cache", cache); err != nil {
				t.Fatalf("render with the platform back: %v", err)
			}
			if stdout, _, err := runCLI(t, work, "status", "--cache", cache); err != nil {
				t.Errorf("status after rendering both: %v\n%s", err, stdout)
			}
		})
	}
}

// A status of --stack alone reads no `platforms:`, so it names the stack
// live on Codex and what removes it without a word about the field.
func TestStatusOfAStackAloneDoesNotBlameThePlatformsField(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	kit := mcpOnlyKit(t)
	source, err := filepath.Abs("testdata/primary")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := runCLI(t, work, "render", "--cache", cache, "--with", kit); err != nil {
		t.Fatalf("render --with: %v", err)
	}

	stdout, _, err := runCLI(t, work, "--source", source, "--stack", "default", "status", "--cache", cache)
	if err == nil {
		t.Fatalf("status exited 0 with an ephemeral stack live: %q", stdout)
	}
	if !strings.Contains(stdout, "ephemeral stack live on codex: "+kit+" — stays until an `agtk render` that includes codex") || strings.Contains(stdout, "platforms:") {
		t.Errorf("status = %q, want the Codex stack named and no mention of platforms:", stdout)
	}
}

// A dropped platform's sidecar that does not parse hides whether a stack is
// live there, so status reports it rather than answering ok.
func TestStatusReportsAnUnreadableSidecarOfADroppedPlatform(t *testing.T) {
	for kept, sidecar := range map[string]string{"claude": ".agents", "codex": ".claude"} {
		t.Run(kept, func(t *testing.T) {
			work, cache, url, _ := withWorkdir(t)
			writeFile(t, filepath.Join(work, ".agentic-toolkit", "manifest.yaml"),
				"stacks:\n  - "+url+"/.agentic-toolkit/catalog/stacks/default.yaml@main\nplatforms:\n  - "+kept+"\n")
			if _, _, err := runCLI(t, work, "render", "--cache", cache); err != nil {
				t.Fatalf("render: %v", err)
			}
			writeFile(t, filepath.Join(work, sidecar, ".agtk-manifest.json"), "{not json")

			stdout, _, err := runCLI(t, work, "status", "--cache", cache)
			if err == nil || !strings.Contains(stdout, "parse manifest") {
				t.Errorf("status over an unreadable sidecar: err=%v, output %q", err, stdout)
			}
		})
	}
}

// A codex-only project never touches .claude, so a link there that leads out of
// the project, to the user's dotfiles say, is no drift.
func TestStatusIgnoresADroppedPlatformsDirectoryOutsideTheProject(t *testing.T) {
	work, cache, url, _ := withWorkdir(t)
	writeFile(t, filepath.Join(work, ".agentic-toolkit", "manifest.yaml"),
		"stacks:\n  - "+url+"/.agentic-toolkit/catalog/stacks/default.yaml@main\nplatforms:\n  - codex\n")
	if err := os.Symlink(t.TempDir(), filepath.Join(work, ".claude")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runCLI(t, work, "render", "--cache", cache); err != nil {
		t.Fatalf("render: %v", err)
	}
	if stdout, _, err := runCLI(t, work, "status", "--cache", cache); err != nil {
		t.Errorf("status: %v\n%s", err, stdout)
	}
}
