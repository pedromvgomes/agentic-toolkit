package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A review reads remote stacks' notes at the origin base's pins from the
// machine's cache and never fetches, so a session that synced only the branch
// stops its own review when the branch changed a pin. The review skills cache
// the base's pins first, from a checkout of the base, so the pins they cache
// are the ones the base commits and never the branch's.
func TestTheReviewSkillsCacheTheBasesPinsBeforeTheyReview(t *testing.T) {
	apply := renderDefaultStack(t)

	warm := readRendered(t, apply, ".claude/skills/panel-code-review/references/warm-base-pins.md")
	for _, want := range []string{"agtk fetch", "git worktree add --detach", "git worktree remove --force"} {
		if !strings.Contains(warm, want) {
			t.Errorf("the base's pins are not cached from a checkout of the base: %q is missing:\n%s", want, warm)
		}
	}

	for _, want := range []string{`(cd "$tmp/base" && agtk fetch)`, `exit "$rc"`, `[ -n "$base" ] || exit 1`} {
		if !strings.Contains(warm, want) {
			t.Errorf("the warming procedure lacks %q:\n%s", want, warm)
		}
	}
	if n := strings.Count(warm, "```bash"); n != 1 {
		t.Errorf("the warming procedure is %d bash blocks; variables do not survive between Bash calls, so it must be one:\n%s", n, warm)
	}

	panel := readSkillBody(t, apply, "panel-code-review")
	if !strings.Contains(panel, "references/warm-base-pins.md") {
		t.Errorf("panel-code-review reviews without warming the base's pins:\n%s", panel)
	}

	loop := readSkillBody(t, apply, "review-pull-request")
	if !strings.Contains(loop, "panel-code-review/references/warm-base-pins.md") {
		t.Errorf("review-pull-request reviews without warming the base's pins:\n%s", loop)
	}
}

// readSkillBody is a rendered skill's SKILL.md alone, without the references
// readRendered appends, so a pointer is found only where the skill itself
// carries it.
func readSkillBody(t *testing.T, apply, name string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(apply, ".claude/skills", name, "SKILL.md"))
	if err != nil {
		t.Fatalf("%s did not reach the consumer: %v", name, err)
	}
	return string(body)
}
