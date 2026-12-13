package cli

import (
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

// A fallback one ephemeral stack supplies for several rendered platforms is
// one entry naming all of them, in AllPlatforms order.
func TestEphemeralFallbacksListAStacksFallbackOnceWithEveryPlatform(t *testing.T) {
	const id = "with[0]:local:s.yaml"
	plan := &resolver.Plan{
		EntryManifest: &stack.EntryManifest{Platforms: []definitions.Platform{
			definitions.PlatformClaude, definitions.PlatformCodex, definitions.PlatformCursor,
		}},
		Ephemeral: []resolver.PlannedEphemeral{{Display: "s.yaml", Identifier: id, Closure: []string{id}}},
	}
	fb := resolver.PlannedDefinition{Category: definitions.CategoryHook, Name: "guard", StackName: id}
	d := resolver.PlannedDefinition{Category: definitions.CategoryHook, Name: "guard", Fallbacks: map[definitions.Platform]resolver.PlannedDefinition{
		definitions.PlatformCodex:   fb,
		definitions.PlatformCursor:  fb,
		definitions.PlatformCopilot: fb,
	}}

	got := ephemeralFallbacks(plan, d)
	if len(got) != 1 {
		t.Fatalf("fallbacks = %+v, want one entry", got)
	}
	want := []definitions.Platform{definitions.PlatformCursor, definitions.PlatformCodex}
	if !reflect.DeepEqual(got[0].platforms, want) {
		t.Errorf("platforms = %v, want the rendered ones %v", got[0].platforms, want)
	}
}

// A stack identifier no ephemeral closure holds is named as itself, on one
// line.
func TestEphemeralStackLabelNamesAnIdentifierOutsideEveryClosureAsItself(t *testing.T) {
	plan := &resolver.Plan{Ephemeral: []resolver.PlannedEphemeral{{Display: "s.yaml", Identifier: "with[0]:local:s.yaml", Closure: []string{"with[0]:local:s.yaml"}}}}
	if got := ephemeralStackLabel(plan, "local:other\n.yaml"); got != `local:other\n.yaml` {
		t.Errorf("label = %q, want the identifier itself with its newline escaped", got)
	}
}

// A render whose --with report cannot be written fails before anything is
// rendered.
func TestRenderFailsWhenTheEphemeralReportCannotBeWritten(t *testing.T) {
	work := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(work, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".agentic-toolkit/manifest.yaml", "stacks: []\n")
	write(".agentic-toolkit/lock.yaml", "version: 2\nsources: []\n")
	write(".agentic-toolkit/definitions/skills/dup/SKILL.md", "---\ndescription: Own dup\n---\n\nOwn dup body.\n")
	write("kit/.agentic-toolkit/catalog/skills/dup/SKILL.md", "---\ndescription: Kit dup\n---\n\nKit dup body.\n")
	write("kit/.agentic-toolkit/catalog/stacks/try.yaml", "skills:\n  - dup\n")

	env := &Env{Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: failingWriter{}, WorkDir: work}
	err := runRender(env, t.TempDir(), "project", false, false, []string{"kit/.agentic-toolkit/catalog/stacks/try.yaml"})
	if err == nil || !strings.Contains(err.Error(), "write failed") {
		t.Fatalf("runRender = %v, want the write failure", err)
	}
	if _, err := os.Stat(filepath.Join(work, ".claude")); !os.IsNotExist(err) {
		t.Errorf("a render whose report failed wrote .claude (err=%v)", err)
	}
}
