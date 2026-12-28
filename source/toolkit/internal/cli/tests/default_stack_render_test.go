package tests

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
)

// The default stack is the thing consumers actually get, and every part of it
// is prose that no other test reads. A definition can be well-formed, listed,
// and still never reach a consumer — `wrap-session` dispatched to an agent the
// stack did not list, and was broken in every consumer for as long as nobody
// rendered it.
//
// So this renders the real definitions/ and stacks/default.yaml into a
// throwaway consumer and asserts what arrives.
func TestTheDefaultStackRendersEveryThingItLists(t *testing.T) {
	apply := renderDefaultStack(t)

	for _, tc := range []struct {
		path string
		want string
	}{
		{".claude/agents/memory-explorer/AGENT.md", "memory-explorer"},
		// Listed only after it was found dispatched-to and unrendered.
		{".claude/agents/wrap-session-reviewer/AGENT.md", "wrap-session-reviewer"},
		{".claude/commands/memory-curate.md", "agtk memory curate"},
		{".claude/commands/memory-seed.md", "memory-explorer"},
		{"CLAUDE.md", "Rendered output is regenerated"},
		{".claude/skills/wrap-session/SKILL.md", "wrap-session-reviewer"},
		{".claude/skills/issue-diagrams/SKILL.md", "render unconfirmed"},
		{".claude/settings.json", "agtk memory candidates"},
		{"CLAUDE.md", "## The repository's own documents"},
		{".claude/skills/write-threat-model/SKILL.md", "name: write-threat-model"},
		{".claude/skills/write-threat-model/references/threat-model-template.md", "## Accepted risks"},
		{".claude/skills/write-threat-model/references/security-policy-template.md", "## Reporting a vulnerability"},
		{".claude/skills/write-architecture/SKILL.md", "name: write-architecture"},
		{".claude/skills/write-design/SKILL.md", "name: write-design"},
	} {
		body, err := os.ReadFile(filepath.Join(apply, tc.path))
		if err != nil {
			t.Errorf("%s did not reach the consumer: %v", tc.path, err)
			continue
		}
		if !strings.Contains(string(body), tc.want) {
			t.Errorf("%s arrived without %q", tc.path, tc.want)
		}
	}
}

// A planning command reads only the SKILL.md of a skill it invokes, so the
// parse check has to arrive whole in that one file: the exact pins, the hash
// every transitive package is held to, the script, and the rule that a diagram
// nobody could check is dropped rather than posted. A check that floated any
// version would run whatever npm served that day, so the pin is what keeps
// hostile code out. The parse also runs under an emptied environment, which
// withholds credentials held in environment variables but not files the user
// can read. A diagram can carry an issue's text, so the heredoc that writes it
// closes on a delimiter generated for it after the text is final: a fixed word
// lets a line of the diagram end the heredoc and run the rest as shell. A
// mermaid block quoted inside another fence is never treated as a diagram. An
// issue or pull request title goes through a file the same way, since a title
// quoted on a command line expands `$(...)` in a call that holds the token.
func TestTheIssueDiagramsSkillCarriesItsParseCheckInItsBody(t *testing.T) {
	apply := renderDefaultStack(t)

	body, err := os.ReadFile(filepath.Join(apply, ".claude/skills/issue-diagrams/SKILL.md"))
	if err != nil {
		t.Fatalf("issue-diagrams did not reach the consumer: %v", err)
	}
	skill := strings.Join(strings.Fields(string(body)), " ")
	for _, want := range []string{
		"```mermaid",
		`"dependencies":{"jsdom":"31.2.0","mermaid":"12.4.1"}`,
		"--package-lock-only --ignore-scripts --no-audit --no-fund --before=2026-12-11T03:00:00Z",
		`const want = "710be3a194cbc58c14ee6e0bf2932033055b34e6cfef226e34a4b398148090f3";`,
		`&& node pin.mjs package-lock.json \ && npm ci --no-audit --no-fund --ignore-scripts \ && touch pinned)`,
		"npm runs from inside `$dir`, never with `--prefix`",
		"`$dir/pinned` exists in it, reuse it",
		`rm -rf "$dir"`,
		`env -i PATH="$PATH" node "$dir/check.mjs"`,
		"credentials held in environment variables (`GH_TOKEN`, `GITHUB_TOKEN` and similar); files the user can read, including `gh`'s stored login, stay readable to the process",
		"the empty environment is defence in depth",
		`import { JSDOM } from "jsdom";`,
		"await mermaid.parse(",
		"error at line ${line}",
		"Never post a diagram unchecked.",
		"is no proof that GitHub renders it",
		"render unconfirmed",
		"fixed or dropped, never left broken",
		`printf 'MMD_%s\n' "$(od -An -N12 -tx1 /dev/urandom | tr -d ' \n')"`,
		"Check that no line of the text equals it; if one does, generate another.",
		`cat > "$dir/diagram.mmd" <<'MMD_<hex>' <the diagram, without its fences> MMD_<hex>`,
		"Never reuse a delimiter, never generate one before the text is final, and never use a fixed word.",
		"is quoted material, not a diagram of the body: it is never extracted, copied into the body or parse-checked.",
		"An issue or pull request title is never written on a command line, in double or single quotes:",
		"Write it to a temporary file under its own fresh delimiter generated for that title, by the same steps as a body, and pass it as `--title \"$(cat \"$title\")\"`",
		`title="$(mktemp)" cat > "$title" <<'MMD_<hex>' <the one-line title> MMD_<hex>`,
	} {
		if !strings.Contains(skill, want) {
			t.Errorf("issue-diagrams lacks %q", want)
		}
	}
	if strings.Contains(skill, `cat > "$dir/diagram.mmd" <<'EOF'`) {
		t.Error("issue-diagrams writes a diagram under the fixed EOF delimiter, which a line of the diagram can end")
	}

	// An npm config that enables legacy or strict peer-dependency handling
	// changes what the resolve step locks, so both are set off in the resolve
	// command, before the pin is checked against it.
	resolve, _, _ := strings.Cut(skill, `&& node pin.mjs`)
	_, resolve, _ = strings.Cut(resolve, "--before=")
	for _, flag := range []string{"--legacy-peer-deps=false", "--strict-peer-deps=false"} {
		if !strings.Contains(resolve, flag) {
			t.Errorf("issue-diagrams resolve command lacks %q ahead of the pin check", flag)
		}
	}
}

// Claude Code reads a slash command's tool allowlist from `allowed-tools`.
// Under any other key the restriction is not rejected, it is ignored — so the
// command runs with the session's whole tool set, and the render looks fine.
func TestACommandsToolAllowlistArrivesUnderTheKeyClaudeReads(t *testing.T) {
	apply := renderDefaultStack(t)

	body, err := os.ReadFile(filepath.Join(apply, ".claude/commands/memory-curate.md"))
	if err != nil {
		t.Fatalf("memory-curate did not reach the consumer: %v", err)
	}
	if !strings.Contains(string(body), "allowed-tools:") {
		t.Errorf("the tool allowlist did not render under `allowed-tools`:\n%s", body)
	}
	if strings.Contains(string(body), "\ntools:") {
		t.Errorf("the tool allowlist rendered under `tools`, which Claude Code ignores:\n%s", body)
	}
}

// A skill that dispatches to a subagent needs that subagent rendered beside it.
// The pairing is invisible from either file alone, which is how it went missing.
func TestASkillsSubagentIsRenderedAlongsideIt(t *testing.T) {
	apply := renderDefaultStack(t)

	skill, err := os.ReadFile(filepath.Join(apply, ".claude/skills/wrap-session/SKILL.md"))
	if err != nil {
		t.Fatalf("wrap-session did not reach the consumer: %v", err)
	}
	if !strings.Contains(string(skill), "wrap-session-reviewer") {
		t.Skip("wrap-session no longer dispatches to a subagent")
	}
	if _, err := os.Stat(filepath.Join(apply, ".claude/agents/wrap-session-reviewer/AGENT.md")); err != nil {
		t.Errorf("wrap-session dispatches to wrap-session-reviewer, which never rendered: %v", err)
	}
}

// Both hooks have to arrive under the event they declare: an adapter that
// silently skipped an event would leave the store's digest and its backlog
// report absent with nothing failing.
func TestTheMemoryHooksReachTheConsumerUnderTheirEvents(t *testing.T) {
	apply := renderDefaultStack(t)

	settings, err := os.ReadFile(filepath.Join(apply, ".claude/settings.json"))
	if err != nil {
		t.Fatalf("settings did not reach the consumer: %v", err)
	}
	for _, event := range []string{"SessionStart", "SessionEnd"} {
		if !strings.Contains(string(settings), event) {
			t.Errorf("settings.json carries no %s hook:\n%s", event, settings)
		}
	}
	if !strings.Contains(string(settings), "agtk memory candidates") {
		t.Error("the session-end hook did not reach settings.json")
	}
}

// A hook that only lands under the wrong event never fires, and a settings
// merge that dropped its matcher would let the guarded command through.
func TestTheNoAuthoringFootersHookReachesPreToolUse(t *testing.T) {
	apply := renderDefaultStack(t)

	settings, err := os.ReadFile(filepath.Join(apply, ".claude/settings.json"))
	if err != nil {
		t.Fatalf("settings did not reach the consumer: %v", err)
	}
	if !strings.Contains(string(settings), "PreToolUse") {
		t.Fatalf("settings.json carries no PreToolUse hook:\n%s", settings)
	}
	if !strings.Contains(string(settings), "\"Bash\"") {
		t.Errorf("settings.json's PreToolUse hook carries no Bash matcher:\n%s", settings)
	}
	if !strings.Contains(string(settings), "agtk guard footers") {
		t.Error("settings.json's PreToolUse hook does not invoke `agtk guard footers`")
	}
}

// Work reaches a session through the backlog: an item agtk backlog verify
// answers trusted, carried out by implement-backlog-item. A skill or a
// session-start hook that also offered work from local files would be a second
// way in, deciding what a session runs from text the backlog's trust check
// never read.
func TestTheDefaultStackOffersWorkOnlyThroughTheBacklog(t *testing.T) {
	apply := renderDefaultStack(t)

	for _, skill := range []string{"write-handoff", "implement-handoff"} {
		if _, err := os.Stat(filepath.Join(apply, ".claude/skills", skill)); err == nil {
			t.Errorf("the default stack renders the %s skill", skill)
		} else if !os.IsNotExist(err) {
			t.Errorf("stat %s: %v", skill, err)
		}
	}

	body, err := os.ReadFile(filepath.Join(apply, ".claude/settings.json"))
	if err != nil {
		t.Fatalf("settings did not reach the consumer: %v", err)
	}
	var settings struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(body, &settings); err != nil {
		t.Fatalf("settings.json does not parse: %v", err)
	}
	starts := settings.Hooks["SessionStart"]
	if len(starts) == 0 {
		t.Fatalf("settings.json carries no SessionStart hook, so this check reads nothing:\n%s", body)
	}
	for _, block := range starts {
		for _, hook := range block.Hooks {
			if strings.Contains(hook.Command, "agtk handoff") {
				t.Errorf("a session-start hook offers work through `agtk handoff`:\n%s", hook.Command)
			}
		}
	}
}

// The instruction is what tells a session why the hook exists and what to do
// when it refuses a command; without it in CLAUDE.md the refusal is unexplained.
func TestTheNoAuthoringFootersInstructionReachesClaudeMD(t *testing.T) {
	apply := renderDefaultStack(t)

	body, err := os.ReadFile(filepath.Join(apply, "CLAUDE.md"))
	if err != nil {
		t.Fatalf("CLAUDE.md did not reach the consumer: %v", err)
	}
	if !strings.Contains(string(body), "no authoring footer") {
		t.Errorf("CLAUDE.md does not carry the no-authoring-footers instruction:\n%s", body)
	}
}

// A skill's companion files sit beside SKILL.md on disk, and an adapter that
// only copies the entrypoint would leave a skill's reference material missing
// with nothing failing until a session tries to read it.
func TestASkillsCompanionFileIsRenderedAlongsideIt(t *testing.T) {
	apply := renderDefaultStack(t)

	if _, err := os.Stat(filepath.Join(apply, ".claude/skills/using-agentic-toolkit/SKILL.md")); err != nil {
		t.Fatalf("using-agentic-toolkit did not reach the consumer: %v", err)
	}
	if _, err := os.Stat(filepath.Join(apply, ".claude/skills/using-agentic-toolkit/REFERENCE.md")); err != nil {
		t.Errorf("using-agentic-toolkit's REFERENCE.md, a companion file, never rendered: %v", err)
	}
}

// The instruction is what tells a session the default policy and where to
// read it off a repo; without it in CLAUDE.md a session has no way to know
// whether to commit or ignore what it renders.
func TestTheRenderedOutputStaysOutOfGitInstructionReachesClaudeMD(t *testing.T) {
	apply := renderDefaultStack(t)

	body, err := os.ReadFile(filepath.Join(apply, "CLAUDE.md"))
	if err != nil {
		t.Fatalf("CLAUDE.md did not reach the consumer: %v", err)
	}
	if !strings.Contains(string(body), "Rendered output is regenerated") {
		t.Errorf("CLAUDE.md does not carry the rendered-output-stays-out-of-git instruction:\n%s", body)
	}
}

// A pre-approved permission for a command no agent can run is dead config, and
// one the agent needs but nobody approved is a prompt on every delegation.
// Both are only visible once the settings are actually rendered.
func TestPreApprovedPermissionsNameCommandsThatExist(t *testing.T) {
	apply := renderDefaultStack(t)

	settings, err := os.ReadFile(filepath.Join(apply, ".claude/settings.json"))
	if err != nil {
		t.Fatalf("settings did not reach the consumer: %v", err)
	}
	for _, allowed := range []string{
		"agtk memory stats",
		"agtk memory show",
		"agtk memory search",
		"agtk memory candidates",
	} {
		if !strings.Contains(string(settings), allowed) {
			t.Errorf("settings.json pre-approves no %q", allowed)
		}
	}

	// The store-path grants come from the claude adapter rather than from the
	// settings definition, built from the entry manifest's memory.root or,
	// unset, from memory.DefaultRoot. This pins the unset case, which is what
	// every consumer that never configured memory renders. A grant naming a
	// root agtk does not use is a prompt on every delegation, and the render
	// is the only place the two can be compared.
	for _, allowed := range []string{
		"Read(**/.agentic-toolkit/memory/INDEX.md)",
		"Edit(**/.agentic-toolkit/memory/candidates/**)",
	} {
		if !strings.Contains(string(settings), allowed) {
			t.Errorf("settings.json pre-approves no %q, so the explorer prompts for the default store:\n%s", allowed, settings)
		}
	}

	// Curation spends money and rewrites notes/, so it stays a prompt the user
	// answers deliberately rather than a grant they never saw.
	if strings.Contains(string(settings), "agtk memory curate") {
		t.Error("settings.json pre-approves `agtk memory curate`, which must stay a deliberate prompt")
	}
}

// renderDefaultStack renders the repo's own catalog and its default stack
// into a throwaway consumer, and returns that consumer's directory.
//
// The stack's one remote entry is dropped: it would put a network fetch on the
// path of a test whose subject is entirely local, and the definitions under
// test are the ones in this repo.
func renderDefaultStack(t *testing.T) string {
	t.Helper()
	return renderStack(t, "default")
}

// renderStack renders the repo's own catalog and the named stack into a
// throwaway consumer, and returns that consumer's directory.
//
// The whole catalog is copied, stacks included, so a stack reached through `extends:`
// resolves the same way it does for a consumer.
func renderStack(t *testing.T, name string) string {
	t.Helper()

	source := localCatalog(t, t.TempDir())
	apply := t.TempDir()
	cache := t.TempDir()
	_, stderr, err := runCLI(t, apply, "--source", source, "--stack", name, "sync", "--cache", cache)
	if err != nil {
		t.Fatalf("sync --source: %v\nstderr:\n%s", err, stderr)
	}
	return apply
}

// renderStackOnCodex renders the named catalog stack for Codex alone, which
// takes an entry manifest to name the platform.
func renderStackOnCodex(t *testing.T, name string) (apply, stdout string) {
	t.Helper()

	apply = localCatalog(t, t.TempDir())
	writeFile(t, filepath.Join(apply, ".agentic-toolkit", "manifest.yaml"),
		"stacks:\n  - ./.agentic-toolkit/catalog/stacks/"+name+".yaml\nplatforms:\n  - codex\n")
	stdout, stderr, err := runCLI(t, apply, "sync", "--cache", t.TempDir())
	if err != nil {
		t.Fatalf("sync: %v\nstderr:\n%s", err, stderr)
	}
	return apply, stdout
}

// localCatalog copies the catalog into source without the entries that would
// reach the network, and returns source.
func localCatalog(t *testing.T, source string) string {
	t.Helper()

	repo := repoRoot(t)
	catalog := filepath.Join(".agentic-toolkit", "catalog")
	if err := copyTree(filepath.Join(repo, catalog), filepath.Join(source, catalog)); err != nil {
		t.Fatalf("copy %s: %v", catalog, err)
	}
	// Every stack file is stripped, not only the named one, so a stack that
	// extends others renders without reaching the network.
	stackFiles, err := filepath.Glob(filepath.Join(source, catalog, "stacks", "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range stackFiles {
		dropRemoteEntries(t, f)
	}

	return source
}

// dropRemoteEntries removes the stack's URL-bearing entries in place.
func dropRemoteEntries(t *testing.T, stack string) {
	t.Helper()

	raw, err := os.ReadFile(stack)
	if err != nil {
		t.Fatalf("read stack: %v", err)
	}
	var kept []string
	// A dropped list item takes its continuation lines with it: an entry in
	// mapping form spans several lines, all indented under its dash.
	skipBelow := -1
	for _, line := range strings.Split(string(raw), "\n") {
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if skipBelow >= 0 {
			if strings.TrimSpace(line) != "" && indent > skipBelow {
				continue
			}
			skipBelow = -1
		}
		if strings.Contains(line, "://") || strings.Contains(line, ".git/") {
			if strings.HasPrefix(strings.TrimSpace(line), "- ") {
				skipBelow = indent
			}
			continue
		}
		kept = append(kept, line)
	}
	if err := os.WriteFile(stack, []byte(strings.Join(kept, "\n")), 0o644); err != nil {
		t.Fatalf("write stack: %v", err)
	}
}

// repoRoot walks up from the test's own directory to the repo root, which it
// recognises by .git — a directory in a clone and a file in a worktree.
//
// Callers join both catalog paths (.agentic-toolkit/catalog/) and source paths
// (source/toolkit/internal/...) onto what this returns, so it has to be the
// repo root and not the module root: go.mod lives under source/toolkit, and
// keying on it resolves source/toolkit/source/toolkit/internal.
func repoRoot(t *testing.T) string {
	t.Helper()

	dir, err := filepath.Abs(".")
	if err != nil {
		t.Fatalf("abs: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no .git above the test directory")
		}
		dir = parent
	}
}

// memory-seed dispatches memory-explorer and hands off to memory-curate. Both
// pairings are invisible from the command's own file, which is exactly the
// shape that left wrap-session dispatching to an unrendered agent.
func TestMemorySeedsDispatchTargetsAreRenderedAlongsideIt(t *testing.T) {
	apply := renderDefaultStack(t)

	seed, err := os.ReadFile(filepath.Join(apply, ".claude/commands/memory-seed.md"))
	if err != nil {
		t.Fatalf("memory-seed did not reach the consumer: %v", err)
	}
	if !strings.Contains(string(seed), "memory-explorer") {
		t.Fatalf("memory-seed does not dispatch the explorer:\n%s", seed)
	}
	if _, err := os.Stat(filepath.Join(apply, ".claude/agents/memory-explorer/AGENT.md")); err != nil {
		t.Errorf("memory-seed dispatches memory-explorer, which never rendered: %v", err)
	}
	if !strings.Contains(string(seed), "memory-curate") {
		t.Error("memory-seed does not hand off to the curator, so a seeded backlog is never promoted")
	}
	if _, err := os.Stat(filepath.Join(apply, ".claude/commands/memory-curate.md")); err != nil {
		t.Errorf("memory-seed hands off to /memory-curate, which never rendered: %v", err)
	}

	// The seeding pass stages candidates and stops. A command that curated as
	// well would give notes/ a second writer, which is the rule ADR 0003 and
	// the curator's whole design rest on.
	if !strings.Contains(string(seed), "Do not curate") {
		t.Error("memory-seed does not tell the seeding session to leave curation alone")
	}

	// The explorer's own bar selects nothing in a cold sweep: it reads
	// everything fresh, so everything cost it exploration. A seed pass that
	// forgets to replace the bar stages the file locations the store exists
	// not to hold.
	if !strings.Contains(string(seed), "would a competent engineer reading this code get this wrong") {
		t.Errorf("memory-seed does not replace the cost bar for a cold sweep:\n%s", seed)
	}
}

// The comments and git notes include the rules the stack renders into CLAUDE.md,
// and the other three point a reviewer at a document of the repository. Notes are
// read only by a review: rendering the stack succeeds and writes no file for them.
func TestTheDefaultStackListsItsReviewNotesAndRendersNothingForThem(t *testing.T) {
	repo := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(repo, ".agentic-toolkit", "catalog", "stacks", "default.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		ReviewNotes []string `yaml:"review-notes"`
	}
	if err := yaml.Unmarshal(raw, &manifest); err != nil {
		t.Fatalf("default.yaml does not parse: %v", err)
	}
	want := []string{"architecture", "comments", "design", "git", "threat-model"}
	if !slices.Equal(manifest.ReviewNotes, want) {
		t.Errorf("review-notes = %v, want %v", manifest.ReviewNotes, want)
	}
	for _, name := range want {
		if _, err := os.Stat(filepath.Join(repo, ".agentic-toolkit", "catalog", "review-notes", name+".md")); err != nil {
			t.Errorf("review note %s is listed but has no file: %v", name, err)
		}
	}

	apply := renderDefaultStack(t)
	for _, name := range want {
		for _, dir := range []string{".claude", ".agents", ".codex"} {
			if _, err := os.Stat(filepath.Join(apply, dir, "review-notes", name+".md")); err == nil {
				t.Errorf("review note %s rendered under %s", name, dir)
			}
		}
	}
}
