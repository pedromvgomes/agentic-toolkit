package tests

import (
	"os"
	"path/filepath"
	"testing"
)

// skillBodyBudget is the largest SKILL.md a skill may ship. A skill's body
// enters the conversation whole when the skill is invoked and is read again on
// every later turn, so text only a conditional branch needs belongs in a file
// under the skill's references/ directory, read at the point it applies.
const skillBodyBudget = 24 * 1024

// skillBodyExceptions are the skills whose body is allowed to exceed the
// default budget, each with its own ceiling. A ceiling only ever goes down.
var skillBodyExceptions = map[string]int{
	"implement-backlog-item": 40 * 1024,
}

func TestNoSkillBodyExceedsItsSizeBudget(t *testing.T) {
	root := repoRoot(t)
	bodies, err := filepath.Glob(filepath.Join(root, ".agentic-toolkit", "catalog", "skills", "*", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if len(bodies) == 0 {
		t.Fatal("no skill bodies found under .agentic-toolkit/catalog/skills")
	}
	for _, body := range bodies {
		name := filepath.Base(filepath.Dir(body))
		info, err := os.Stat(body)
		if err != nil {
			t.Fatal(err)
		}
		budget := skillBodyBudget
		if ceiling, ok := skillBodyExceptions[name]; ok {
			budget = ceiling
		}
		if int(info.Size()) > budget {
			t.Errorf("skills/%s/SKILL.md is %d bytes, over its budget of %d: move text only a conditional branch needs into references/",
				name, info.Size(), budget)
		}
	}
}
