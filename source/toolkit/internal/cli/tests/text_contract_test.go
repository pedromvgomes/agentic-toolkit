package tests

import (
	"path/filepath"
	"regexp"
	"testing"
)

// The memory session-start hook reads these lines off `memory stats` with an
// awk script that splits each on `: *`.
func TestMemoryStatsPrintsTheLinesTheSessionStartHookReads(t *testing.T) {
	work := searchProject(t)
	res := runBinaryIn(t, work, "", "memory", "stats")
	if res.Code != 0 {
		t.Fatalf("exited %d: %s", res.Code, res.Stderr)
	}
	for _, line := range []string{
		`(?m)^root: *\S+$`,
		`(?m)^notes: *2$`,
		`(?m)^stale: *\d+$`,
		`(?m)^candidates: *\d+$`,
	} {
		if !regexp.MustCompile(line).MatchString(res.Stdout) {
			t.Errorf("stats output has no line matching %s:\n%s", line, res.Stdout)
		}
	}
}

// The session-end hook matches `N candidates staged:` and prints nothing
// otherwise, so a store with no backlog must not match.
func TestMemoryCandidatesPrintsTheLineTheSessionEndHookMatches(t *testing.T) {
	hook := regexp.MustCompile(`(?m)^[0-9]+ candidates? staged:$`)

	work := memoryProject(t, "stacks: []\n")
	if res := runBinaryIn(t, work, "", "memory", "candidates"); res.Code != 0 || hook.MatchString(res.Stdout) {
		t.Errorf("an empty backlog exited %d and printed %q", res.Code, res.Stdout)
	}

	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/candidates/20260905-a.md"),
		"---\nabout: a finding\nsaw:\n  - x.go\n---\n\nevidence\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit/memory/candidates/20260905-b.md"),
		"---\nabout: another\nsaw:\n  - y.go\n---\n\nevidence\n")
	res := runBinaryIn(t, work, "", "memory", "candidates")
	if res.Code != 0 {
		t.Fatalf("exited %d: %s", res.Code, res.Stderr)
	}
	if !regexp.MustCompile(`(?m)^2 candidates staged:$`).MatchString(res.Stdout) {
		t.Errorf("no `2 candidates staged:` line:\n%s", res.Stdout)
	}
}
