package tests

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The caller-named-tools instruction is what sends a session's questions and final report
// through the tools its caller names. It has to be in context before any skill starts, so the
// default stack renders it for both platforms and every skill that asks or reports requires it.

const (
	callerToolsInstruction = "instructions/caller-named-tools.md"
	callerToolsHeading     = "Questions and results through the caller's tools"
)

// callerToolsBudget bounds the instruction's size: it lands in CLAUDE.md and AGENTS.md on
// every session of every consumer on the default stack.
const callerToolsBudget = 2600

func TestTheDefaultStackCarriesTheCallerNamedToolsInstructionToBothPlatforms(t *testing.T) {
	work := t.TempDir()
	catalog := filepath.Join(".agentic-toolkit", "catalog")
	if err := copyTree(filepath.Join(repoRoot(t), catalog), filepath.Join(work, catalog)); err != nil {
		t.Fatalf("copy %s: %v", catalog, err)
	}
	stacks, err := filepath.Glob(filepath.Join(work, catalog, "stacks", "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range stacks {
		dropRemoteEntries(t, f)
	}
	writeFile(t, filepath.Join(work, ".agentic-toolkit", "manifest.yaml"),
		"platforms:\n  - claude\n  - codex\nstacks:\n  - ./.agentic-toolkit/catalog/stacks/default.yaml\n")
	if _, stderr, err := runCLI(t, work, "sync", "--cache", t.TempDir()); err != nil {
		t.Fatalf("sync: %v\nstderr:\n%s", err, stderr)
	}

	for _, file := range []string{"CLAUDE.md", "AGENTS.md"} {
		assertInstructionBody(t, filepath.Join(work, file), callerToolsInstruction, callerToolsHeading)
	}

	allow := allowList(t, work)
	var got []string
	for _, rule := range allow {
		if strings.Contains(rule, "printenv") {
			got = append(got, rule)
		}
	}
	slices.Sort(got)
	want := []string{"Bash(printenv AGTK_ASK_TOOL)", "Bash(printenv AGTK_FINISH_TOOL)"}
	if !slices.Equal(got, want) {
		t.Errorf("printenv rules = %q, want exactly %q", got, want)
	}
}

// The permission rules match one exact command each, so the instruction has to name both as
// the rules spell them.
func TestTheCallerNamedToolsInstructionNamesBothCommandsWithinItsBudget(t *testing.T) {
	body := readFile(t, filepath.Join(repoRoot(t), ".agentic-toolkit", "catalog", callerToolsInstruction))

	if len(body) > callerToolsBudget {
		t.Errorf("%s is %d bytes, over its %d-byte budget", callerToolsInstruction, len(body), callerToolsBudget)
	}
	for _, want := range []string{"`printenv AGTK_ASK_TOOL`", "`printenv AGTK_FINISH_TOOL`"} {
		if !strings.Contains(body, want) {
			t.Errorf("%s does not name %s", callerToolsInstruction, want)
		}
	}
}

// A stack that lists one of these without the default stack still gets the instruction.
func TestEveryDefinitionThatAsksOrReportsRequiresTheCallerNamedTools(t *testing.T) {
	definitions := []string{"commands/plan-initiative.md", "commands/detail-feature.md"}
	for _, skill := range []string{
		"settle-decisions", "write-feature", "detail-backlog-item", "issue-diagrams",
		"implement-backlog-item", "open-pr", "review-implementation", "panel-code-review",
		"review-pull-request", "pr-review-resolver",
	} {
		definitions = append(definitions, "skills/"+skill+"/SKILL.md")
	}

	for _, name := range definitions {
		// The renderer keeps only the keys a platform reads, so the requires:
		// entry is read from the definition the resolver reads it from.
		source, err := os.ReadFile(filepath.Join(repoRoot(t), ".agentic-toolkit", "catalog", name))
		if err != nil {
			t.Fatal(err)
		}
		frontmatter, _, _ := strings.Cut(strings.TrimPrefix(string(source), "---\n"), "\n---\n")
		if !strings.Contains(frontmatter, "requires:") || !strings.Contains(frontmatter, "\n  - instructions/caller-named-tools") {
			t.Errorf("%s does not list instructions/caller-named-tools under requires:", name)
		}
	}
}
