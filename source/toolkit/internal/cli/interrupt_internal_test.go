package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// An interrupt that comes when nothing waits for git still stops a command
// before it writes, and before it reports on a run that was cut short.
func TestAnInterruptedCommandNeitherWritesNorReports(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	cache := t.TempDir()
	for name, tc := range map[string]struct {
		run      func(env *Env) error
		unlocked bool
	}{
		"lock":          {run: func(env *Env) error { return runLock(ctx, env, cache, false, false) }},
		"render":        {run: func(env *Env) error { return runRender(ctx, env, cache, "project", false, false, false, nil) }},
		"sync":          {run: func(env *Env) error { return runSync(ctx, env, cache, "project", false, false) }},
		"unlocked sync": {run: func(env *Env) error { return runSync(ctx, env, cache, "project", false, false) }, unlocked: true},
		"status":        {run: func(env *Env) error { return runStatus(ctx, env, cache, "project", false) }},
		"bump check":    {run: func(env *Env) error { return runBumpCheck(ctx, env, cache, time.Now(), false) }},
	} {
		work := t.TempDir()
		dir := filepath.Join(work, ".agentic-toolkit")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		manifest := "stacks: []\n"
		if err := os.WriteFile(filepath.Join(dir, "manifest.yaml"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		var stdout strings.Builder
		env := &Env{Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: io.Discard, WorkDir: work}
		lock := filepath.Join(dir, "lock.yaml")
		if !tc.unlocked {
			if err := runLock(t.Context(), env, cache, false, false); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(lock, time.Time{}, time.Unix(1, 0)); err != nil {
				t.Fatal(err)
			}
		}
		env.Stdout = &stdout
		if err := tc.run(env); !errors.Is(err, context.Canceled) {
			t.Errorf("%s = %v, want the interrupt", name, err)
		}
		if out := stdout.String(); out != "" && !tc.unlocked {
			t.Errorf("%s reported %q", name, out)
		}
		info, err := os.Stat(lock)
		if tc.unlocked != os.IsNotExist(err) || (err == nil && !info.ModTime().Equal(time.Unix(1, 0))) {
			t.Errorf("%s wrote the lockfile (%v)", name, err)
		}
		if _, err := os.Stat(filepath.Join(work, ".claude")); !os.IsNotExist(err) {
			t.Errorf("%s wrote .claude (%v)", name, err)
		}
	}
}
