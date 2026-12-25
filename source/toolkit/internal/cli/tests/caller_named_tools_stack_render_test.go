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
// default stack renders it for both platforms, and the feature flow and review definitions
// require it.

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
	// Read any later than the first write, the rule that approved issues are returned
	// comes too late to stop them being written.
	read := "This half comes up before the first issue or label an approved plan calls for is written"
	if !strings.Contains(strings.Join(strings.Fields(body), " "), read) {
		t.Errorf("%s does not say %q", callerToolsInstruction, read)
	}
	// Without the exception, a user confirms a paraphrase of an issue's request and
	// the author's text is lost from the body it is carried into.
	exact := "Text a skill shows in a fenced block or carries unchanged goes word for word"
	if !strings.Contains(strings.Join(strings.Fields(body), " "), exact) {
		t.Errorf("%s does not say %q", callerToolsInstruction, exact)
	}
	// The review loop reads only replies on the pull request, so a question asked
	// through the caller's tool instead gets an answer the loop never sees.
	posted := "except those `agtk code-review ask` posts: only a reply on the pull request answers them"
	if !strings.Contains(strings.Join(strings.Fields(body), " "), posted) {
		t.Errorf("%s does not say %q", callerToolsInstruction, posted)
	}
	// The exception is keyed to the wording of the command it protects.
	const command = "commands/plan-initiative.md"
	shown := "show the request to the user in a fenced block"
	rendered := readRendered(t, renderFeatureFlowStack(t), ".claude/"+command)
	if !strings.Contains(strings.Join(strings.Fields(rendered), " "), shown) {
		t.Errorf("%s does not say %q", command, shown)
	}
}

// A stack that lists one of these without the default stack still gets the instruction.
func TestTheFeatureFlowAndReviewDefinitionsRequireTheCallerNamedTools(t *testing.T) {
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

// A stop marked ask lets an answer carry the run on. A failed run and a gap in
// the body are fixed outside the session, and an answer must never stand in for
// queuing an item or vouching for a stranger's comment.
func TestOnlyStopsAnAnswerCanSettleAreAsked(t *testing.T) {
	stopping := readFile(t, filepath.Join(repoRoot(t), ".agentic-toolkit", "catalog",
		"skills", "implement-backlog-item", "references", "stopping.md"))
	_, table, ok := strings.Cut(stopping, "### Every stop\n")
	if !ok {
		t.Fatal("stopping.md has no \"Every stop\" table")
	}

	trust := []string{"not-trusted", "body-hash-mismatch", "unchecked thread", "left for a person"}
	found := map[string]bool{}
	for _, line := range strings.Split(table, "\n") {
		if strings.HasPrefix(line, "## ") {
			break
		}
		if !strings.HasPrefix(line, "| ") {
			continue
		}
		cells := strings.Split(line, "|")
		if len(cells) != 7 {
			t.Errorf("a stop row does not have its five columns: %q", line)
			continue
		}
		label, mark := cells[3], strings.TrimSpace(cells[5])
		if strings.HasPrefix(line, "| Step ") {
			if mark != "With a question tool" {
				t.Errorf("the fifth column is %q, not \"With a question tool\"", mark)
			}
			continue
		}
		if mark != "ask" && mark != "stop" {
			t.Errorf("a stop row says neither ask nor stop: %q", line)
		}
		if mark == "ask" && (strings.Contains(label, "agtk:failed") || strings.Contains(label, "agtk:needs-info")) {
			t.Errorf("a stop that is fixed outside the session is asked: %q", line)
		}
		for _, term := range trust {
			if strings.Contains(line, term) {
				found[term] = true
				if mark != "stop" {
					t.Errorf("a trust stop is asked: %q", line)
				}
			}
		}
	}
	for _, term := range trust {
		if !found[term] {
			t.Errorf("no stop row names %q", term)
		}
	}
}

// A returned issue has no number and is never posted, so a documents pull
// request that waits on either is skipped and the changes are lost with the
// worktree.
func TestReturnedIssuesStillGetTheDocumentsPullRequest(t *testing.T) {
	apply := renderFeatureFlowStack(t)

	for path, want := range map[string]string{
		".claude/skills/settle-decisions/SKILL.md": "an issue returned through the tool `AGTK_FINISH_TOOL` names has no number, " +
			"so name it by its title and open the pull request either way",
		".claude/commands/plan-initiative.md": "when they are returned through the tool `AGTK_FINISH_TOOL` names, " +
			"before the final report so it can link the pull request",
	} {
		if !strings.Contains(strings.Join(strings.Fields(readRendered(t, apply, path)), " "), want) {
			t.Errorf("%s lacks %q", path, want)
		}
	}
}

// A user behind a question tool cannot open files in the session, so the mockups
// are pushed before the question that shows them, under a directory that needs no
// Feature number, and the pushed commits stay reachable. Either variable picks that
// directory: with only the result tool named, the Feature is returned and never
// gets a number.
func TestWithAQuestionToolMockupsArePushedBeforeTheyAreAskedAbout(t *testing.T) {
	apply := renderFeatureFlowStack(t)

	for path, wants := range map[string][]string{
		".claude/skills/write-feature/SKILL.md": {
			"With `AGTK_ASK_TOOL` set, showing and publishing swap",
			"Push the images first (step 3), then ask through that tool, giving each screen's permalink, what it shows",
			"Read `printenv AGTK_FINISH_TOOL` before choosing it",
			"With neither `AGTK_ASK_TOOL` nor `AGTK_FINISH_TOOL` set it is `<feature number>-<slug>/`",
			"With either set, it is `<slug>-<8 random hex digits>/`",
			"With either `AGTK_ASK_TOOL` or `AGTK_FINISH_TOOL` set, the body carries the approved permalinks from the start",
			"The Feature's body holds the permalinks of the approved commit",
			"pictures that were not approved stay in the branch",
			"never rewrite its history",
			"In a private repository, the question also says that the pictures open only for a signed-in viewer",
		},
		".claude/commands/plan-initiative.md": {
			"Without `AGTK_ASK_TOOL`, it shows the mockups to the user before anything of them reaches GitHub",
			"with it, it pushes the images to the `mockups` branch first and asks with their permalinks",
		},
	} {
		flat := strings.Join(strings.Fields(readRendered(t, apply, path)), " ")
		for _, want := range wants {
			if !strings.Contains(flat, want) {
				t.Errorf("%s lacks %q", path, want)
			}
		}
	}
}
