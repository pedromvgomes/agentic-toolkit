package cli

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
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
	err := runRender(t.Context(), env, t.TempDir(), "project", false, false, false, []string{"kit/.agentic-toolkit/catalog/stacks/try.yaml"})
	if err == nil || !strings.Contains(err.Error(), "write failed") {
		t.Fatalf("runRender = %v, want the write failure", err)
	}
	if _, err := os.Stat(filepath.Join(work, ".claude")); !os.IsNotExist(err) {
		t.Errorf("a render whose report failed wrote .claude (err=%v)", err)
	}
}

// An argument naming an existing file is a local path, even with a colon in
// it; otherwise a scheme or scp's host:path makes it a URL, its ref split at
// the rightmost '@' and its stack file named the way an extends entry names
// one.
func TestParseWithArgReadsAPathOrAURL(t *testing.T) {
	work := t.TempDir()
	if err := os.WriteFile(filepath.Join(work, "a:b.yaml"), []byte("skills: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		raw  string
		want withArg
	}{
		{"a:b.yaml", withArg{path: filepath.Join(work, "a:b.yaml")}},
		{"missing.yaml", withArg{path: filepath.Join(work, "missing.yaml")}},
		{"./x/try.yaml", withArg{path: filepath.Join(work, "x", "try.yaml")}},
		{"https://example.com/o/r.git/stacks/s.yaml@v1.2",
			withArg{url: "https://example.com/o/r.git", file: "stacks/s.yaml", ref: "v1.2"}},
		{"https://example.com/o/r.git/stacks/s.yaml",
			withArg{url: "https://example.com/o/r.git", file: "stacks/s.yaml"}},
		{"file:///srv/r.git#default.yaml@main",
			withArg{url: "file:///srv/r.git", file: ".agentic-toolkit/catalog/stacks/default.yaml", ref: "main"}},
		{"github.com/o/r.git/stacks/s.yaml@v2",
			withArg{url: "github.com/o/r.git", file: "stacks/s.yaml", ref: "v2"}},
		{"github.com/o/r.git#s.yaml",
			withArg{url: "github.com/o/r.git", file: ".agentic-toolkit/catalog/stacks/s.yaml"}},
		{"../x.yaml", withArg{path: filepath.Join(filepath.Dir(work), "x.yaml")}},
		{"example.com:o/r.git/s.yaml@v1",
			withArg{url: "example.com:o/r.git", file: "s.yaml", ref: "v1"}},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			got, err := parseWithArg(work, tc.raw)
			if err != nil {
				t.Fatalf("parseWithArg: %v", err)
			}
			tc.want.raw = tc.raw
			if got != tc.want {
				t.Errorf("parseWithArg = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// A URL with userinfo, one naming a repository and no file in it, and one
// whose stack reference does not parse are usage errors naming the argument.
func TestParseWithArgRefusesAURLItCannotRender(t *testing.T) {
	for raw, want := range map[string]string{
		"https://tok@example.com/o/r.git/s.yaml":   "userinfo",
		"https://u:p@example.com/o/r.git#s.yaml@v": "userinfo",
		"git@example.com:o/r.git/s.yaml@v1":        "userinfo",
		"tok@github.com/o/r.git/s.yaml":            "userinfo",
		"tok@github.com/o/r.git/s.yaml@v2":         "userinfo",
		"@example.com:o/r.git/s.yaml":              "userinfo",
		"@https://example.com/o/r.git/s.yaml":      "names no repository before its @ref",
		"https://example.com/o/r.git":              "no stack file",
		"https://example.com/o/r.git@v1":           "no stack file",
		"https://example.com/o/r":                  "no stack file",
		"https://example.com/o/r.git/":             "no stack file",
		"https://example.com/o/r#s.yaml":           "--with https://example.com/o/r#s.yaml",
	} {
		t.Run(raw, func(t *testing.T) {
			_, err := parseWithArg(t.TempDir(), raw)
			var usage *flagUsageError
			if !errors.As(err, &usage) {
				t.Fatalf("parseWithArg = %v, want a usage error", err)
			}
			if !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), raw) {
				t.Errorf("refusal %q does not say %q and name %s", err, want, raw)
			}
		})
	}
}

// Two arguments naming the same stack of a repository at the same ref are
// refused; the same stack at two refs is not.
func TestCheckWithUsageComparesURLsByStackAndRef(t *testing.T) {
	work := t.TempDir()
	short, long := "https://example.com/o/r.git#s.yaml@v1", "https://example.com/o/r.git/.agentic-toolkit/catalog/stacks/s.yaml@v1"
	if err := checkWithUsage(work, []string{short, long}, false, "project", "", ""); err == nil || !strings.Contains(err.Error(), "same stack") {
		t.Errorf("checkWithUsage(same stack, same ref) = %v, want a refusal", err)
	}
	if err := checkWithUsage(work, []string{short, "https://example.com/o/r.git#s.yaml@v2"}, false, "project", "", ""); err != nil {
		t.Errorf("checkWithUsage(same stack, two refs) = %v, want none", err)
	}
	if err := checkWithUsage(work, nil, true, "project", "", ""); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Errorf("checkWithUsage(--yes without --with) = %v, want a refusal", err)
	}
}

// gatePlan is a plan with one ephemeral stack contributing def, read at sha
// and live as given.
func gatePlan(def definitions.Definition, cat definitions.Category, live bool) *resolver.Plan {
	const id = "with[0]:file:///r.git/s.yaml@main"
	return &resolver.Plan{
		EntryManifest: &stack.EntryManifest{},
		Ephemeral:     []resolver.PlannedEphemeral{{Display: "file:///r.git/s.yaml", Identifier: id, Closure: []string{id}}},
		Sources:       []resolver.PlannedSource{{URL: "file:///r.git", Ref: "main", SHA: "abc123", Live: live}},
		Definitions: []resolver.PlannedDefinition{{
			Category: cat, Name: "guard", Definition: def, StackName: id,
			SourceURL: "file:///r.git", SourceRef: "main", SourceSHA: "abc123", SourceLive: live,
		}},
	}
}

// The gate asks only for executable content resolved live, and then only
// when the run writes and --yes was not given; without a terminal it refuses
// with exit 1, and at one only a yes passes. The question goes to stderr,
// after the list.
func TestGateLiveContentAsksOnlyForLiveCode(t *testing.T) {
	hook := &definitions.Hook{}
	skill := &definitions.Skill{Body: "Plain text."}
	for name, tc := range map[string]struct {
		plan     *resolver.Plan
		dryRun   bool
		yes      bool
		terminal bool
		answer   string
		code     int
		asked    bool
		listed   bool
	}{
		"no terminal":       {plan: gatePlan(hook, definitions.CategoryHook, true), code: 1, listed: true},
		"answered yes":      {plan: gatePlan(hook, definitions.CategoryHook, true), terminal: true, answer: "y\n", asked: true, listed: true},
		"answered no":       {plan: gatePlan(hook, definitions.CategoryHook, true), terminal: true, answer: "no\n", code: 1, asked: true, listed: true},
		"--yes":             {plan: gatePlan(hook, definitions.CategoryHook, true), yes: true, listed: true},
		"dry run":           {plan: gatePlan(hook, definitions.CategoryHook, true), dryRun: true, listed: true},
		"pinned hook":       {plan: gatePlan(hook, definitions.CategoryHook, false)},
		"live, not running": {plan: gatePlan(skill, definitions.CategorySkill, true)},
	} {
		var stdout, stderr strings.Builder
		env := &Env{Stdin: strings.NewReader(tc.answer), Stdout: &stdout, Stderr: &stderr,
			StdinIsTerminal: func() bool { return tc.terminal }}
		err := gateLiveContent(t.Context(), env, tc.plan, tc.dryRun, tc.yes)
		code := 0
		if err != nil {
			var coded *exitCodeError
			if !errors.As(err, &coded) {
				t.Fatalf("%s: gate = %v, want an exit code", name, err)
			}
			code = coded.code
		}
		if code != tc.code {
			t.Errorf("%s: exit %d, want %d (%v)", name, code, tc.code, err)
		}
		if asked := strings.Contains(stderr.String(), "Proceed? [y/N]"); asked != tc.asked {
			t.Errorf("%s: asked = %v, want %v:\n%s", name, asked, tc.asked, stderr.String())
		}
		if stdout.Len() != 0 {
			t.Errorf("%s: the gate wrote to stdout: %q", name, stdout.String())
		}
		if listed := strings.Contains(stderr.String(), "--with fetched 1 definition that run code:\n  hooks/guard (hook) from --with file:///r.git/s.yaml at abc123\n"); listed != tc.listed {
			t.Errorf("%s: listed = %v:\n%s", name, listed, stderr.String())
		}
	}
}

// reportEphemeral leaves executable content resolved live to the gate, and
// still lists it from a local file.
func TestReportEphemeralLeavesLiveCodeToTheGate(t *testing.T) {
	var live, local strings.Builder
	if err := reportEphemeral(&live, gatePlan(&definitions.Hook{}, definitions.CategoryHook, true)); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(live.String(), "hooks/guard") {
		t.Errorf("reportEphemeral lists live code the gate lists:\n%s", live.String())
	}
	plan := gatePlan(&definitions.Hook{}, definitions.CategoryHook, false)
	plan.Definitions[0].SourceURL, plan.Definitions[0].SourceSHA = "", ""
	if err := reportEphemeral(&local, plan); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(local.String(), "hooks/guard") {
		t.Errorf("reportEphemeral does not list local code:\n%s", local.String())
	}
}

// A working directory that no longer exists leaves a relative argument with
// nothing to resolve against. A platform whose getcwd still answers for a
// removed directory has no failure to observe.
func TestParseWithArgFailsWhenARelativePathCannotBeMadeAbsolute(t *testing.T) {
	gone := filepath.Join(t.TempDir(), "gone")
	if err := os.Mkdir(gone, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(gone)
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PWD", "")
	if _, err := os.Getwd(); err == nil {
		return
	}
	got, err := parseWithArg("", "s.yaml")
	if err == nil || !strings.Contains(err.Error(), `resolve --with "s.yaml": `) {
		t.Errorf("parseWithArg = %+v, %v; want a failure naming the argument", got, err)
	}
	if got != (withArg{}) {
		t.Errorf("parseWithArg returned %+v beside an error", got)
	}
}

// An argument that does not parse stops the load before anything is fetched.
func TestLoadEphemeralStacksRefusesAnArgumentThatDoesNotParse(t *testing.T) {
	stacks, err := loadEphemeralStacks(&Env{WorkDir: t.TempDir()}, sourcestore.NewCache(t.TempDir()), &lockfile.Lockfile{Version: lockfile.Version}, []string{"https://tok@example.com/o/r.git/s.yaml"})
	var usage *flagUsageError
	if !errors.As(err, &usage) || !strings.Contains(err.Error(), "userinfo") {
		t.Errorf("loadEphemeralStacks = %v, want a usage error naming the userinfo", err)
	}
	if stacks != nil {
		t.Errorf("loadEphemeralStacks returned %+v beside an error", stacks)
	}
}

// A live source's fallback that runs code is listed for the platforms it
// renders for, with the stack that supplied it and the commit it was read at.
func TestLiveExecutableListsAFallbackThatRunsCodeOnAnotherPlatform(t *testing.T) {
	plan := gatePlan(&definitions.Hook{}, definitions.CategoryHook, true)
	plan.EntryManifest = &stack.EntryManifest{Platforms: []definitions.Platform{definitions.PlatformClaude, definitions.PlatformCodex}}
	winner := plan.Definitions[0]
	winner.SourceLive = false
	winner.Fallbacks = map[definitions.Platform]resolver.PlannedDefinition{definitions.PlatformCodex: plan.Definitions[0]}
	plan.Definitions[0] = winner

	got := liveExecutable(plan)
	want := []string{"  hooks/guard (hook, renders for codex) from --with file:///r.git/s.yaml at abc123\n"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("liveExecutable = %q, want %q", got, want)
	}
}

// A gate whose list cannot be written fails before it asks anything.
func TestGateLiveContentFailsWhenItsListCannotBeWritten(t *testing.T) {
	env := &Env{Stdin: strings.NewReader("y\n"), Stdout: io.Discard, Stderr: failingWriter{}, StdinIsTerminal: func() bool { return true }}
	err := gateLiveContent(t.Context(), env, gatePlan(&definitions.Hook{}, definitions.CategoryHook, true), false, false)
	if err == nil || !strings.Contains(err.Error(), "write failed") {
		t.Errorf("gateLiveContent = %v, want the write failure", err)
	}
}

// A gate with nothing live to list writes nothing, so a stderr that refuses
// every write does not fail it.
func TestGateLiveContentWritesNothingWithoutLiveContent(t *testing.T) {
	env := &Env{Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: failingWriter{}, StdinIsTerminal: func() bool { return false }}
	if err := gateLiveContent(t.Context(), env, gatePlan(&definitions.Hook{}, definitions.CategoryHook, false), false, false); err != nil {
		t.Errorf("gateLiveContent = %v, want nothing written and no error", err)
	}
}

// A colon is a scheme or scp's host:path separator only after at least one
// byte with no '/' before it.
func TestIsURLArgNeedsSomethingBeforeTheColon(t *testing.T) {
	for s, want := range map[string]bool{
		"https://example.com/o/r.git": true,
		"h:o/r.git":                   true,
		":o/r.git":                    false,
		"./a:b.yaml":                  false,
		"plain.yaml":                  false,
	} {
		if got := isURLArg(s); got != want {
			t.Errorf("isURLArg(%q) = %v, want %v", s, got, want)
		}
	}
}

// An '@' before the host's ':' in scp's form is userinfo, including one that
// opens the argument, with or without a '/' after the colon; an '@' after the
// colon with no '/', or after the first '/', is the ref.
func TestHasUserinfoReadsAnAtBeforeTheHostsColon(t *testing.T) {
	for s, want := range map[string]bool{
		"@example.com:o/r.git":     true,
		"git@example.com:o/r.git":  true,
		"@example.com:r.git":       true,
		"git@example.com:r.git":    true,
		"example.com:r.git@v1":     false,
		"example.com:o/r.git@v1":   false,
		"example.com/o/r.git/s@v1": false,
		"https://example.com/o@v1": false,
	} {
		if got := hasUserinfo(s); got != want {
			t.Errorf("hasUserinfo(%q) = %v, want %v", s, got, want)
		}
	}
}

// Bytes that parse as a stack are a stack whatever else they parse as;
// bytes only an entry manifest accepts are an entry manifest.
func TestIsEntryManifestBytesTellsAStackFromAnEntryManifest(t *testing.T) {
	if isEntryManifestBytes("ok.yaml", []byte("skills: []\n")) {
		t.Error("a stack reads as an entry manifest")
	}
	if !isEntryManifestBytes("consumer.yaml", []byte("stacks:\n  - ./elsewhere.yaml\n")) {
		t.Error("an entry manifest does not read as one")
	}
	if isEntryManifestBytes("junk.yaml", []byte("not: [valid\n")) {
		t.Error("bytes that parse as neither read as an entry manifest")
	}
}
