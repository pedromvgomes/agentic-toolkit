package tests

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCIAffectedJobs(t *testing.T) {
	script := filepath.Join(repoRoot(t), ".github", "actions", "changes", "affected.sh")

	const (
		both       = "go=true\nworker=true\n"
		goOnly     = "go=true\nworker=false\n"
		workerOnly = "go=false\nworker=true\n"
	)
	for _, tc := range []struct {
		name  string
		event string
		paths []string
		want  string
	}{
		{"worker only", "pull_request", []string{"source/worker/src/index.ts", "source/worker/package.json"}, workerOnly},
		{"go only", "pull_request", []string{"source/toolkit/internal/cli/root.go"}, goOnly},
		{"go and worker", "pull_request", []string{"source/worker/src/index.ts", "source/toolkit/go.mod"}, both},
		{"documentation only", "pull_request", []string{"README.md", "docs/SCHEMA.md"}, goOnly},
		{"contracts only", "pull_request", []string{"contracts/usage-ingest/v1/token.md"}, both},
		{"workflow file", "pull_request", []string{".github/workflows/ci-test.yml"}, both},
		{"makefile", "pull_request", []string{"Makefile"}, both},
		{"non-ASCII name in the worker", "pull_request", []string{"source/worker/test/é.ts"}, workerOnly},
		{"non-ASCII name elsewhere", "pull_request", []string{"docs/é.md"}, goOnly},
		{"no paths", "pull_request", nil, both},
		{"push", "push", []string{"source/worker/src/index.ts"}, both},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(script, tc.event)
			var stdin strings.Builder
			for _, p := range tc.paths {
				stdin.WriteString(p + "\x00")
			}
			cmd.Stdin = strings.NewReader(stdin.String())
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("affected.sh: %v\n%s", err, out)
			}
			if string(out) != tc.want {
				t.Errorf("affected.sh printed %q, want %q", out, tc.want)
			}
		})
	}
}
