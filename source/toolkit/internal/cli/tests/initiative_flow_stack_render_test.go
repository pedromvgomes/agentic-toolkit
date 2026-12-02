package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Both planning commands raise their own session to opus, delegate every
// question about the code, and cannot read source themselves.
func TestPlanInitiativeAndDetailFeatureShareThePlanningDiscipline(t *testing.T) {
	apply := renderFeatureFlowStack(t)

	for _, name := range []string{"plan-initiative", "detail-feature"} {
		cmd := readRendered(t, apply, ".claude/commands/"+name+".md")
		if !strings.Contains(cmd, "model: opus") {
			t.Errorf("%s does not raise itself to opus", name)
		}
		if !strings.Contains(cmd, "memory-explorer") || !strings.Contains(cmd, "model: haiku") {
			t.Errorf("%s does not delegate its questions about the code", name)
		}
		if !strings.Contains(cmd, "plan-reviewer") || !strings.Contains(cmd, "challenge") {
			t.Errorf("%s presents a plan nothing challenged or reviewed", name)
		}
		head := strings.SplitN(cmd, "---", 3)[1]
		for _, denied := range []string{"Read", "Grep", "Glob"} {
			if strings.Contains(head, denied) {
				t.Errorf("%s's allowlist grants %s, which is how it reads the codebase on opus", name, denied)
			}
		}
		if !strings.Contains(cmd, "Never apply `agtk:queued` yourself") {
			t.Errorf("%s may queue the items it has written", name)
		}
	}
	if _, err := os.Stat(filepath.Join(apply, ".claude/commands/plan-feature.md")); err == nil {
		t.Error("the stack still renders a plan-feature command")
	}
}

// An Initiative is always created, and a Feature is written through its own
// skill so a Feature's body has one owner.
func TestPlanInitiativeWritesAnInitiativeAndItsFeaturesThroughWriteFeature(t *testing.T) {
	apply := renderFeatureFlowStack(t)

	cmd := readRendered(t, apply, ".claude/commands/plan-initiative.md")
	for _, want := range []string{
		"--label agtk:initiative",
		"write-feature",
		"agtk backlog labels --json",
		"--force",
		"/detail-feature",
		"A request that asks for one behaviour still has an Initiative, with one Feature.",
		"Do not start detailing and do not start implementing.",
	} {
		if !strings.Contains(strings.Join(strings.Fields(cmd), " "), want) {
			t.Errorf("plan-initiative lacks %q", want)
		}
	}
	if strings.Contains(cmd, "gh label delete") || strings.Contains(cmd, "--remove-label") {
		t.Error("plan-initiative deletes or removes a label, stripping it from issues that carry it")
	}
	for _, dep := range []string{".claude/skills/write-feature/SKILL.md", ".claude/skills/detail-backlog-item/SKILL.md"} {
		if _, err := os.Stat(filepath.Join(apply, dep)); err != nil {
			t.Errorf("plan-initiative depends on %s, which never rendered: %v", dep, err)
		}
	}
}

// A mockup is shown to the user before anything is pushed, lives on a branch
// nobody force-pushes, and is embedded by a permalink pinned to a commit, so
// the body a run is verified against holds the picture itself.
func TestWriteFeaturePublishesMockupsPinnedToACommitAndNeverForcePushes(t *testing.T) {
	apply := renderFeatureFlowStack(t)

	skill := readRendered(t, apply, ".claude/skills/write-feature/SKILL.md")
	flat := strings.Join(strings.Fields(skill), " ")
	for _, want := range []string{
		"Show them to the user before anything reaches GitHub.",
		"unprotected orphan branch, `mockups`",
		"blob/<sha>/<dir>/<file>?raw=true",
		"Never force-push, never delete the branch and never rewrite its history",
		"--label agtk:feature",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("write-feature lacks %q", want)
		}
	}
	if strings.Contains(skill, "push --force") || strings.Contains(skill, "push -f") {
		t.Error("write-feature force-pushes the mockups branch, which breaks every permalink into it")
	}
}

// The detail skill starts from one flagged issue and refuses one that is
// neither a stub nor in need of information.
func TestDetailBacklogItemStartsFromAFlaggedItemAndRemovesOnlyTheFlag(t *testing.T) {
	apply := renderFeatureFlowStack(t)

	skill := readRendered(t, apply, ".claude/skills/detail-backlog-item/SKILL.md")
	flat := strings.Join(strings.Fields(skill), " ")
	for _, want := range []string{
		"carrying `agtk:stub` or `agtk:needs-info`",
		"--remove-label agtk:stub",
		"--remove-label agtk:needs-info",
		"It applies `agtk:needs-info` to no item",
		"--label agtk:backlog-item",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("detail-backlog-item lacks %q", want)
		}
	}
}
