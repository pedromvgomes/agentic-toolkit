package tests

import (
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/memory"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

func TestParseBytes_MinimalEmpty(t *testing.T) {
	// Just a description — no extends, no entries. EffectiveRoot returns
	// the default when root is omitted.
	s, err := stack.ParseBytes("test.yaml", []byte("description: empty\n"))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if s.EffectiveRoot() != stack.DefaultRoot {
		t.Errorf("EffectiveRoot = %q, want %q", s.EffectiveRoot(), stack.DefaultRoot)
	}
}

func TestParseBytes_AllCategoriesAndExtends(t *testing.T) {
	body := `description: example
root: ./agentic
extends:
  - github.com/foo/bar.git/stacks/default.yaml@main
  - ./local/stack.yaml
skills:
  - foo
  - ./team/skill
  - github.com/x/y.git/skills/baz@v1
rules:
  - style
  - ./rules/team.md
instructions:
  - plan-approval
commands:
  - lint
  - git/commit
`
	s, err := stack.ParseBytes("t.yaml", []byte(body))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if s.Description != "example" {
		t.Errorf("description = %q", s.Description)
	}
	if s.EffectiveRoot() != "agentic" && s.EffectiveRoot() != "./agentic" {
		t.Errorf("root = %q", s.EffectiveRoot())
	}
	if len(s.Extends) != 2 {
		t.Fatalf("extends = %+v", s.Extends)
	}
	if s.Extends[0].Kind != stack.RefURL || s.Extends[0].URL != "github.com/foo/bar.git/stacks/default.yaml" {
		t.Errorf("extends[0] = %+v", s.Extends[0])
	}
	if s.Extends[1].Kind != stack.RefPath {
		t.Errorf("extends[1] should be path, got %v", s.Extends[1].Kind)
	}
	if len(s.Skills) != 3 {
		t.Fatalf("skills = %+v", s.Skills)
	}
	if s.Skills[0].Kind != stack.RefBare || s.Skills[0].Name != "foo" {
		t.Errorf("skills[0] = %+v", s.Skills[0])
	}
	if s.Skills[1].Kind != stack.RefPath {
		t.Errorf("skills[1] should be path, got %v", s.Skills[1].Kind)
	}
	if s.Skills[2].Kind != stack.RefURL || s.Skills[2].Ref != "v1" {
		t.Errorf("skills[2] = %+v", s.Skills[2])
	}
	// Nested command name allowed.
	found := false
	for _, c := range s.Commands {
		if c.Kind == stack.RefBare && c.Name == "git/commit" {
			found = true
		}
	}
	if !found {
		t.Errorf("expected git/commit nested command name; got %+v", s.Commands)
	}
}

func TestParseBytes_LegacyConfig_Rejected(t *testing.T) {
	body := "source: github.com/foo/bar@main\npresets:\n  - default\n"
	_, err := stack.ParseBytes("t.yaml", []byte(body))
	if err == nil {
		t.Fatal("expected error for legacy config")
	}
	if !stack.IsKind(err, stack.ErrLegacyConfig) {
		t.Errorf("error kind != legacy_config: %v", err)
	}
	if !strings.Contains(err.Error(), "MIGRATION") {
		t.Errorf("error should reference migration doc: %v", err)
	}
}

func TestParseBytes_PlatformsField_Rejected(t *testing.T) {
	body := "platforms:\n  - codex\n"
	_, err := stack.ParseBytes("t.yaml", []byte(body))
	if err == nil {
		t.Fatal("expected error for platforms in a stack")
	}
	if !stack.IsKind(err, stack.ErrRepoOnlyField) {
		t.Errorf("error kind != repo_only_field: %v", err)
	}
	if !strings.Contains(err.Error(), "entry manifest") {
		t.Errorf("error should point to the entry manifest: %v", err)
	}
}

func TestParseBytes_MemoryField_Rejected(t *testing.T) {
	body := "memory:\n  root: .memory\n"
	_, err := stack.ParseBytes("t.yaml", []byte(body))
	if err == nil {
		t.Fatal("expected error for memory in a stack")
	}
	if !stack.IsKind(err, stack.ErrRepoOnlyField) {
		t.Errorf("error kind != repo_only_field: %v", err)
	}
	if !strings.Contains(err.Error(), "entry manifest") {
		t.Errorf("error should point to the entry manifest: %v", err)
	}
}

func TestParseBytes_BareNameInExtends_Rejected(t *testing.T) {
	body := "extends:\n  - default\n"
	_, err := stack.ParseBytes("t.yaml", []byte(body))
	if err == nil {
		t.Fatal("expected error for bare name in extends")
	}
	if !stack.IsKind(err, stack.ErrInvalidExtends) {
		t.Errorf("error kind != invalid_extends: %v", err)
	}
}

func TestParseBytes_FlatRuleNameWithSlash_Rejected(t *testing.T) {
	body := "rules:\n  - bad/name\n"
	_, err := stack.ParseBytes("t.yaml", []byte(body))
	if err == nil {
		t.Fatal("expected error for nested rule name")
	}
	if !stack.IsKind(err, stack.ErrInvalidEntry) {
		t.Errorf("error kind != invalid_entry: %v", err)
	}
	// Wording check — "flat" is jargon; the message should say what the
	// concrete restriction is.
	if !strings.Contains(err.Error(), "cannot contain '/'") {
		t.Errorf("error should explain '/' restriction in plain words: %v", err)
	}
}

func TestParseBytes_URLShapedBareName_HintsAtGitBoundary(t *testing.T) {
	// gitlab.com is intentionally NOT in the allowlist (nested groups make
	// owner/repo ambiguous). The error should still be helpful: detect the
	// host shape and tell the user to add `.git/`.
	body := "skills:\n  - gitlab.com/group/repo/path/to/skill\n"
	_, err := stack.ParseBytes("t.yaml", []byte(body))
	if err == nil {
		t.Fatal("expected error for URL-shaped bare name")
	}
	msg := err.Error()
	if !strings.Contains(msg, ".git/") {
		t.Errorf("error should mention .git/ boundary: %v", err)
	}
	if !strings.Contains(msg, "looks like a URL") {
		t.Errorf("error should call out the URL shape: %v", err)
	}
}

func TestParseBytes_ProviderAutoSplit(t *testing.T) {
	// github.com / bitbucket.org / codeberg.org URLs without an explicit
	// `.git/` boundary are auto-normalised: agtk infers it after
	// owner/repo so users can paste the form they see in a browser.
	cases := []struct {
		name    string
		entry   string
		wantURL string
		wantRef string
	}{
		{
			name:    "github with subpath",
			entry:   "github.com/pedromvgomes/gt/agentic/skills/use-gt",
			wantURL: "github.com/pedromvgomes/gt.git/agentic/skills/use-gt",
		},
		{
			name:    "github with @ref",
			entry:   "github.com/foo/bar/skills/x@v1.2",
			wantURL: "github.com/foo/bar.git/skills/x",
			wantRef: "v1.2",
		},
		{
			name:    "github bare repo (no subpath)",
			entry:   "github.com/foo/bar",
			wantURL: "github.com/foo/bar.git",
		},
		{
			name:    "bitbucket with subpath",
			entry:   "bitbucket.org/team/proj/rules/style.md",
			wantURL: "bitbucket.org/team/proj.git/rules/style.md",
		},
		{
			name:    "codeberg with subpath",
			entry:   "codeberg.org/owner/repo/agents/foo",
			wantURL: "codeberg.org/owner/repo.git/agents/foo",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := "skills:\n  - " + tc.entry + "\n"
			s, err := stack.ParseBytes("t.yaml", []byte(body))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(s.Skills) != 1 {
				t.Fatalf("skills = %+v", s.Skills)
			}
			got := s.Skills[0]
			if got.Kind != stack.RefURL {
				t.Errorf("kind = %v, want RefURL", got.Kind)
			}
			if got.URL != tc.wantURL {
				t.Errorf("URL = %q, want %q", got.URL, tc.wantURL)
			}
			if got.Ref != tc.wantRef {
				t.Errorf("Ref = %q, want %q", got.Ref, tc.wantRef)
			}
		})
	}
}

func TestParseBytes_ProviderAutoSplit_Extends(t *testing.T) {
	body := "extends:\n  - github.com/foo/bar/stacks/default.yaml@main\n"
	s, err := stack.ParseBytes("t.yaml", []byte(body))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(s.Extends) != 1 {
		t.Fatalf("extends = %+v", s.Extends)
	}
	got := s.Extends[0]
	if got.Kind != stack.RefURL {
		t.Errorf("kind = %v, want RefURL", got.Kind)
	}
	if got.URL != "github.com/foo/bar.git/stacks/default.yaml" {
		t.Errorf("URL = %q", got.URL)
	}
	if got.Ref != "main" {
		t.Errorf("Ref = %q", got.Ref)
	}
}

func TestParseBytes_UnknownField_Rejected(t *testing.T) {
	body := "made_up_key: 1\n"
	_, err := stack.ParseBytes("t.yaml", []byte(body))
	if err == nil {
		t.Fatal("expected error for unknown field")
	}
	if !stack.IsKind(err, stack.ErrUnknownField) {
		t.Errorf("error kind != unknown_field: %v", err)
	}
}

func TestParseInFS(t *testing.T) {
	fsys := fstest.MapFS{
		"stacks/team.yaml": &fstest.MapFile{Data: []byte("skills:\n  - foo\n")},
	}
	s, err := stack.ParseInFS(fsys, "stacks/team.yaml")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(s.Skills) != 1 || s.Skills[0].Name != "foo" {
		t.Errorf("skills = %+v", s.Skills)
	}
}

func TestEntriesFor(t *testing.T) {
	body := "skills:\n  - a\nrules:\n  - b\n"
	s, err := stack.ParseBytes("t.yaml", []byte(body))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(s.EntriesFor(definitions.CategorySkill)) != 1 {
		t.Errorf("EntriesFor(skill) = %+v", s.EntriesFor(definitions.CategorySkill))
	}
	if len(s.EntriesFor(definitions.CategoryAgent)) != 0 {
		t.Errorf("EntriesFor(agent) should be empty")
	}
}

// TestMemoryRootFromBytes: ok separates "no memory block" from "nothing
// could be read", which is what lets the memory commands tolerate a broken
// manifest without guessing where the store lives.
func TestMemoryRootFromBytes(t *testing.T) {
	cases := map[string]struct {
		raw      string
		wantRoot string
		wantOK   bool
	}{
		"configured":      {"memory:\n  root: docs/memory\nskills: []\n", "docs/memory", true},
		"no memory block": {"skills: []\n", "", true},
		"invalid extends": {"memory:\n  root: docs/memory\nextends:\n  - \"!!!\"\n", "docs/memory", true},
		"malformed yaml":  {"memory:\n  root: docs/memory\nskills: [a, b\n", "", false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			root, ok := stack.MemoryRootFromBytes([]byte(tc.raw))
			if root != tc.wantRoot || ok != tc.wantOK {
				t.Errorf("= (%q, %v), want (%q, %v)", root, ok, tc.wantRoot, tc.wantOK)
			}
		})
	}
}

// TestMemoryRootDocNamesTheRealDefault: the `agtkdoc` tag on MemoryConfig.Root
// is where the default reaches the generated CONFIG-SCHEMA.md, and a struct tag
// cannot interpolate a constant. Without this, moving memory.DefaultRoot leaves
// the published schema documenting a path agtk does not use, and regenerating
// the docs reproduces the wrong value rather than catching it.
func TestMemoryRootDocNamesTheRealDefault(t *testing.T) {
	field, ok := reflect.TypeOf(stack.MemoryConfig{}).FieldByName("Root")
	if !ok {
		t.Fatal("MemoryConfig has no Root field")
	}
	doc := field.Tag.Get("agtkdoc")
	if !strings.Contains(doc, `"`+memory.DefaultRoot+`"`) {
		t.Errorf("agtkdoc does not name memory.DefaultRoot (%q):\n%s", memory.DefaultRoot, doc)
	}
}

func TestParseBytes_WorkflowEntriesTakeEveryLayout(t *testing.T) {
	body := `workflows:
  - triage
  - ./team/release.yaml
  - github.com/x/y.git/workflows/deploy.yaml@v1
`
	s, err := stack.ParseBytes("t.yaml", []byte(body))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	got := s.EntriesFor(definitions.CategoryWorkflow)
	if len(got) != 3 {
		t.Fatalf("EntriesFor(workflow) = %+v, want 3", got)
	}
	if got[0].Kind != stack.RefBare || got[0].Name != "triage" {
		t.Errorf("workflows[0] = %+v", got[0])
	}
	if got[1].Kind != stack.RefPath || got[1].Path != "team/release.yaml" {
		t.Errorf("workflows[1] = %+v", got[1])
	}
	if got[2].Kind != stack.RefURL || got[2].URL != "github.com/x/y.git/workflows/deploy.yaml" || got[2].Ref != "v1" {
		t.Errorf("workflows[2] = %+v", got[2])
	}
}

// Workflow Definitions are flat: only commands take a nested bare name.
func TestParseBytes_NestedWorkflowName_Rejected(t *testing.T) {
	_, err := stack.ParseBytes("t.yaml", []byte("workflows:\n  - team/triage\n"))
	if err == nil {
		t.Fatal("expected error for a workflow name containing '/'")
	}
	if !stack.IsKind(err, stack.ErrInvalidEntry) {
		t.Errorf("error kind != invalid_entry: %v", err)
	}
	if !strings.Contains(err.Error(), "workflows[0]") {
		t.Errorf("error does not name the workflows list: %v", err)
	}
}

// The stack decode is strict, so a top-level category key this agtk does not
// know is refused as an unknown field rather than silently dropped. An agtk
// that predates a category therefore fails on a stack that lists one.
func TestParseBytes_UnknownCategoryKeyIsAnUnknownField(t *testing.T) {
	_, err := stack.ParseBytes("t.yaml", []byte("pipelines:\n  - triage\n"))
	if err == nil {
		t.Fatal("expected error for an unknown category key")
	}
	if !stack.IsKind(err, stack.ErrUnknownField) {
		t.Errorf("error kind != unknown_field: %v", err)
	}
}

func TestParseBytes_ReviewNoteEntriesTakeEveryLayout(t *testing.T) {
	body := `review-notes:
  - git
  - ./team/comments.md
  - github.com/x/y.git/review-notes/footers.md@v1
`
	s, err := stack.ParseBytes("t.yaml", []byte(body))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	got := s.EntriesFor(definitions.CategoryReviewNote)
	if len(got) != 3 {
		t.Fatalf("EntriesFor(review-note) = %+v, want 3", got)
	}
	if got[0].Kind != stack.RefBare || got[0].Name != "git" {
		t.Errorf("review-notes[0] = %+v", got[0])
	}
	if got[1].Kind != stack.RefPath || got[1].Path != "team/comments.md" {
		t.Errorf("review-notes[1] = %+v", got[1])
	}
	if got[2].Kind != stack.RefURL || got[2].URL != "github.com/x/y.git/review-notes/footers.md" || got[2].Ref != "v1" {
		t.Errorf("review-notes[2] = %+v", got[2])
	}
}

// Review notes are flat, like every category but commands.
func TestParseBytes_NestedReviewNoteName_Rejected(t *testing.T) {
	_, err := stack.ParseBytes("t.yaml", []byte("review-notes:\n  - team/git\n"))
	if !stack.IsKind(err, stack.ErrInvalidEntry) {
		t.Fatalf("err = %v, want invalid_entry", err)
	}
	if !strings.Contains(err.Error(), "review-notes[0]") {
		t.Errorf("error does not name the review-notes list: %v", err)
	}
}

// Actions belong to an entry whose rendered form is a directory, and a review
// note renders nothing.
func TestParseBytes_ReviewNoteEntryWithActions_Rejected(t *testing.T) {
	body := "review-notes:\n  - ref: git\n    actions:\n      - copy: { from: $SOURCE/a, to: $TARGET/a }\n"
	if _, err := stack.ParseBytes("t.yaml", []byte(body)); !stack.IsKind(err, stack.ErrInvalidAction) {
		t.Errorf("err = %v, want invalid_action", err)
	}
}

// A document listing only review notes is a Stack, so a stacks directory scan
// does not pass it over.
func TestHasStackShapeCountsReviewNotesAsACategory(t *testing.T) {
	if ok, why := stack.HasStackShape(map[string]any{"review-notes": []any{"git"}}); !ok {
		t.Errorf("a review-notes-only stack was judged not a Stack: %s", why)
	}
}

// Review notes are valid in a stack only: an entry manifest names no
// definitions, and a repo's own notes live in the review's notes directory.
func TestAnEntryManifestHasNoReviewNotesList(t *testing.T) {
	if _, err := stack.ParseEntryManifestBytes(".agentic-toolkit/manifest.yaml", []byte("review-notes:\n  - git\n")); err == nil {
		t.Error("an entry manifest listing review notes was accepted")
	}
}
