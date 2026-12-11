package tests

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/cli"
)

// memoryProject lays out a minimal consumer repo and returns its root: a
// manifest and the two files the fixture note anchors. The store and the note
// are not created — a caller that wants either writes memoryNote and runs
// `memory index`, so a test can start from a repo that has not adopted memory.
func memoryProject(t *testing.T, manifest string) string {
	t.Helper()
	work := t.TempDir()
	writeFile(t, filepath.Join(work, ".agentic-toolkit", "manifest.yaml"), manifest)
	writeFile(t, filepath.Join(work, "internal/resolver/graph.go"), "package resolver\n")
	writeFile(t, filepath.Join(work, "internal/lockfile/types.go"), "package lockfile\n")
	return work
}

const memoryNote = `---
name: pins-shas
kind: invariant
description: Lock resolution pins commit SHAs, never tags.
anchors:
  - path: internal/resolver/graph.go
  - path: internal/lockfile/*.go
confidence: verified
---

See internal/resolver/graph.go:88.
`

const secondMemoryNote = `---
name: never-read
kind: gotcha
description: A note nobody has reached for.
anchors:
  - path: internal/resolver/graph.go
confidence: verified
---

See internal/resolver/graph.go:12.
`

// TestMemoryIndexScaffoldsStore: `index` on a repo with no store creates
// the layout, including the gitignore that keeps hit telemetry out of
// commits and the placeholder that keeps candidates/ alive through a clone.
func TestMemoryIndexScaffoldsStore(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")

	if _, _, err := runCLI(t, work, "memory", "index"); err != nil {
		t.Fatalf("memory index: %v", err)
	}

	for _, rel := range []string{
		".agentic-toolkit/memory/INDEX.md",
		".agentic-toolkit/memory/notes",
		".agentic-toolkit/memory/candidates/.gitkeep",
		".agentic-toolkit/memory/.gitignore",
	} {
		if _, err := os.Stat(filepath.Join(work, rel)); err != nil {
			t.Errorf("missing %s: %v", rel, err)
		}
	}
	ignore := readFile(t, filepath.Join(work, ".agentic-toolkit/memory/.gitignore"))
	if !strings.Contains(ignore, ".hits.jsonl") {
		t.Errorf(".gitignore does not cover the hits log: %q", ignore)
	}
}

// TestMemoryRootOverride honours `memory.root` from the entry manifest.
func TestMemoryRootOverride(t *testing.T) {
	work := memoryProject(t, "stacks: []\nmemory:\n  root: docs/memory\n")

	if _, _, err := runCLI(t, work, "memory", "index"); err != nil {
		t.Fatalf("memory index: %v", err)
	}

	if _, err := os.Stat(filepath.Join(work, "docs/memory/INDEX.md")); err != nil {
		t.Errorf("store not created at the configured root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(work, ".agentic-toolkit", "memory")); err == nil {
		t.Error("store also created at the default root")
	}
}

// TestMemoryStoreLivesNextToConfig: with --config pointing into a worktree's
// .agentic-toolkit/, the store lands under that worktree's namespace, below
// the project root the manifest names paths from, rather than in the working
// directory — otherwise notes written on a branch would not travel with it.
func TestMemoryStoreLivesNextToConfig(t *testing.T) {
	bare := t.TempDir()
	worktree := memoryProject(t, "stacks: []\n")

	if _, _, err := runCLI(t, bare, "memory", "--config", filepath.Join(worktree, ".agentic-toolkit", "manifest.yaml"), "index"); err != nil {
		t.Fatalf("memory index: %v", err)
	}

	if _, err := os.Stat(filepath.Join(worktree, ".agentic-toolkit/memory/INDEX.md")); err != nil {
		t.Errorf("store not created at the worktree's root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(bare, ".agentic-toolkit")); err == nil {
		t.Error("store created in the working directory instead of the worktree")
	}
}

// TestMemoryLifecycle walks the whole deterministic surface: an unstamped
// note fails lint, `anchor` fixes the anchors, `index` fixes the index,
// then a source edit makes `audit` fail without touching any file.
func TestMemoryLifecycle(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")
	notePath := filepath.Join(work, ".agentic-toolkit/memory/notes/pins-shas.md")
	writeFile(t, notePath, memoryNote)

	stdout, _, err := runCLI(t, work, "memory", "lint")
	if err == nil {
		t.Fatal("lint should fail on an unstamped note")
	}
	if !strings.Contains(stdout, "unstamped") {
		t.Errorf("lint output should name the problem: %q", stdout)
	}

	if _, _, err := runCLI(t, work, "memory", "anchor", "--all"); err != nil {
		t.Fatalf("memory anchor: %v", err)
	}
	if _, _, err := runCLI(t, work, "memory", "index"); err != nil {
		t.Fatalf("memory index: %v", err)
	}
	if stdout, _, err := runCLI(t, work, "memory", "lint"); err != nil {
		t.Fatalf("lint after anchor+index: %v (%s)", err, stdout)
	}
	if stdout, _, err := runCLI(t, work, "memory", "audit"); err != nil {
		t.Fatalf("audit on a clean tree: %v (%s)", err, stdout)
	}

	before := readFile(t, notePath)
	writeFile(t, filepath.Join(work, "internal/resolver/graph.go"), "package resolver // changed\n")

	stdout, _, err = runCLI(t, work, "memory", "audit")
	if err == nil {
		t.Fatal("audit should exit non-zero when a note is stale")
	}
	if !strings.Contains(stdout, "pins-shas") || !strings.Contains(stdout, "graph.go") {
		t.Errorf("audit should name the note and the file: %q", stdout)
	}
	if after := readFile(t, notePath); after != before {
		t.Error("audit rewrote the note")
	}
	if stdout, _, err := runCLI(t, work, "memory", "lint"); err != nil {
		t.Errorf("lint must stay green on a stale store: %v (%s)", err, stdout)
	}
}

// TestMemoryShowRecordsHit: reading through `show` is what feeds the hit
// rate, and --no-hit opts out.
func TestMemoryShowRecordsHit(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/pins-shas.md"), memoryNote)
	if _, _, err := runCLI(t, work, "memory", "anchor", "--all"); err != nil {
		t.Fatalf("memory anchor: %v", err)
	}

	stdout, _, err := runCLI(t, work, "memory", "show", "pins-shas")
	if err != nil {
		t.Fatalf("memory show: %v", err)
	}
	if !strings.Contains(stdout, "graph.go:88") || !strings.Contains(stdout, "stale: no") {
		t.Errorf("show output missing body or freshness: %q", stdout)
	}
	if _, _, err := runCLI(t, work, "memory", "show", "pins-shas", "--no-hit"); err != nil {
		t.Fatalf("memory show --no-hit: %v", err)
	}

	stdout, _, err = runCLI(t, work, "memory", "stats", "--json")
	if err != nil {
		t.Fatalf("memory stats: %v", err)
	}
	var stats struct {
		Hits     int     `json:"hits"`
		NotesHit int     `json:"notes_hit"`
		HitRate  float64 `json:"hit_rate"`
	}
	if err := json.Unmarshal([]byte(stdout), &stats); err != nil {
		t.Fatalf("stats json: %v (%s)", err, stdout)
	}
	if stats.Hits != 1 || stats.NotesHit != 1 || stats.HitRate != 1 {
		t.Errorf("stats = %+v, want exactly the one recorded read", stats)
	}
}

func TestMemoryShowRecordsAHitWithoutWarning(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/pins-shas.md"), memoryNote)
	if _, _, err := runCLI(t, work, "memory", "anchor", "--all"); err != nil {
		t.Fatalf("memory anchor: %v", err)
	}
	_, stderr, err := runCLI(t, work, "memory", "show", "pins-shas")
	if err != nil {
		t.Fatalf("memory show: %v", err)
	}
	if strings.Contains(stderr, "warning") {
		t.Errorf("a hit that was recorded printed a warning: %q", stderr)
	}
}

// TestMemoryShowListsDriftsAfterABlankLine: the stale list is set off from
// the note's body by one blank line, so the last line of the body is never
// read as a drift.
func TestMemoryShowListsDriftsAfterABlankLine(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/pins-shas.md"), memoryNote)
	if _, _, err := runCLI(t, work, "memory", "anchor", "--all"); err != nil {
		t.Fatalf("memory anchor: %v", err)
	}
	writeFile(t, filepath.Join(work, "internal/resolver/graph.go"), "package resolver // changed\n")

	stdout, _, err := runCLI(t, work, "memory", "show", "pins-shas", "--no-hit")
	if err != nil {
		t.Fatalf("memory show: %v", err)
	}
	want := "pins-shas\n---\nkind: invariant   confidence: verified   anchors: 2   stale: yes\n---\n" +
		"See internal/resolver/graph.go:88.\n" +
		"\n" +
		"stale: internal/resolver/graph.go               d356a7b -> d7e3b99\n"
	if stdout != want {
		t.Errorf("memory show =\n%q\nwant\n%q", stdout, want)
	}
}

// TestMemoryShowUnknownNote fails rather than printing nothing.
func TestMemoryShowUnknownNote(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")

	if _, _, err := runCLI(t, work, "memory", "show", "nope"); err == nil {
		t.Fatal("expected an error for an unknown note")
	}
}

// TestMemoryAuditJSON exposes the drift detail an agent re-verifies from.
func TestMemoryAuditJSON(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/pins-shas.md"), memoryNote)
	if _, _, err := runCLI(t, work, "memory", "anchor", "--all"); err != nil {
		t.Fatalf("memory anchor: %v", err)
	}
	writeFile(t, filepath.Join(work, "internal/lockfile/parser.go"), "package lockfile\n")

	stdout, _, err := runCLI(t, work, "memory", "audit", "--json")
	if err == nil {
		t.Fatal("expected non-zero exit for a stale store")
	}
	var out struct {
		Notes int `json:"notes"`
		Stale []struct {
			Name   string `json:"name"`
			Drifts []struct {
				Kind    string `json:"kind"`
				Path    string `json:"path"`
				Pattern string `json:"pattern"`
			} `json:"drifts"`
		} `json:"stale"`
	}
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatalf("audit json: %v (%s)", err, stdout)
	}
	if len(out.Stale) != 1 || len(out.Stale[0].Drifts) != 1 {
		t.Fatalf("want one stale note with one drift, got %+v", out)
	}
	d := out.Stale[0].Drifts[0]
	if d.Kind != "added" || d.Path != "internal/lockfile/parser.go" || d.Pattern != "internal/lockfile/*.go" {
		t.Errorf("drift = %+v, want the new file named against its pattern", d)
	}
}

// TestMemorySourceModeUsesConsumerConfig: in --source mode the store
// belongs to the consumer being applied to. The source tree's `memory:`
// must not decide where another repo commits its notes — the same rule the
// resolver enforces for stacks the manifest composes.
func TestMemorySourceModeUsesConsumerConfig(t *testing.T) {
	consumer := memoryProject(t, "stacks: []\nmemory:\n  root: docs/memory\n")
	source := t.TempDir()
	writeFile(t, filepath.Join(source, ".agentic-toolkit", "manifest.yaml"), "stacks: []\nmemory:\n  root: upstream/notes\n")

	if _, _, err := runCLI(t, consumer, "memory", "--source", source, "index"); err != nil {
		t.Fatalf("memory index: %v", err)
	}

	if _, err := os.Stat(filepath.Join(consumer, "docs/memory/INDEX.md")); err != nil {
		t.Errorf("store not created at the consumer's configured root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(consumer, "upstream/notes")); err == nil {
		t.Error("the source tree's memory.root won; a shared source must not relocate the consumer's notes")
	}
}

// TestMemoryWarnsOnUnreadableNote: a note that fails to parse drops out of
// the index, so index fails the run and names it once, in full — not also as
// a per-note warning during loading, which unreadableNotesErr would only
// repeat.
func TestMemoryWarnsOnUnreadableNote(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/pins-shas.md"), memoryNote)
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/broken.md"), "not a note\n")

	stdout, stderr, err := runCLI(t, work, "memory", "index")
	if err == nil {
		t.Fatal("memory index: want a non-zero exit for an unreadable note, got nil error")
	}
	if !strings.Contains(err.Error(), "broken.md") {
		t.Errorf("index error does not name the unreadable note: %v", err)
	}
	if strings.Contains(stderr, "broken.md") {
		t.Errorf("index warned about the unreadable note before also failing on it in full: %q", stderr)
	}
	if !strings.Contains(stdout, "1 note") {
		t.Errorf("index did not still regenerate the index for the note that did parse: %q", stdout)
	}
}

// TestMemoryAuditFailsOnUnreadableNote: audit reports staleness for the
// notes that did parse, but still fails the run when another note in the
// same store could not be read at all — an unreadable note is not "fresh" —
// and names it once, in full, not also as a per-note warning during loading.
func TestMemoryAuditFailsOnUnreadableNote(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/pins-shas.md"), memoryNote)
	if _, _, err := runCLI(t, work, "memory", "anchor", "--all"); err != nil {
		t.Fatalf("memory anchor: %v", err)
	}
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/broken.md"), "not a note\n")

	stdout, stderr, err := runCLI(t, work, "memory", "audit")
	if err == nil {
		t.Fatal("memory audit: want a non-zero exit for an unreadable note, got nil error")
	}
	if !strings.Contains(err.Error(), "broken.md") {
		t.Errorf("audit error does not name the unreadable note: %v", err)
	}
	if strings.Contains(stderr, "broken.md") {
		t.Errorf("audit warned about the unreadable note before also failing on it in full: %q", stderr)
	}
	if !strings.Contains(stdout, "fresh") {
		t.Errorf("audit did not still report on the note that did parse: %q", stdout)
	}
}

// TestMemoryStatsToleratesUnreadableNote: stats' exit code means "the store
// itself could not be read", a different and stricter contract than one
// note's frontmatter being bad, so it warns and keeps its zero exit.
func TestMemoryStatsToleratesUnreadableNote(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/pins-shas.md"), memoryNote)
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/broken.md"), "not a note\n")

	_, stderr, err := runCLI(t, work, "memory", "stats")
	if err != nil {
		t.Fatalf("memory stats: want a zero exit for one unreadable note, got %v", err)
	}
	if !strings.Contains(stderr, "broken.md") {
		t.Errorf("stats did not warn about the unreadable note: %q", stderr)
	}
}

// TestMemoryLintCleanWithoutStore: a consumer that has not adopted memory
// must not go red in CI.
func TestMemoryLintCleanWithoutStore(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")

	if stdout, _, err := runCLI(t, work, "memory", "lint"); err != nil {
		t.Errorf("lint without a store: %v (%s)", err, stdout)
	}
}

// TestMemoryLintReportsAnUnreadableCandidate: an unquoted colon inside
// `about:` is invalid YAML and the candidate drops out of the backlog, so lint
// fails the run and names the file and the error rather than passing over it.
func TestMemoryLintReportsAnUnreadableCandidate(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/pins-shas.md"), memoryNote)
	if _, _, err := runCLI(t, work, "memory", "anchor", "--all"); err != nil {
		t.Fatalf("memory anchor: %v", err)
	}
	if _, _, err := runCLI(t, work, "memory", "index"); err != nil {
		t.Fatalf("memory index: %v", err)
	}
	if stdout, _, err := runCLI(t, work, "memory", "lint"); err != nil {
		t.Fatalf("memory lint on a clean store: %v (%s)", err, stdout)
	}
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/candidates/20260905-colon.md"),
		"---\nabout: the flag is set: it is ignored\n---\n\nevidence\n")

	stdout, _, err := runCLI(t, work, "memory", "lint")
	if err == nil {
		t.Fatalf("memory lint: want a non-zero exit for an unreadable candidate\n%s", stdout)
	}
	if !strings.Contains(stdout, "20260905-colon.md") || !strings.Contains(stdout, "unreadable candidate") {
		t.Errorf("lint does not name the unreadable candidate:\n%s", stdout)
	}
	if !strings.Contains(stdout, "frontmatter") {
		t.Errorf("lint does not carry the parse error:\n%s", stdout)
	}

	jsonOut, _, err := runCLI(t, work, "memory", "lint", "--json")
	if err == nil {
		t.Fatal("memory lint --json: want a non-zero exit for an unreadable candidate")
	}
	var got struct {
		Issues []struct {
			File    string `json:"file"`
			Message string `json:"message"`
		} `json:"issues"`
	}
	if err := json.Unmarshal([]byte(jsonOut), &got); err != nil {
		t.Fatalf("decode: %v\n%s", err, jsonOut)
	}
	if len(got.Issues) != 1 || !strings.HasSuffix(got.Issues[0].File, "20260905-colon.md") {
		t.Errorf("issues = %+v, want the unreadable candidate", got.Issues)
	}
}

// TestMemoryAnchorContinuesPastFailure: an unstampable note is reported and
// the run continues, so the rest of the store still gets brought up to date.
func TestMemoryAnchorContinuesPastFailure(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/pins-shas.md"), memoryNote)
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/deep.md"),
		strings.NewReplacer(
			"name: pins-shas", "name: deep",
			"  - path: internal/lockfile/*.go", "  - path: internal/**/*.go",
		).Replace(memoryNote))

	_, stderr, err := runCLI(t, work, "memory", "anchor", "--all")
	if err == nil {
		t.Fatal("expected a non-zero exit when a note cannot be stamped")
	}
	if !strings.Contains(stderr, "deep") {
		t.Errorf("stderr should name the failing note: %q", stderr)
	}

	// The healthy note, sorted after the failing one, was still stamped.
	if got := readFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/pins-shas.md")); !strings.Contains(got, "blob:") {
		t.Error("a failing note prevented the rest of the store from being stamped")
	}
}

func TestMemoryAnchorJSONFailsWhenANoteCannotBeStamped(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/pins-shas.md"), memoryNote)
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/deep.md"),
		strings.NewReplacer(
			"name: pins-shas", "name: deep",
			"  - path: internal/lockfile/*.go", "  - path: internal/**/*.go",
		).Replace(memoryNote))

	stdout, _, err := runCLI(t, work, "memory", "anchor", "--all", "--json")
	if err == nil {
		t.Fatalf("memory anchor --json exited zero with a note it could not stamp: %s", stdout)
	}
	if !strings.Contains(stdout, "pins-shas") {
		t.Errorf("the JSON report does not name the note that was stamped: %s", stdout)
	}
}

// TestMemoryToleratesBrokenManifest: all these commands want from the
// manifest is `memory.root`, and they are advertised as hook- and CI-safe.
// An unrelated `stacks:` problem must not turn the memory hook red.
func TestMemoryToleratesBrokenManifest(t *testing.T) {
	work := memoryProject(t, "stacks:\n  - \"!!! not a ref !!!\"\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/pins-shas.md"), memoryNote)

	if _, _, err := runCLI(t, work, "memory", "anchor", "--all"); err != nil {
		t.Fatalf("anchor with a broken manifest: %v", err)
	}
	if _, _, err := runCLI(t, work, "memory", "index"); err != nil {
		t.Fatalf("index with a broken manifest: %v", err)
	}
	stdout, stderr, err := runCLI(t, work, "memory", "lint")
	if err != nil {
		t.Fatalf("lint with a broken manifest: %v (%s)", err, stdout)
	}
	if !strings.Contains(stderr, "memory.root") {
		t.Errorf("the narrowed read should be announced: %q", stderr)
	}
}

// TestMemoryAuditReportsUnevaluableAnchor: an anchor that cannot be
// evaluated is its own drift kind, and its reason travels in `detail` —
// `was`/`now` stay blob-shaped for consumers.
func TestMemoryAuditReportsUnevaluableAnchor(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/deep.md"),
		strings.NewReplacer(
			"name: pins-shas", "name: deep",
			"  - path: internal/lockfile/*.go", "  - path: internal/**/*.go",
		).Replace(memoryNote))

	stdout, _, err := runCLI(t, work, "memory", "audit", "--json")
	if err == nil {
		t.Fatal("expected a non-zero exit")
	}
	var out struct {
		Stale []struct {
			Drifts []struct {
				Kind   string `json:"kind"`
				Was    string `json:"was"`
				Now    string `json:"now"`
				Detail string `json:"detail"`
			} `json:"drifts"`
		} `json:"stale"`
	}
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatalf("audit json: %v (%s)", err, stdout)
	}
	if len(out.Stale) != 1 || len(out.Stale[0].Drifts) == 0 {
		t.Fatalf("want one stale note with drift, got %+v", out)
	}
	d := out.Stale[0].Drifts[0]
	if d.Kind != "invalid" || !strings.Contains(d.Detail, "`**` is not supported") {
		t.Errorf("drift = %+v, want an invalid drift explaining the pattern", d)
	}
	if d.Was != "" || d.Now != "" {
		t.Errorf("was/now should stay blob-shaped, got was=%q now=%q", d.Was, d.Now)
	}
}

// TestMemoryRejectsEscapingRoot: a store outside the repo is neither
// committed nor branch-scoped, which is the whole point of the design.
func TestMemoryRejectsEscapingRoot(t *testing.T) {
	for name, root := range map[string]string{
		"absolute": "/tmp/agtk-escape-demo",
		"climbing": "../escaped",
	} {
		t.Run(name, func(t *testing.T) {
			work := memoryProject(t, "stacks: []\nmemory:\n  root: "+root+"\n")

			if _, _, err := runCLI(t, work, "memory", "index"); err == nil {
				t.Fatalf("scaffolded a store at %q", root)
			}
		})
	}
}

// TestMemoryLintCatchesMisconfiguredRoot: a typo in memory.root must fail,
// not report a clean store that nobody is looking at.
func TestMemoryLintCatchesMisconfiguredRoot(t *testing.T) {
	work := memoryProject(t, "stacks: []\nmemory:\n  root: docs/memry\n")
	writeFile(t, filepath.Join(work, "docs/memory/notes/pins-shas.md"), memoryNote)

	stdout, _, err := runCLI(t, work, "memory", "lint")
	if err == nil {
		t.Fatalf("lint passed for a configured root that does not exist: %s", stdout)
	}
	if !strings.Contains(stdout, "configured memory root") {
		t.Errorf("lint output should point at memory.root: %q", stdout)
	}
}

// TestMemoryShowScaffoldsGitignore: reading from a hand-created store must
// not leave the hits log exposed to `git add -A`.
func TestMemoryShowScaffoldsGitignore(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/pins-shas.md"), memoryNote)

	if _, _, err := runCLI(t, work, "memory", "show", "pins-shas"); err != nil {
		t.Fatalf("memory show: %v", err)
	}

	ignore := readFile(t, filepath.Join(work, ".agentic-toolkit/memory/.gitignore"))
	if !strings.Contains(ignore, ".hits.jsonl") {
		t.Errorf(".gitignore = %q, want it to cover the hits log", ignore)
	}
}

// TestMemoryKeepsConfiguredRootWhenManifestIsBroken: tolerating an
// unrelated manifest error must not silently move the store. Falling back
// to the default root would make lint green over an empty directory while
// the real store drifts — worse than the error being tolerated.
func TestMemoryKeepsConfiguredRootWhenManifestIsBroken(t *testing.T) {
	work := memoryProject(t, "memory:\n  root: docs/memory\nstacks:\n  - \"!!! not a ref !!!\"\n")
	writeFile(t, filepath.Join(work, "docs/memory/notes/pins-shas.md"), memoryNote)

	stdout, _, err := runCLI(t, work, "memory", "lint")
	if err == nil {
		t.Fatalf("lint passed over the wrong store: %s", stdout)
	}
	if !strings.Contains(stdout, "unstamped") {
		t.Errorf("lint should have read the configured store: %q", stdout)
	}
	if _, statErr := os.Stat(filepath.Join(work, ".agents")); statErr == nil {
		t.Error("a second store was created at the default root")
	}
}

// TestMemoryAnchorReportsNothingStampedOnStdout: with every note failing,
// stdout must not read as success — a hook log often shows only stdout.
func TestMemoryAnchorReportsNothingStampedOnStdout(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/deep.md"),
		strings.NewReplacer(
			"name: pins-shas", "name: deep",
			"  - path: internal/lockfile/*.go", "  - path: internal/**/*.go",
		).Replace(memoryNote))

	stdout, _, err := runCLI(t, work, "memory", "anchor", "--all")
	if err == nil {
		t.Fatal("expected a non-zero exit")
	}
	if strings.Contains(stdout, "already current") {
		t.Errorf("stdout claims success after a total failure: %q", stdout)
	}
}

// TestMemoryRefusesOnMalformedManifest: a manifest whose YAML does not
// parse leaves the store's location genuinely unknown. Falling back to the
// default would recreate the bug the narrowed read exists to fix — quietly
// operating on the wrong store.
func TestMemoryRefusesOnMalformedManifest(t *testing.T) {
	work := memoryProject(t, "memory:\n  root: docs/memory\nstacks: [a, b\n")
	writeFile(t, filepath.Join(work, "docs/memory/notes/pins-shas.md"), memoryNote)

	if _, _, err := runCLI(t, work, "memory", "lint"); err == nil {
		t.Fatal("lint passed with an unparseable manifest")
	}
	if _, _, err := runCLI(t, work, "memory", "index"); err == nil {
		t.Fatal("index ran with an unparseable manifest")
	}
	if _, statErr := os.Stat(filepath.Join(work, ".agents")); statErr == nil {
		t.Error("a second store was created at the default root")
	}
}

// TestMemoryAnchorOnEmptyStore: a store with no notes yet is healthy, and
// must not report like a failed run.
func TestMemoryAnchorOnEmptyStore(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")
	if _, _, err := runCLI(t, work, "memory", "index"); err != nil {
		t.Fatalf("memory index: %v", err)
	}

	stdout, _, err := runCLI(t, work, "memory", "anchor", "--all")
	if err != nil {
		t.Fatalf("anchor on an empty store: %v", err)
	}
	if strings.Contains(stdout, "could not be stamped") {
		t.Errorf("an empty store reported as a failure: %q", stdout)
	}
}

// TestMemoryShowJSON: the JSON shape is what an explorer agent consumes, so
// it is asserted field by field rather than just parsed.
func TestMemoryShowJSON(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/pins-shas.md"), memoryNote)
	if _, _, err := runCLI(t, work, "memory", "anchor", "--all"); err != nil {
		t.Fatalf("memory anchor: %v", err)
	}

	stdout, _, err := runCLI(t, work, "memory", "show", "pins-shas", "--json")
	if err != nil {
		t.Fatalf("memory show --json: %v", err)
	}
	var out struct {
		Name        string   `json:"name"`
		Kind        string   `json:"kind"`
		Confidence  string   `json:"confidence"`
		Description string   `json:"description"`
		Stale       bool     `json:"stale"`
		Anchors     []string `json:"anchors"`
		Body        string   `json:"body"`
	}
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatalf("show json: %v (%s)", err, stdout)
	}
	if out.Name != "pins-shas" || out.Kind != "invariant" || out.Confidence != "verified" {
		t.Errorf("frontmatter fields wrong: %+v", out)
	}
	if out.Stale {
		t.Error("freshly anchored note reported stale")
	}
	// Anchors carry the authored pattern, not its expansion, so an agent can
	// match them against the paths it is already working on.
	if len(out.Anchors) != 2 || out.Anchors[1] != "internal/lockfile/*.go" {
		t.Errorf("anchors = %v, want the authored paths", out.Anchors)
	}
	if !strings.Contains(out.Body, "graph.go:88") {
		t.Errorf("body missing its pointer: %q", out.Body)
	}
}

// searchProject is a stamped store holding both fixture notes.
func searchProject(t *testing.T) string {
	t.Helper()
	work := memoryProject(t, "stacks: []\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/pins-shas.md"), memoryNote)
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/never-read.md"), secondMemoryNote)
	if _, _, err := runCLI(t, work, "memory", "anchor", "--all"); err != nil {
		t.Fatalf("memory anchor: %v", err)
	}
	if _, _, err := runCLI(t, work, "memory", "index"); err != nil {
		t.Fatalf("memory index: %v", err)
	}
	return work
}

type searchResult struct {
	Name        string   `json:"name"`
	Kind        string   `json:"kind"`
	Confidence  string   `json:"confidence"`
	Description string   `json:"description"`
	Anchors     []string `json:"anchors"`
	Score       int      `json:"score"`
	Stale       bool     `json:"stale"`
	Show        string   `json:"show"`
}

func searchJSON(t *testing.T, work string, args ...string) []searchResult {
	t.Helper()
	stdout, stderr, err := runCLI(t, work, append([]string{"memory", "search", "--json"}, args...)...)
	if err != nil {
		t.Fatalf("memory search --json %v: %v\n%s", args, err, stderr)
	}
	var out struct {
		Version int            `json:"version"`
		Results []searchResult `json:"results"`
	}
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatalf("search json: %v (%s)", err, stdout)
	}
	if out.Version != 1 {
		t.Errorf("version = %d, want 1", out.Version)
	}
	return out.Results
}

// TestMemorySearchRefusesAnEmptyQuery: with no file and no word there is
// nothing to rank against, so the run fails rather than listing the store.
func TestMemorySearchRefusesAnEmptyQuery(t *testing.T) {
	work := searchProject(t)

	stdout, _, err := runCLI(t, work, "memory", "search")
	if err == nil {
		t.Fatalf("an empty query succeeded and printed:\n%s", stdout)
	}
	if !strings.Contains(err.Error(), "file") || !strings.Contains(err.Error(), "word") {
		t.Errorf("the refusal does not say what a query needs: %v", err)
	}
	if _, _, err := runCLI(t, work, "memory", "search", "--json"); err == nil {
		t.Error("an empty query with --json succeeded")
	}
	if _, _, err := runCLI(t, work, "memory", "search", "--files", ","); err == nil {
		t.Error("a query whose only file is blank succeeded")
	}
}

// TestMemorySearchFileAnchorReturnsTheAnchoringNote: a note is found through
// an anchor that covers the queried file, and the covering anchor is named.
func TestMemorySearchFileAnchorReturnsTheAnchoringNote(t *testing.T) {
	work := searchProject(t)

	got := searchJSON(t, work, "--files", "internal/lockfile/types.go")
	if len(got) != 1 || got[0].Name != "pins-shas" {
		t.Fatalf("results = %+v, want only pins-shas", got)
	}
	if len(got[0].Anchors) != 1 || got[0].Anchors[0] != "internal/lockfile/*.go" {
		t.Errorf("anchors = %v, want the glob that covers the file", got[0].Anchors)
	}

	stdout, _, err := runCLI(t, work, "memory", "search", "--files", "internal/lockfile/types.go")
	if err != nil {
		t.Fatalf("memory search: %v", err)
	}
	for _, want := range []string{
		"pins-shas",
		"kind: invariant",
		"confidence: verified",
		"Lock resolution pins commit SHAs",
		"anchors: internal/lockfile/*.go",
		"show: agtk memory show pins-shas",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("search output missing %q:\n%s", want, stdout)
		}
	}
	if strings.Contains(stdout, "never-read") {
		t.Errorf("search listed a note that does not anchor the file:\n%s", stdout)
	}
}

// TestMemorySearchTextBlockForAWordsOnlyMatch: each result is a block headed
// by the note's name on a line of its own, and a note matched on words alone
// has no covering anchor, so its block carries no anchors line at all.
func TestMemorySearchTextBlockForAWordsOnlyMatch(t *testing.T) {
	work := searchProject(t)

	stdout, _, err := runCLI(t, work, "memory", "search", "nobody", "reached")
	if err != nil {
		t.Fatalf("memory search: %v", err)
	}
	want := "never-read\n" +
		"  kind: gotcha   confidence: verified   score: 4\n" +
		"  A note nobody has reached for.\n" +
		"  show: agtk memory show never-read\n"
	if stdout != want {
		t.Errorf("search output =\n%s\nwant\n%s", stdout, want)
	}
}

// TestMemorySearchTakesFilesCommaSeparatedOrRepeated: both spellings name the
// same query, and a path the shell resolved to absolute is taken as it is.
func TestMemorySearchTakesFilesCommaSeparatedOrRepeated(t *testing.T) {
	work := searchProject(t)
	graph := "internal/resolver/graph.go"
	types := "internal/lockfile/types.go"

	comma := searchJSON(t, work, "--files", graph+","+types)
	repeated := searchJSON(t, work, "--files", graph, "--files", types)
	absolute := searchJSON(t, work, "--files", filepath.Join(work, graph)+","+"./"+types)
	for name, got := range map[string][]searchResult{"comma": comma, "repeated": repeated, "absolute": absolute} {
		if len(got) != 2 || got[0].Name != "pins-shas" || got[1].Name != "never-read" {
			t.Errorf("%s: results = %+v, want pins-shas (covers both files) then never-read", name, got)
		}
	}
}

// TestMemorySearchWordsMatchNotes: positional arguments are the words.
func TestMemorySearchWordsMatchNotes(t *testing.T) {
	work := searchProject(t)

	got := searchJSON(t, work, "nobody", "reached")
	if len(got) != 1 || got[0].Name != "never-read" {
		t.Fatalf("results = %+v, want never-read", got)
	}
	if len(got[0].Anchors) != 0 {
		t.Errorf("anchors = %v, want none for a words-only match", got[0].Anchors)
	}
}

// TestMemorySearchNoMatchIsAnEmptySuccess: a query that matches nothing is not
// a failure, and its JSON is an empty list rather than null.
func TestMemorySearchNoMatchIsAnEmptySuccess(t *testing.T) {
	work := searchProject(t)

	stdout, _, err := runCLI(t, work, "memory", "search", "zzzunmatched")
	if err != nil {
		t.Fatalf("memory search: %v", err)
	}
	if strings.TrimSpace(stdout) != "no matching notes" {
		t.Errorf("stdout = %q, want the one-line no-match message", stdout)
	}

	jsonOut, _, err := runCLI(t, work, "memory", "search", "--json", "zzzunmatched")
	if err != nil {
		t.Fatalf("memory search --json: %v", err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(jsonOut), &raw); err != nil {
		t.Fatalf("search json: %v (%s)", err, jsonOut)
	}
	if string(raw["results"]) != "[]" {
		t.Errorf("results = %s, want an empty array", raw["results"])
	}
}

// TestMemorySearchLimit: --limit caps the list, and a limit that admits
// nothing is refused instead of silently falling back to the default.
func TestMemorySearchLimit(t *testing.T) {
	work := searchProject(t)

	if got := searchJSON(t, work, "--files", "internal/resolver/graph.go"); len(got) != 2 {
		t.Fatalf("default limit: results = %+v, want both notes", got)
	}
	if got := searchJSON(t, work, "--files", "internal/resolver/graph.go", "--limit", "1"); len(got) != 1 {
		t.Errorf("--limit 1: results = %+v, want one", got)
	}
	for _, bad := range []string{"0", "-1"} {
		_, _, err := runCLI(t, work, "memory", "search", "--files", "internal/resolver/graph.go", "--limit", bad)
		if err == nil {
			t.Errorf("--limit %s was accepted", bad)
			continue
		}
		if !strings.Contains(err.Error(), "--limit") {
			t.Errorf("--limit %s: the refusal does not name the flag: %v", bad, err)
		}
	}
}

// TestMemorySearchJSONShape: the fields an agent decides on, versioned like
// the other memory commands, and nothing that a read records — no timestamps
// and no hit counts.
func TestMemorySearchJSONShape(t *testing.T) {
	work := searchProject(t)
	writeFile(t, filepath.Join(work, "internal/resolver/graph.go"), "package resolver // changed\n")

	stdout, _, err := runCLI(t, work, "memory", "search", "--json", "--files", "internal/resolver/graph.go")
	if err != nil {
		t.Fatalf("memory search --json: %v", err)
	}
	var out struct {
		Version int              `json:"version"`
		Results []map[string]any `json:"results"`
	}
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatalf("search json: %v (%s)", err, stdout)
	}
	if out.Version != 1 || len(out.Results) != 2 {
		t.Fatalf("output = %+v, want version 1 and two results", out)
	}
	wantKeys := []string{"anchors", "confidence", "description", "kind", "name", "score", "show", "stale"}
	for _, r := range out.Results {
		var keys []string
		for k := range r {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if strings.Join(keys, ",") != strings.Join(wantKeys, ",") {
			t.Errorf("result keys = %v, want %v", keys, wantKeys)
		}
		if r["stale"] != true {
			t.Errorf("%v: stale = %v, want true after the anchored file changed", r["name"], r["stale"])
		}
	}

	text, _, err := runCLI(t, work, "memory", "search", "--files", "internal/resolver/graph.go")
	if err != nil {
		t.Fatalf("memory search: %v", err)
	}
	if !strings.Contains(text, "   stale") {
		t.Errorf("text output does not label a stale note:\n%s", text)
	}
}

// TestMemorySearchRefusesAPathOutsideTheProject: anchors never point outside
// the project root, so such a path could only match nothing and reading it as
// an empty result would hide the typo.
func TestMemorySearchRefusesAPathOutsideTheProject(t *testing.T) {
	work := searchProject(t)

	for name, path := range map[string]string{
		"climbing": "../outside.go",
		"absolute": filepath.Join(t.TempDir(), "outside.go"),
	} {
		t.Run(name, func(t *testing.T) {
			stdout, _, err := runCLI(t, work, "memory", "search", "--files", path)
			if err == nil {
				t.Fatalf("a path outside the project succeeded and printed:\n%s", stdout)
			}
			if !strings.Contains(err.Error(), "outside the project root") {
				t.Errorf("the refusal does not say why: %v", err)
			}
		})
	}
}

// TestMemorySearchWritesNothing: a search is not a read, so it records no hit
// and leaves every file under the store as it found it.
func TestMemorySearchWritesNothing(t *testing.T) {
	work := searchProject(t)
	before := snapshotTree(t, filepath.Join(work, ".agentic-toolkit/memory"))

	if _, _, err := runCLI(t, work, "memory", "search", "--files", "internal/resolver/graph.go", "lock"); err != nil {
		t.Fatalf("memory search: %v", err)
	}
	if _, _, err := runCLI(t, work, "memory", "search", "--json", "lock"); err != nil {
		t.Fatalf("memory search --json: %v", err)
	}

	if _, err := os.Stat(filepath.Join(work, ".agentic-toolkit/memory/.hits.jsonl")); err == nil {
		t.Error("search recorded a hit")
	}
	after := snapshotTree(t, filepath.Join(work, ".agentic-toolkit/memory"))
	if len(after) != len(before) {
		t.Errorf("store has %d files after a search, %d before", len(after), len(before))
	}
	for path, content := range before {
		if after[path] != content {
			t.Errorf("search changed %s", path)
		}
	}
}

// snapshotTree maps every file under root, by relative path, to its content.
func snapshotTree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		out[rel] = readFile(t, p)
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	return out
}

// TestMemorySearchWarnsOnUnreadableNote: a note that cannot be read is named on
// stderr and the search carries on over the rest.
func TestMemorySearchWarnsOnUnreadableNote(t *testing.T) {
	work := searchProject(t)
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/broken.md"), "not a note\n")

	stdout, stderr, err := runCLI(t, work, "memory", "search", "--files", "internal/lockfile/types.go")
	if err != nil {
		t.Fatalf("memory search: %v", err)
	}
	if !strings.Contains(stderr, "broken.md") {
		t.Errorf("search did not warn about the unreadable note: %q", stderr)
	}
	if !strings.Contains(stdout, "pins-shas") {
		t.Errorf("search dropped the notes that did parse:\n%s", stdout)
	}
}

// TestMemorySearchIsListedAndTheGuardStillHolds: `search` is a registered
// subcommand, and the unknown-subcommand guard still refuses its neighbours.
func TestMemorySearchIsListedAndTheGuardStillHolds(t *testing.T) {
	work := searchProject(t)

	stdout, _, err := runCLI(t, work, "memory")
	if err != nil {
		t.Fatalf("bare `memory` failed: %v", err)
	}
	if !strings.Contains(stdout, "search") {
		t.Errorf("help does not list search:\n%s", stdout)
	}
	if _, _, err := runCLI(t, work, "memory", "no-such-subcommand"); err == nil {
		t.Error("an unknown subcommand succeeded")
	}
}

// TestMemoryAnchorSelectsNamedNotes: `anchor <name>` must stamp only what it
// was asked for, and reject a name that is not in the store rather than
// silently stamping nothing.
func TestMemoryAnchorSelectsNamedNotes(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/pins-shas.md"), memoryNote)
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/other.md"),
		strings.Replace(memoryNote, "name: pins-shas", "name: other", 1))

	if _, _, err := runCLI(t, work, "memory", "anchor", "pins-shas"); err != nil {
		t.Fatalf("memory anchor pins-shas: %v", err)
	}
	if got := readFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/pins-shas.md")); !strings.Contains(got, "blob:") {
		t.Error("the named note was not stamped")
	}
	if got := readFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/other.md")); strings.Contains(got, "blob:") {
		t.Error("an unnamed note was stamped too")
	}

	if _, _, err := runCLI(t, work, "memory", "anchor", "no-such-note"); err == nil {
		t.Error("expected an error for a name that is not in the store")
	}
}

// TestMemoryAnchorResolvesNamesIndependently: a named note that fails to
// parse must not stop another named note in the same call from being
// stamped, and the failure must be reported as a parse problem rather than
// as an unknown note.
func TestMemoryAnchorResolvesNamesIndependently(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/pins-shas.md"), memoryNote)
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/broken.md"), "not a note\n")

	_, _, err := runCLI(t, work, "memory", "anchor", "pins-shas", "broken")
	if err == nil {
		t.Fatal("expected a non-zero exit when a named note cannot be resolved")
	}
	if got := readFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/pins-shas.md")); !strings.Contains(got, "blob:") {
		t.Error("a name that failed to resolve prevented the other named note from being stamped")
	}
	if !strings.Contains(err.Error(), "broken") || !strings.Contains(err.Error(), "does not parse") {
		t.Errorf("error should name %q specifically as a parse failure: %v", "broken", err)
	}
	if strings.Contains(err.Error(), `no note named "broken"`) {
		t.Errorf("a note that exists but fails to parse must not be reported as unknown: %v", err)
	}
}

// TestMemoryStatsText covers the human-readable report, including the hit
// line that only appears once something has been read.
func TestMemoryStatsText(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/pins-shas.md"), memoryNote)
	if _, _, err := runCLI(t, work, "memory", "anchor", "--all"); err != nil {
		t.Fatalf("memory anchor: %v", err)
	}

	stdout, _, err := runCLI(t, work, "memory", "stats")
	if err != nil {
		t.Fatalf("memory stats: %v", err)
	}
	for _, want := range []string{"notes:", "invariant:", "verified:", "anchors:", "stale:", "candidates:", "none recorded"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stats output missing %q:\n%s", want, stdout)
		}
	}

	if _, _, err := runCLI(t, work, "memory", "show", "pins-shas"); err != nil {
		t.Fatalf("memory show: %v", err)
	}
	stdout, _, err = runCLI(t, work, "memory", "stats")
	if err != nil {
		t.Fatalf("memory stats: %v", err)
	}
	if !strings.Contains(stdout, "hit rate") || !strings.Contains(stdout, "window:") {
		t.Errorf("stats did not report the recorded read:\n%s", stdout)
	}
}

// TestMemoryStatsReportsStoreRoots: `stats` is how an agent discovers where
// the store is, so it must report agtk's own resolution rather than leave the
// agent to re-derive it from the manifest. A grep over YAML would get a
// different answer in both cases below.
func TestMemoryStatsReportsStoreRoots(t *testing.T) {
	// Default root, and a project root that is the working directory.
	work := memoryProject(t, "stacks: []\n")
	stdout, _, err := runCLI(t, work, "memory", "stats", "--json")
	if err != nil {
		t.Fatalf("memory stats: %v", err)
	}
	roots := decodeRoots(t, stdout)
	if roots.Root != ".agentic-toolkit/memory" || roots.ProjectRoot != "." {
		t.Errorf("default roots = %+v, want .agentic-toolkit/memory and .", roots)
	}

	// A configured root moves the store but not what anchors are relative to.
	work = memoryProject(t, "stacks: []\nmemory:\n  root: docs/memory\n")
	stdout, _, err = runCLI(t, work, "memory", "stats", "--json")
	if err != nil {
		t.Fatalf("memory stats: %v", err)
	}
	roots = decodeRoots(t, stdout)
	if roots.Root != "docs/memory" || roots.ProjectRoot != "." {
		t.Errorf("configured roots = %+v, want docs/memory and .", roots)
	}

	// The human report carries the root too, so a hook log says which store
	// it was talking about.
	stdout, _, err = runCLI(t, work, "memory", "stats")
	if err != nil {
		t.Fatalf("memory stats: %v", err)
	}
	if !strings.Contains(stdout, "root:") || !strings.Contains(stdout, "docs/memory") {
		t.Errorf("text stats did not name the store root:\n%s", stdout)
	}
}

// TestMemoryStatsRootsIgnoreTheSourceTree: under --source the store belongs
// to the consumer, so both roots must point there. An agent that trusted the
// source tree's manifest would stage candidates into someone else's repo.
func TestMemoryStatsRootsIgnoreTheSourceTree(t *testing.T) {
	consumer := memoryProject(t, "stacks: []\nmemory:\n  root: docs/memory\n")
	source := t.TempDir()
	writeFile(t, filepath.Join(source, ".agentic-toolkit", "manifest.yaml"), "stacks: []\nmemory:\n  root: upstream/notes\n")

	stdout, _, err := runCLI(t, consumer, "memory", "--source", source, "stats", "--json")
	if err != nil {
		t.Fatalf("memory stats: %v", err)
	}
	roots := decodeRoots(t, stdout)
	if roots.Root != "docs/memory" {
		t.Errorf("root = %q, want the consumer's docs/memory", roots.Root)
	}
	if roots.ProjectRoot != "." {
		t.Errorf("project_root = %q, want the consumer's working directory", roots.ProjectRoot)
	}
}

// decodeRoots pulls just the two path fields out of `stats --json`.
func decodeRoots(t *testing.T, stdout string) struct {
	Root        string `json:"root"`
	ProjectRoot string `json:"project_root"`
} {
	t.Helper()
	var out struct {
		Root        string `json:"root"`
		ProjectRoot string `json:"project_root"`
	}
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatalf("stats json: %v (%s)", err, stdout)
	}
	return out
}

// TestMemoryAuditTextNamesEveryDrift: the text report is what a human reads
// in a hook log, and each drift kind renders differently.
func TestMemoryAuditTextNamesEveryDrift(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/pins-shas.md"), memoryNote)
	if _, _, err := runCLI(t, work, "memory", "anchor", "--all"); err != nil {
		t.Fatalf("memory anchor: %v", err)
	}

	writeFile(t, filepath.Join(work, "internal/resolver/graph.go"), "package resolver // changed\n")
	writeFile(t, filepath.Join(work, "internal/lockfile/added.go"), "package lockfile\n")
	if err := os.Remove(filepath.Join(work, "internal/lockfile/types.go")); err != nil {
		t.Fatalf("remove: %v", err)
	}

	stdout, _, err := runCLI(t, work, "memory", "audit")
	if err == nil {
		t.Fatal("expected a non-zero exit for a stale store")
	}
	for _, want := range []string{
		"stale (1 of 1)",
		"added, matches internal/lockfile/*.go",
		"removed, matched internal/lockfile/*.go",
		"->",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("audit text missing %q:\n%s", want, stdout)
		}
	}
}

// TestMemoryCandidatesReportsAnUnreadableOne: a candidate that does not parse
// is still a finding somebody staged. Reporting only what parsed would print
// "no candidates staged" over a directory holding one, and the session-end
// hook — which reads stdout and discards stderr — would then say nothing at
// all. That is the silent loss this command exists to surface.
func TestMemoryCandidatesReportsAnUnreadableOne(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/candidates/20260905-bad.md"),
		"---\nabout: broken\nbogus: x\n---\n\nbody\n")

	stdout, _, err := runCLI(t, work, "memory", "candidates")
	if err != nil {
		t.Fatalf("memory candidates: %v", err)
	}
	if strings.Contains(stdout, "no candidates staged") {
		t.Fatalf("an unreadable candidate was reported as an empty backlog:\n%s", stdout)
	}
	if !strings.Contains(stdout, "unreadable") || !strings.Contains(stdout, "20260905-bad.md") {
		t.Errorf("stdout does not name the unreadable candidate:\n%s", stdout)
	}
}

// TestMemoryCandidatesCountAgreesWithStats: the session-start digest quotes
// stats and the session-end hook quotes this command. If the two counted
// differently, one would announce a backlog the other says is not there, and
// running the command they both point at would clear neither.
func TestMemoryCandidatesCountAgreesWithStats(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/candidates/20260905-good.md"),
		"---\nabout: a finding\nsaw:\n  - x.go\n---\n\nevidence\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/candidates/20260905-bad.md"),
		"---\nabout: broken\nbogus: x\n---\n\nbody\n")

	stdout, _, err := runCLI(t, work, "memory", "candidates")
	if err != nil {
		t.Fatalf("memory candidates: %v", err)
	}
	if !strings.Contains(stdout, "2 candidates staged") {
		t.Errorf("candidates counted differently from stats:\n%s", stdout)
	}

	statsOut, _, err := runCLI(t, work, "memory", "stats")
	if err != nil {
		t.Fatalf("memory stats: %v", err)
	}
	if !strings.Contains(statsOut, "candidates:  2") {
		t.Errorf("stats counted differently from candidates:\n%s", statsOut)
	}
}

// TestMemoryCandidatesJSONSeparatesEmptyFromUnreadable: the JSON is for a
// curator, and a curator that cannot tell "nothing staged" from "three I
// could not read" will report the backlog as cleared.
func TestMemoryCandidatesJSONSeparatesEmptyFromUnreadable(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/candidates/20260905-bad.md"),
		"---\nabout: broken\nbogus: x\n---\n\nbody\n")

	stdout, _, err := runCLI(t, work, "memory", "candidates", "--json")
	if err != nil {
		t.Fatalf("memory candidates --json: %v", err)
	}
	var got struct {
		Staged     int      `json:"staged"`
		Candidates []any    `json:"candidates"`
		Unreadable []string `json:"unreadable"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("decode: %v\n%s", err, stdout)
	}
	if got.Staged != 1 {
		t.Errorf("staged = %d, want 1", got.Staged)
	}
	if len(got.Candidates) != 0 {
		t.Errorf("candidates = %v, want none parseable", got.Candidates)
	}
	if len(got.Unreadable) != 1 {
		t.Fatalf("unreadable = %v, want the one that failed", got.Unreadable)
	}
}

// TestMemoryAgentIsAcceptedByTheStrictParser: manifests decode with
// yaml.Strict(), so a key the struct does not have is a hard parse error on
// every command, not an ignored field. The curate command and CONTEXT.md both
// tell a user to set `memory.agent`; following that instruction must not break
// lock, fetch, render and sync.
func TestMemoryAgentIsAcceptedByTheStrictParser(t *testing.T) {
	work := memoryProject(t, "memory:\n  agent: claudecode\nstacks: []\n")

	if _, stderr, err := runCLI(t, work, "memory", "stats"); err != nil {
		t.Fatalf("memory.agent broke the manifest: %v\n%s", err, stderr)
	}
}

// TestMemoryRejectsAnUnknownSubcommand: an unknown subcommand of a group fails
// rather than printing the group's help and exiting 0. An agent told to run a
// subcommand its installed `agtk` does not have would otherwise read the help
// text as output and report success. Definitions
// are pinned by lockfile and the binary is installed separately, so that skew
// is routine rather than hypothetical.
func TestMemoryRejectsAnUnknownSubcommand(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")

	stdout, _, err := runCLI(t, work, "memory", "no-such-subcommand")
	if err == nil {
		t.Fatalf("an unknown subcommand succeeded and printed:\n%s", stdout)
	}
	if !strings.Contains(err.Error(), "no-such-subcommand") {
		t.Errorf("error does not name the subcommand: %v", err)
	}
}

// TestMemoryWithNoSubcommandStillPrintsHelp: the guard above must not turn the
// ordinary "what can this do" invocation into a failure.
func TestMemoryWithNoSubcommandStillPrintsHelp(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")

	stdout, _, err := runCLI(t, work, "memory")
	if err != nil {
		t.Fatalf("bare `memory` failed: %v", err)
	}
	if !strings.Contains(stdout, "candidates") {
		t.Errorf("help does not list the subcommands:\n%s", stdout)
	}
}

// TestMemoryCurateCheckRefusesAnUnknownProvider: `--check` is the way to find
// out whether curation is configured without performing it, so its refusals
// have to name what would fix them. A run that spends money to report a typo in
// a config file is the thing this flag exists to avoid.
func TestMemoryCurateCheckRefusesAnUnknownProvider(t *testing.T) {
	work := memoryProject(t, "memory:\n  agent: not-a-provider\nstacks: []\n")

	_, _, err := runCLI(t, work, "memory", "curate", "--check")
	if err == nil {
		t.Fatal("--check accepted a provider that does not exist")
	}
	for _, want := range []string{"claudecode", "codex"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not name %q: %v", want, err)
		}
	}
}

// TestMemoryCurateCheckRefusesWithNoProviderConfigured: the same, for a repo
// that never chose one. There is no default, so this is the common case.
func TestMemoryCurateCheckRefusesWithNoProviderConfigured(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")

	_, _, err := runCLI(t, work, "memory", "curate", "--check")
	if err == nil {
		t.Fatal("--check reported a repo with no provider as ready")
	}
	if !strings.Contains(err.Error(), "memory.agent") {
		t.Errorf("the refusal does not say what to set: %v", err)
	}
}

// TestMemoryCurateLimitRefusesWithNamedNotes: --limit narrows the backlog by
// count, and naming notes already narrows it by name — honouring both would
// leave one of the two silently ignored.
func TestMemoryCurateLimitRefusesWithNamedNotes(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")

	_, _, err := runCLI(t, work, "memory", "curate", "--limit", "2", "some-note")
	if err == nil {
		t.Fatal("--limit was accepted alongside a named note")
	}
	if !strings.Contains(err.Error(), "--limit") {
		t.Errorf("the refusal does not name --limit: %v", err)
	}
}

// TestMemoryCurateLimitRefusesWithStale: --limit shapes the non-stale backlog
// job, so combining it with --stale asks for two different jobs at once.
func TestMemoryCurateLimitRefusesWithStale(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")

	_, _, err := runCLI(t, work, "memory", "curate", "--limit", "2", "--stale")
	if err == nil {
		t.Fatal("--limit was accepted alongside --stale")
	}
	if !strings.Contains(err.Error(), "--limit") || !strings.Contains(err.Error(), "--stale") {
		t.Errorf("the refusal does not name both conflicting flags: %v", err)
	}
}

// TestMemoryCurateNamedNoteWithoutLimitIsNotTreatedAsConflicting: --limit's
// zero value — unset — must not read as "--limit narrows the backlog by
// count" alongside a named note. The two checks guard limit>0, not limit>=0.
func TestMemoryCurateNamedNoteWithoutLimitIsNotTreatedAsConflicting(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")

	_, _, err := runCLI(t, work, "memory", "curate", "someNote")
	if err == nil {
		t.Fatal("curate accepted a note this store does not have")
	}
	if strings.Contains(err.Error(), "--limit") {
		t.Errorf("an unlimited run was refused as though --limit conflicted with the named note: %v", err)
	}
}

// TestMemoryCurateStaleWithoutLimitIsNotTreatedAsConflicting: the --stale
// counterpart — --limit's zero value must not read as conflicting with
// --stale either.
func TestMemoryCurateStaleWithoutLimitIsNotTreatedAsConflicting(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")

	_, _, err := runCLI(t, work, "memory", "curate", "--stale")
	if err == nil {
		t.Fatal("a stale sweep with no provider configured should fail on the provider, not succeed")
	}
	if strings.Contains(err.Error(), "--limit") {
		t.Errorf("an unlimited stale sweep was refused as though --limit conflicted: %v", err)
	}
}

// TestMemoryAnchorRefusesToStampTheWholeStoreByAccident: stamping does not only
// record hashes, it clears the staleness signal — the one thing telling the next
// reader that nobody has checked a claim. A bare `anchor` after a refactor would
// mark every note in the store fresh on nobody's say-so, and no later audit
// would ever flag them again.
func TestMemoryAnchorRefusesToStampTheWholeStoreByAccident(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")

	_, _, err := runCLI(t, work, "memory", "anchor")
	if err == nil {
		t.Fatal("a bare `anchor` stamped the store")
	}
	if !strings.Contains(err.Error(), "--all") {
		t.Errorf("the refusal does not name the deliberate form: %v", err)
	}
}

// TestMemoryAnchorStampsWhatItIsGiven: naming a note must still work, and is
// the form the curator uses after checking one.
func TestMemoryAnchorStampsWhatItIsGiven(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/pins-shas.md"), memoryNote)

	if _, stderr, err := runCLI(t, work, "memory", "anchor", "pins-shas"); err != nil {
		t.Fatalf("anchor by name: %v\n%s", err, stderr)
	}
	if _, _, err := runCLI(t, work, "memory", "anchor", "--all"); err != nil {
		t.Fatalf("anchor --all: %v", err)
	}
}

// TestMemoryAnchorRefusesTwoDifferentInstructions: `--all` with names asks for
// the whole store and for a subset at once, and silently honouring either one
// would stamp something the caller did not ask for.
func TestMemoryAnchorRefusesTwoDifferentInstructions(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")

	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/pins-shas.md"), memoryNote)

	if _, _, err := runCLI(t, work, "memory", "anchor", "--all", "pins-shas"); err == nil {
		t.Fatal("anchor accepted --all alongside a named note")
	}
}

// TestMemoryStatsReportsBothSidesOfTheLedger: the hit rate alone cannot say
// whether the store is repaying itself, because the cost it is judged against
// — the index an explorer loads before it has decided any note is relevant —
// is not visible anywhere else. Both numbers have to come out of one command.
func TestMemoryStatsReportsBothSidesOfTheLedger(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/pins-shas.md"), memoryNote)
	if _, _, err := runCLI(t, work, "memory", "anchor", "--all"); err != nil {
		t.Fatalf("memory anchor: %v", err)
	}
	if _, _, err := runCLI(t, work, "memory", "index"); err != nil {
		t.Fatalf("memory index: %v", err)
	}

	stdout, _, err := runCLI(t, work, "memory", "stats")
	if err != nil {
		t.Fatalf("memory stats: %v", err)
	}
	if !strings.Contains(stdout, "index:") || !strings.Contains(stdout, "the tax") {
		t.Errorf("stats must report the index size as the tax: %q", stdout)
	}
	// A reader who takes the hit rate for a property of the store draws the
	// opposite conclusion from a fresh clone's zero, so the scope is part of
	// the number rather than a footnote.
	if !strings.Contains(stdout, "this checkout") {
		t.Errorf("stats must scope the hit rate to this checkout: %q", stdout)
	}
	if !strings.Contains(stdout, "cold:") || !strings.Contains(stdout, "pins-shas") {
		t.Errorf("stats must name the unread notes, not just count them: %q", stdout)
	}
	// Fewer reads than notes cannot warm every note, so a non-empty cold list
	// is arithmetic rather than evidence. Printed without that, it reads as a
	// prune list, and §1's "prune harder" gets applied to notes that have not
	// yet had the chance to be read.
	if !strings.Contains(stdout, "not yet a prune signal") {
		t.Errorf("a cold list computed from fewer reads than notes must say it is not yet a signal: %q", stdout)
	}

	// Once reads reach the note count, every cold note could have been warm,
	// so silence about one is a fact about that note rather than about the
	// sample, and the caveat has to get out of the way while the list stays.
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/never-read.md"), secondMemoryNote)
	if _, _, err := runCLI(t, work, "memory", "anchor", "--all"); err != nil {
		t.Fatalf("memory anchor: %v", err)
	}
	for i := 0; i < 2; i++ {
		if _, _, err := runCLI(t, work, "memory", "show", "pins-shas"); err != nil {
			t.Fatalf("memory show: %v", err)
		}
	}
	warmed, _, err := runCLI(t, work, "memory", "stats")
	if err != nil {
		t.Fatalf("memory stats: %v", err)
	}
	if !strings.Contains(warmed, "cold:") || !strings.Contains(warmed, "never-read") {
		t.Fatalf("the cold list must still name the unread note: %q", warmed)
	}
	if strings.Contains(warmed, "not yet a prune signal") {
		t.Errorf("the caveat outlived the sample-size problem it describes: %q", warmed)
	}

	stdout, _, err = runCLI(t, work, "memory", "stats", "--json")
	if err != nil {
		t.Fatalf("memory stats --json: %v", err)
	}
	var stats struct {
		IndexBytes int64    `json:"index_bytes"`
		Cold       []string `json:"cold"`
	}
	if err := json.Unmarshal([]byte(stdout), &stats); err != nil {
		t.Fatalf("stats json: %v (%s)", err, stdout)
	}
	if stats.IndexBytes == 0 {
		t.Error("index_bytes = 0 after generating an index")
	}
	if len(stats.Cold) != 1 || stats.Cold[0] != "never-read" {
		t.Errorf("cold = %v, want the one unread note", stats.Cold)
	}
}

// TestMemoryIndexJSONReportsWhatItWrote: --json is the machine-readable form
// of the same report, and a write that fails on the way out is an error, not
// a silent success.
func TestMemoryIndexJSONReportsWhatItWrote(t *testing.T) {
	work := memoryProject(t, "stacks: []\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/pins-shas.md"), memoryNote)

	stdout, _, err := runCLI(t, work, "memory", "index", "--json")
	if err != nil {
		t.Fatalf("memory index --json: %v", err)
	}
	var got struct {
		Notes   int  `json:"notes"`
		Changed bool `json:"changed"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, stdout)
	}
	if got.Notes != 1 || !got.Changed {
		t.Errorf("report = %+v, want one note and a rewritten index", got)
	}

	env := isolatedEnv(t, work, strings.NewReader(""), failingStdout{}, io.Discard)
	if code := cli.ExecuteApp(cli.Options{Env: env}, []string{"memory", "index", "--json"}); code == 0 {
		t.Error("a JSON report that could not be written was reported as written")
	}
}

type failingStdout struct{}

func (failingStdout) Write([]byte) (int, error) { return 0, errors.New("write failed") }

// hitsProject is a repo with one anchored note in its store.
func hitsProject(t *testing.T) string {
	t.Helper()
	work := memoryProject(t, "stacks: []\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/notes/pins-shas.md"), memoryNote)
	if _, _, err := runCLI(t, work, "memory", "anchor", "--all"); err != nil {
		t.Fatalf("memory anchor: %v", err)
	}
	return work
}

// exitCode runs the App the way the binary does and returns its exit code and
// stdout.
func exitCode(t *testing.T, work string, args ...string) (int, string) {
	t.Helper()
	code, stdout, _ := exitCodeWithStderr(t, work, args...)
	return code, stdout
}

// exitCodeWithStderr is exitCode that also returns what the run wrote to
// stderr, for commands whose contract includes printing nothing there.
func exitCodeWithStderr(t *testing.T, work string, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	env := isolatedEnv(t, work, strings.NewReader(""), &out, &errOut)
	return cli.ExecuteApp(cli.Options{Env: env}, args), out.String(), errOut.String()
}

type hitsFoldResult struct {
	Version int    `json:"version"`
	Check   bool   `json:"check"`
	Log     string `json:"log"`
	Hits    int    `json:"hits"`
	Notes   int    `json:"notes"`
	Shard   string `json:"shard"`
}

func foldJSON(t *testing.T, work string, args ...string) hitsFoldResult {
	t.Helper()
	stdout, _, err := runCLI(t, work, append([]string{"memory", "hits", "fold", "--json"}, args...)...)
	if err != nil {
		t.Fatalf("memory hits fold: %v", err)
	}
	var res hitsFoldResult
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		t.Fatalf("fold json: %v (%s)", err, stdout)
	}
	return res
}

// TestMemoryHitsFoldSharesTheLog: a fold moves the checkout's reads into a
// committed shard and empties the log, and `stats` then reports the same
// reads as the store's rather than this checkout's.
func TestMemoryHitsFoldSharesTheLog(t *testing.T) {
	work := hitsProject(t)
	for i := 0; i < 2; i++ {
		if _, _, err := runCLI(t, work, "memory", "show", "pins-shas"); err != nil {
			t.Fatalf("memory show: %v", err)
		}
	}

	code, stdout, stderr := exitCodeWithStderr(t, work, "memory", "hits", "fold", "--check")
	if code != 1 {
		t.Errorf("--check over an unfolded log exited %d, want 1", code)
	}
	if stderr != "" {
		t.Errorf("--check repeated its report on stderr: %q", stderr)
	}
	if !strings.Contains(stdout, "2 reads over 1 note not yet folded") {
		t.Errorf("--check did not report what waits to be folded: %q", stdout)
	}
	if _, err := os.Stat(filepath.Join(work, ".agentic-toolkit/memory/hits")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("--check wrote the shard directory (%v)", err)
	}

	res := foldJSON(t, work)
	if res.Version != 1 || res.Check || res.Hits != 2 || res.Notes != 1 || res.Log != ".agentic-toolkit/memory/.hits.jsonl" {
		t.Errorf("fold = %+v, want 2 reads over 1 note from .agentic-toolkit/memory/.hits.jsonl", res)
	}
	name := regexp.MustCompile(`^\.agentic-toolkit/memory/hits/\d{4}-\d{2}-\d{2}-no-branch-[0-9a-f]{8}\.json$`)
	if !name.MatchString(res.Shard) {
		t.Errorf("shard = %q, want .agentic-toolkit/memory/hits/<date>-no-branch-<suffix>.json outside a repository", res.Shard)
	}
	if _, err := os.Stat(filepath.Join(work, res.Shard)); err != nil {
		t.Errorf("shard not written: %v", err)
	}
	if raw, err := os.ReadFile(filepath.Join(work, ".agentic-toolkit/memory/.hits.jsonl")); err != nil || len(raw) != 0 {
		t.Errorf("log after fold = %q (%v), want it empty", raw, err)
	}

	if code, stdout, stderr := exitCodeWithStderr(t, work, "memory", "hits", "fold", "--check"); code != 0 || !strings.Contains(stdout, "nothing to fold") || stderr != "" {
		t.Errorf("--check after a fold exited %d with stdout %q, stderr %q, want 0, nothing to fold and empty stderr", code, stdout, stderr)
	}

	stats, _, err := runCLI(t, work, "memory", "stats")
	if err != nil {
		t.Fatalf("memory stats: %v", err)
	}
	if !strings.Contains(stats, "hits:        2 reads over 1 of 1 notes (100% hit rate)\n") {
		t.Errorf("stats did not report the folded reads as the store's:\n%s", stats)
	}
	if strings.Contains(stats, "this checkout") || strings.Contains(stats, "unfolded:") {
		t.Errorf("stats scoped a committed record to this checkout:\n%s", stats)
	}

	if _, _, err := runCLI(t, work, "memory", "show", "pins-shas"); err != nil {
		t.Fatalf("memory show: %v", err)
	}
	stats, _, err = runCLI(t, work, "memory", "stats")
	if err != nil {
		t.Fatalf("memory stats: %v", err)
	}
	if !strings.Contains(stats, "hits:        3 reads over 1 of 1 notes (100% hit rate)\n") {
		t.Errorf("stats did not add the log to the shard:\n%s", stats)
	}
	if !strings.Contains(stats, "  unfolded:  1 read in .hits.jsonl, this checkout only") {
		t.Errorf("stats did not say which reads are still this checkout's:\n%s", stats)
	}

	stdout, _, err = runCLI(t, work, "memory", "stats", "--json")
	if err != nil {
		t.Fatalf("memory stats --json: %v", err)
	}
	var st struct {
		Hits      int  `json:"hits"`
		LocalHits int  `json:"local_hits"`
		Shards    int  `json:"shards"`
		Compacted bool `json:"compacted"`
	}
	if err := json.Unmarshal([]byte(stdout), &st); err != nil {
		t.Fatalf("stats json: %v (%s)", err, stdout)
	}
	if st.Hits != 3 || st.LocalHits != 1 || st.Shards != 1 || st.Compacted {
		t.Errorf("stats json = %+v, want 3 hits, 1 local, 1 shard, not compacted", st)
	}
}

// TestMemoryStatsKeepsTheLinesTheSessionHookParses: the session-start hook
// reads `stats` by line prefix, so a committed hit record must not change
// the notes, stale and candidates lines.
func TestMemoryStatsKeepsTheLinesTheSessionHookParses(t *testing.T) {
	work := hitsProject(t)
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/candidates/staged.md"), "---\nname: staged\n---\n\nbody\n")
	if _, _, err := runCLI(t, work, "memory", "show", "pins-shas"); err != nil {
		t.Fatalf("memory show: %v", err)
	}
	_ = foldJSON(t, work)
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/hits.json"),
		`{"version": 1, "notes": {"pins-shas": {"count": 1, "first": "2026-01-01T00:00:00Z", "last": "2026-01-01T00:00:00Z"}}}`)

	stdout, _, err := runCLI(t, work, "memory", "stats")
	if err != nil {
		t.Fatalf("memory stats: %v", err)
	}
	lines := strings.Split(stdout, "\n")
	for _, want := range []string{"notes:       1", "stale:       0", "candidates:  1"} {
		found := false
		for _, l := range lines {
			if l == want {
				found = true
			}
		}
		if !found {
			t.Errorf("stats has no line %q:\n%s", want, stdout)
		}
	}
	if !strings.Contains(stdout, "hits:        2 reads over 1 of 1 notes (100% hit rate)\n") {
		t.Errorf("stats did not add the compacted file to the shard:\n%s", stdout)
	}
	if !strings.Contains(stdout, "  window:    2026-01-01T00:00:00Z .. ") {
		t.Errorf("stats window does not start at the compacted file's first read:\n%s", stdout)
	}
}

// TestMemoryStatsWithACommittedRecordButNoHits: a committed record that holds
// no reads still means the count is not this checkout's alone.
func TestMemoryStatsWithACommittedRecordButNoHits(t *testing.T) {
	work := hitsProject(t)
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/hits.json"), `{"version": 1, "notes": {}}`)

	stdout, _, err := runCLI(t, work, "memory", "stats")
	if err != nil {
		t.Fatalf("memory stats: %v", err)
	}
	if !strings.Contains(stdout, "hits:        none recorded\n") {
		t.Errorf("stats with an empty committed record:\n%s", stdout)
	}
	if strings.Contains(stdout, "window:") {
		t.Errorf("stats printed a window with no reads:\n%s", stdout)
	}
}

// TestMemoryHitsFoldCheckWithNothingToFold: an empty or missing log is not a
// failure for --check, and a fold over it writes no shard.
func TestMemoryHitsFoldCheckWithNothingToFold(t *testing.T) {
	work := hitsProject(t)

	if code, stdout, stderr := exitCodeWithStderr(t, work, "memory", "hits", "fold", "--check"); code != 0 || stderr != "" {
		t.Errorf("--check with no log exited %d with stdout %q, stderr %q, want 0 and empty stderr", code, stdout, stderr)
	}
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/.hits.jsonl"), "")
	if code, stdout, stderr := exitCodeWithStderr(t, work, "memory", "hits", "fold", "--check"); code != 0 || stderr != "" {
		t.Errorf("--check with an empty log exited %d with stdout %q, stderr %q, want 0 and empty stderr", code, stdout, stderr)
	}

	stdout, _, err := runCLI(t, work, "memory", "hits", "fold")
	if err != nil {
		t.Fatalf("fold with an empty log: %v", err)
	}
	if !strings.Contains(stdout, "nothing to fold") {
		t.Errorf("fold with an empty log printed %q", stdout)
	}
	if res := foldJSON(t, work); res.Shard != "" || res.Hits != 0 {
		t.Errorf("fold --json with an empty log = %+v, want no shard", res)
	}
	if _, err := os.Stat(filepath.Join(work, ".agentic-toolkit/memory/hits")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("fold with an empty log created the shard directory (%v)", err)
	}
}

// TestMemoryHitsFoldCheckJSON: --check --json reports what waits to be folded
// and still exits non-zero, so a script can read the count and the verdict.
func TestMemoryHitsFoldCheckJSON(t *testing.T) {
	work := hitsProject(t)
	if _, _, err := runCLI(t, work, "memory", "show", "pins-shas"); err != nil {
		t.Fatalf("memory show: %v", err)
	}

	code, stdout, stderr := exitCodeWithStderr(t, work, "memory", "hits", "fold", "--check", "--json")
	if code != 1 {
		t.Errorf("--check --json over an unfolded log exited %d, want 1", code)
	}
	if stderr != "" {
		t.Errorf("--check --json wrote to stderr, so stdout is not the whole report: %q", stderr)
	}
	var res hitsFoldResult
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		t.Fatalf("check json: %v (%s)", err, stdout)
	}
	if !res.Check || res.Hits != 1 || res.Notes != 1 || res.Shard != "" {
		t.Errorf("check = %+v, want 1 unfolded read and no shard", res)
	}
}

// TestMemoryHitsFoldNamesTheShardFromTheBranch: the branch is in the shard's
// name, slugged, and a detached HEAD still folds.
func TestMemoryHitsFoldNamesTheShardFromTheBranch(t *testing.T) {
	work := hitsProject(t)
	runGit(t, work, "init", "-q", "-b", "feature/Fold_Me")
	if _, _, err := runCLI(t, work, "memory", "show", "pins-shas"); err != nil {
		t.Fatalf("memory show: %v", err)
	}
	if res := foldJSON(t, work); !strings.Contains(res.Shard, "-feature-fold-me-") {
		t.Errorf("shard = %q, want the branch slug feature-fold-me in its name", res.Shard)
	}

	runGit(t, work, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "init")
	runGit(t, work, "checkout", "-q", "--detach")
	if _, _, err := runCLI(t, work, "memory", "show", "pins-shas"); err != nil {
		t.Fatalf("memory show: %v", err)
	}
	if res := foldJSON(t, work); !strings.Contains(res.Shard, "-no-branch-") {
		t.Errorf("shard = %q, want the no-branch fallback on a detached HEAD", res.Shard)
	}
}

// TestMemoryHitsIsAProbeableGroup: `memory hits --help` is how a caller finds
// out this binary can fold, and the group rejects a subcommand it lacks
// rather than printing help and exiting 0.
func TestMemoryHitsIsAProbeableGroup(t *testing.T) {
	work := hitsProject(t)

	stdout, _, err := runCLI(t, work, "memory", "hits", "--help")
	if err != nil {
		t.Fatalf("memory hits --help: %v", err)
	}
	if !strings.Contains(stdout, "fold") {
		t.Errorf("help does not list fold:\n%s", stdout)
	}
	if _, _, err := runCLI(t, work, "memory", "hits"); err != nil {
		t.Errorf("bare `memory hits` failed: %v", err)
	}
	if _, _, err := runCLI(t, work, "memory", "hits", "no-such-subcommand"); err == nil {
		t.Error("an unknown hits subcommand succeeded")
	}
}

// TestMemoryStatsWarnsOnAnUnreadableShard: a malformed shard is named on
// stderr and skipped, and stats still exits 0.
func TestMemoryStatsWarnsOnAnUnreadableShard(t *testing.T) {
	work := hitsProject(t)
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/hits/2026-01-01-main-bad.json"), "{")

	stdout, stderr, err := runCLI(t, work, "memory", "stats")
	if err != nil {
		t.Fatalf("memory stats: %v", err)
	}
	if !strings.Contains(stderr, "warning: skipping unreadable hit record") || !strings.Contains(stderr, "2026-01-01-main-bad.json") {
		t.Errorf("stats did not name the unreadable shard: %q", stderr)
	}
	if !strings.Contains(stdout, "none recorded in this checkout") {
		t.Errorf("an unreadable shard counted as a committed record:\n%s", stdout)
	}
}

// TestMemoryHitsFoldTextNamesTheShardAndTheLog: the text report says how many
// reads were folded, into which shard, dated the day of the fold, and that the
// log is now empty.
func TestMemoryHitsFoldTextNamesTheShardAndTheLog(t *testing.T) {
	work := hitsProject(t)
	for i := 0; i < 2; i++ {
		if _, _, err := runCLI(t, work, "memory", "show", "pins-shas"); err != nil {
			t.Fatalf("memory show: %v", err)
		}
	}

	before := time.Now().UTC().Format("2006-01-02")
	stdout, _, err := runCLI(t, work, "memory", "hits", "fold")
	after := time.Now().UTC().Format("2006-01-02")
	if err != nil {
		t.Fatalf("memory hits fold: %v", err)
	}
	line := regexp.MustCompile(`^folded 2 reads over 1 note into \.agentic-toolkit/memory/hits/(\d{4}-\d{2}-\d{2})-no-branch-[0-9a-f]{8}\.json; \.agentic-toolkit/memory/\.hits\.jsonl emptied\n$`)
	m := line.FindStringSubmatch(stdout)
	if m == nil {
		t.Fatalf("fold printed %q, want the reads, the shard and the emptied log", stdout)
	}
	if m[1] != before && m[1] != after {
		t.Errorf("shard dated %s, want the day of the fold (%s)", m[1], after)
	}
}

// TestMemoryHitsHelpDescribesEachCommand: `memory --help` and `memory hits
// --help` list each command with what it does, and fold takes no arguments.
func TestMemoryHitsHelpDescribesEachCommand(t *testing.T) {
	work := hitsProject(t)

	stdout, _, err := runCLI(t, work, "memory", "--help")
	if err != nil {
		t.Fatalf("memory --help: %v", err)
	}
	if !strings.Contains(stdout, "Share the hit record beyond this checkout") {
		t.Errorf("memory help does not describe hits:\n%s", stdout)
	}
	stdout, _, err = runCLI(t, work, "memory", "hits", "--help")
	if err != nil {
		t.Fatalf("memory hits --help: %v", err)
	}
	if !strings.Contains(stdout, "Move the local hits log into a committed shard") {
		t.Errorf("hits help does not describe fold:\n%s", stdout)
	}
	if _, _, err := runCLI(t, work, "memory", "hits", "fold", "extra"); err == nil {
		t.Error("fold accepted an argument")
	}
}

// TestMemoryStatsJSONReportsTheCompactedFile: `compacted` says the compacted
// file was read, so a JSON consumer can tell the store's reads from this
// checkout's without a shard present.
func TestMemoryStatsJSONReportsTheCompactedFile(t *testing.T) {
	work := hitsProject(t)
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/hits.json"),
		`{"version": 1, "notes": {"pins-shas": {"count": 2, "first": "2026-01-01T00:00:00Z", "last": "2026-01-02T00:00:00Z"}}}`)

	stdout, _, err := runCLI(t, work, "memory", "stats", "--json")
	if err != nil {
		t.Fatalf("memory stats --json: %v", err)
	}
	var st struct {
		Hits      int  `json:"hits"`
		Shards    int  `json:"shards"`
		Compacted bool `json:"compacted"`
	}
	if err := json.Unmarshal([]byte(stdout), &st); err != nil {
		t.Fatalf("stats json: %v (%s)", err, stdout)
	}
	if st.Hits != 2 || st.Shards != 0 || !st.Compacted {
		t.Errorf("stats json = %+v, want 2 hits read from the compacted file alone", st)
	}
}

// TestMemoryStatsJSONListsAnUnreadableHitRecord: `unreadable_hits` names each
// committed hit record that could not be read, so a JSON consumer can tell a
// cold note from one whose only reads sit in a record the counts exclude. The
// records that do read are still counted, and the stderr warning is kept.
func TestMemoryStatsJSONListsAnUnreadableHitRecord(t *testing.T) {
	work := hitsProject(t)
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/hits.json"),
		`{"version": 1, "notes": {"pins-shas": {"count": 2, "first": "2026-01-01T00:00:00Z", "last": "2026-01-02T00:00:00Z"}}}`)
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/hits/2026-01-01-main-bad.json"), "{")

	stdout, stderr, err := runCLI(t, work, "memory", "stats", "--json")
	if err != nil {
		t.Fatalf("memory stats --json: %v", err)
	}
	var st struct {
		Hits           int      `json:"hits"`
		Compacted      bool     `json:"compacted"`
		UnreadableHits []string `json:"unreadable_hits"`
	}
	if err := json.Unmarshal([]byte(stdout), &st); err != nil {
		t.Fatalf("stats json: %v (%s)", err, stdout)
	}
	if len(st.UnreadableHits) != 1 || !strings.Contains(st.UnreadableHits[0], "2026-01-01-main-bad.json") {
		t.Errorf("unreadable_hits = %q, want one entry naming 2026-01-01-main-bad.json", st.UnreadableHits)
	}
	if st.Hits != 2 || !st.Compacted {
		t.Errorf("stats json = %+v, want the readable compacted file still counted", st)
	}
	if !strings.Contains(stderr, "warning: skipping unreadable hit record") || !strings.Contains(stderr, "2026-01-01-main-bad.json") {
		t.Errorf("stats --json did not warn on stderr about the unreadable shard: %q", stderr)
	}
}

// TestMemoryStatsJSONUnreadableHitsIsAnEmptyArrayWhenAllRead: with every hit
// record readable `unreadable_hits` is present and `[]`, never null or absent,
// so a consumer does not have to tell a missing field from an empty one.
func TestMemoryStatsJSONUnreadableHitsIsAnEmptyArrayWhenAllRead(t *testing.T) {
	work := hitsProject(t)
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/hits.json"),
		`{"version": 1, "notes": {"pins-shas": {"count": 2, "first": "2026-01-01T00:00:00Z", "last": "2026-01-02T00:00:00Z"}}}`)

	stdout, stderr, err := runCLI(t, work, "memory", "stats", "--json")
	if err != nil {
		t.Fatalf("memory stats --json: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(stdout), &raw); err != nil {
		t.Fatalf("stats json: %v (%s)", err, stdout)
	}
	got, ok := raw["unreadable_hits"]
	if !ok {
		t.Fatalf("unreadable_hits is absent from %s", stdout)
	}
	arr, isArray := got.([]any)
	if !isArray || len(arr) != 0 {
		t.Errorf("unreadable_hits = %#v, want an empty array", got)
	}
	if strings.Contains(stderr, "unreadable hit record") {
		t.Errorf("stats warned about an unreadable record with none present: %q", stderr)
	}
}
