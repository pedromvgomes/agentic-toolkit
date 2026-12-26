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

// A stacked branch is judged by the rules of the branch its stack lands on, so
// that commit's pins are the ones to cache; a cache warmed at the branch below
// stops the review.
func TestTheWarmingProcedureCachesTheRulesBasesPins(t *testing.T) {
	apply := renderDefaultStack(t)

	warm := strings.Join(strings.Fields(readRendered(t, apply, ".claude/skills/panel-code-review/references/warm-base-pins.md")), " ")
	for _, want := range []string{
		"the pins of the lockfile its **rules base** commits",
		"gh api 'repos/{owner}/{repo}/pulls/<N>' --jq '{base: .base.ref, head: .head.sha, landing: .stack.base.ref}'",
		"| PR, stacked: `landing` is set and differs from `base` | `origin/<landing>` |",
		"| local, `--rules-base` given | that ref |",
	} {
		if !strings.Contains(warm, want) {
			t.Errorf("the warming procedure does not say %q", want)
		}
	}
}

// The stacked-branch arguments reach the engine through both review skills, and
// a branch name is passed as quoted data.
func TestTheReviewSkillsPassBothBranchesOn(t *testing.T) {
	apply := renderDefaultStack(t)

	for name, wants := range map[string][]string{
		"panel-code-review": {
			"agtk code-review panels --json [--rules-base '<ref>']",
			"agtk code-review explain --json [--base '<ref>' [--head <sha>]] [--rules-base '<ref>']",
			"agtk code-review run --json [--base '<ref>' [--head <sha>]] [--origin-base <sha>] [--rules-base '<ref>']",
			"the engine refuses `--rules-base` beside `--pr`",
			"with every `'` in it replaced by `'\\''`",
		},
		"review-implementation": {
			"`--base <branch>` and `--rules-base <branch>`",
			"Both or neither",
			"`--rules-base <rules_base>` whenever `begin` prints `rules_base`",
			"add the list of `<rules_base>..HEAD`",
		},
	} {
		body := strings.Join(strings.Fields(readSkillBody(t, apply, name)), " ")
		for _, want := range wants {
			if !strings.Contains(body, want) {
				t.Errorf("%s does not say %q", name, want)
			}
		}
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
