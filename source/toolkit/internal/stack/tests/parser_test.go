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

// A `#` reference expands into the catalog directory of the list it sits in,
// so each category's list reaches its own directory and `extends:` reaches
// the catalog's stacks.
func TestParseBytes_CatalogReferenceExpandsIntoTheListsDirectory(t *testing.T) {
	cases := []struct {
		list string
		name string
	}{
		{"skills", "some-skill"},
		{"agents", "reviewer"},
		{"rules", "style.md"},
		{"instructions", "plan-approval.md"},
		{"commands", "git/commit.md"},
		{"hooks", "guard.yaml"},
		{"mcp", "context7.yaml"},
		{"settings", "model.yaml"},
		{"workflows", "triage.yaml"},
		{"extends", "default.yaml"},
	}
	for _, tc := range cases {
		t.Run(tc.list, func(t *testing.T) {
			body := tc.list + ":\n  - github.com/owner/repo.git#" + tc.name + "@v1.2\n"
			s, err := stack.ParseBytes("t.yaml", []byte(body))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			dir := tc.list
			var kind stack.RefKind
			var url, ref string
			if tc.list == "extends" {
				dir = "stacks"
				kind, url, ref = s.Extends[0].Kind, s.Extends[0].URL, s.Extends[0].Ref
			} else {
				got := s.EntriesFor(definitions.CategoryFromDir(tc.list))
				if len(got) != 1 {
					t.Fatalf("%s = %+v", tc.list, got)
				}
				kind, url, ref = got[0].Kind, got[0].URL, got[0].Ref
			}
			want := "github.com/owner/repo.git/" + definitions.DefinitionsDir + "/" + dir + "/" + tc.name
			if kind != stack.RefURL || url != want || ref != "v1.2" {
				t.Errorf("= (%v, %q, %q), want (RefURL, %q, %q)", kind, url, ref, want, "v1.2")
			}
		})
	}
}

// The entry manifest's `stacks:` is a stack list, so its `#` reaches the
// catalog's stacks directory.
func TestParseEntryManifest_CatalogReferenceInStacksReachesTheCatalogsStacks(t *testing.T) {
	m, err := stack.ParseEntryManifestBytes("manifest.yaml", []byte("stacks:\n  - github.com/owner/repo.git#default.yaml@main\n"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got := m.Stacks[0]
	want := "github.com/owner/repo.git/" + definitions.DefinitionsDir + "/stacks/default.yaml"
	if got.Kind != stack.RefURL || got.URL != want || got.Ref != "main" {
		t.Errorf("stacks[0] = %+v, want URL %q at ref main", got, want)
	}
}

// The short and the long form parse to the same URL and ref, which is what
// makes them one stack identifier and one pin.
func TestParseExtendsRef_ShortAndLongFormAreOneReference(t *testing.T) {
	short, err := stack.ParseExtendsRef("github.com/owner/repo.git#default.yaml@main")
	if err != nil {
		t.Fatalf("short form: %v", err)
	}
	long, err := stack.ParseExtendsRef("github.com/owner/repo.git/.agentic-toolkit/catalog/stacks/default.yaml@main")
	if err != nil {
		t.Fatalf("long form: %v", err)
	}
	if short.URL != long.URL || short.Ref != long.Ref || short.Kind != long.Kind {
		t.Errorf("short = %+v, long = %+v", short, long)
	}
}

// `@ref` is split off before `#` is read, so it is the last part of an
// entry: a ref that contains `#` stays the ref, and an `@ref` written before
// the `#` leaves a repository with nothing in it.
func TestParseEntryRef_RefStaysLast(t *testing.T) {
	got, err := stack.ParseEntryRef("github.com/owner/repo.git#foo@feature#1", definitions.CategorySkill)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.URL != "github.com/owner/repo.git/.agentic-toolkit/catalog/skills/foo" || got.Ref != "feature#1" {
		t.Errorf("= %+v", got)
	}

	_, err = stack.ParseEntryRef("github.com/owner/repo.git@v1#foo", definitions.CategorySkill)
	if err == nil || !strings.Contains(err.Error(), ".git#<name>") {
		t.Errorf("a ref before the # should be refused naming the # form, got %v", err)
	}
}

// Every refusal names the `#` spelling, so the person who wrote a repository
// and nothing in it, or a `#` without `.git`, sees the form that works.
func TestParseBytes_MalformedCatalogReferencesAreRefusedNamingTheForm(t *testing.T) {
	cases := map[string]string{
		"repository alone":             "github.com/owner/repo.git",
		"repository alone at a ref":    "github.com/owner/repo.git@v1",
		"hash without .git":            "github.com/owner/repo#x",
		"hash without .git, any host":  "git.example.com/owner/repo#x",
		"hash and nothing after":       "github.com/owner/repo.git#",
		"hash and only a ref":          "github.com/owner/repo.git#@v1",
		"two hashes":                   "github.com/owner/repo.git#a#b",
		"hash after a doubled .git":    "github.com/owner/repo.git.git#x",
		"hash with no repository":      ".git#x",
		"hash on a bare name":          "foo#bar",
		"nested name outside commands": "github.com/owner/repo.git#a/b",
		"climbing name":                "github.com/owner/repo.git#..",
	}
	for _, list := range []string{"skills", "extends"} {
		for name, entry := range cases {
			t.Run(list+"/"+name, func(t *testing.T) {
				_, err := stack.ParseBytes("t.yaml", []byte(list+":\n  - \""+entry+"\"\n"))
				if err == nil {
					t.Fatalf("expected %q to be refused", entry)
				}
				if list == "skills" && !stack.IsKind(err, stack.ErrInvalidEntry) {
					t.Errorf("error kind != invalid_entry: %v", err)
				}
				if list == "extends" && !stack.IsKind(err, stack.ErrInvalidExtends) {
					t.Errorf("error kind != invalid_extends: %v", err)
				}
				if name == "nested name outside commands" || name == "climbing name" {
					return
				}
				if !strings.Contains(err.Error(), "<repo>.git#<name>") {
					t.Errorf("error does not name the # form: %v", err)
				}
			})
		}
	}
}

// A bare name that contains `#` or ends in `.git` has the shape of a
// repository reference, so it is refused naming the catalog form rather than
// looked up under the stack's root.
func TestParseEntryRef_BareNameWithHashOrGitSuffixIsRefused(t *testing.T) {
	cases := []struct {
		raw string
		cat definitions.Category
	}{
		{"c#-helper", definitions.CategorySkill},
		{"foo.git", definitions.CategorySkill},
		{"c#-helper", definitions.CategoryCommand},
		{"foo.git", definitions.CategoryCommand},
		{"lang/c#.md", definitions.CategoryCommand},
		{"lang/foo.git", definitions.CategoryCommand},
	}
	for _, c := range cases {
		t.Run(string(c.cat)+"/"+c.raw, func(t *testing.T) {
			got, err := stack.ParseEntryRef(c.raw, c.cat)
			if err == nil {
				t.Fatalf("%q should be refused, got %+v", c.raw, got)
			}
			if !strings.Contains(err.Error(), "<repo>.git#<name>") {
				t.Errorf("error does not name the # form: %v", err)
			}
		})
	}
}

// A local path and a long form with `.git/` before its `#` take the `#` as
// part of the path, since a directory or file name may contain one; only an
// entry that is neither reads `#` as the catalog mark.
func TestParse_HashInALocalPathOrLongFormIsPartOfThePath(t *testing.T) {
	const local = "./vendor/repo#x"
	const long = "github.com/owner/repo.git/skills/a#b@v1"
	const longURL = "github.com/owner/repo.git/skills/a#b"

	entry, err := stack.ParseEntryRef(local, definitions.CategorySkill)
	if err != nil {
		t.Fatalf("entry %q: %v", local, err)
	}
	if entry.Kind != stack.RefPath || entry.Path != "vendor/repo#x" {
		t.Errorf("entry %q parsed to %+v", local, entry)
	}
	ext, err := stack.ParseExtendsRef(local)
	if err != nil {
		t.Fatalf("extends %q: %v", local, err)
	}
	if ext.Kind != stack.RefPath || ext.Path != "vendor/repo#x" {
		t.Errorf("extends %q parsed to %+v", local, ext)
	}

	entry, err = stack.ParseEntryRef(long, definitions.CategorySkill)
	if err != nil {
		t.Fatalf("entry %q: %v", long, err)
	}
	if entry.Kind != stack.RefURL || entry.URL != longURL || entry.Ref != "v1" {
		t.Errorf("entry %q parsed to %+v", long, entry)
	}
	ext, err = stack.ParseExtendsRef(long)
	if err != nil {
		t.Fatalf("extends %q: %v", long, err)
	}
	if ext.Kind != stack.RefURL || ext.URL != longURL || ext.Ref != "v1" {
		t.Errorf("extends %q parsed to %+v", long, ext)
	}
}

// A `#` after a provider repository without `.git` is refused rather than
// read through the provider shorthand as a repository whose name has a `#`.
func TestParse_HashAfterAProviderRepositoryWithoutGitIsRefused(t *testing.T) {
	const raw = "github.com/owner/repo#x"
	if got, err := stack.ParseEntryRef(raw, definitions.CategorySkill); err == nil {
		t.Errorf("entry %q should be refused, got %+v", raw, got)
	}
	if got, err := stack.ParseExtendsRef(raw); err == nil {
		t.Errorf("extends %q should be refused, got %+v", raw, got)
	}
}

// YAML reads ` #` as the start of a comment, so `repo.git #x` reaches the
// parser as `repo.git` and is refused rather than read as the repository.
func TestParseBytes_SpacedCatalogReferenceIsRefused(t *testing.T) {
	for _, body := range []string{
		"skills:\n  - github.com/owner/repo.git #foo\n",
		"extends:\n  - github.com/owner/repo.git #default.yaml\n",
	} {
		_, err := stack.ParseBytes("t.yaml", []byte(body))
		if err == nil {
			t.Fatalf("expected %q to be refused", body)
		}
		if !strings.Contains(err.Error(), "<repo>.git#<name>") {
			t.Errorf("error does not name the # form: %v", err)
		}
	}
	_, err := stack.ParseEntryManifestBytes("manifest.yaml", []byte("stacks:\n  - github.com/owner/repo.git #default.yaml\n"))
	if err == nil || !strings.Contains(err.Error(), "<repo>.git#<name>") {
		t.Errorf("entry manifest stacks: expected a refusal naming the # form, got %v", err)
	}
}

// No input produces a repository URL ending in `.git.git`: the provider
// shorthand does not append `.git` to a repo segment that already has it.
func TestParseEntryRef_NoInputProducesDoubleGit(t *testing.T) {
	for _, raw := range []string{
		"github.com/owner/repo.git",
		"github.com/owner/repo.git@v1",
		"bitbucket.org/team/proj.git",
		"github.com/owner/repo.git.git/skills/x",
		"github.com/owner/repo.git.git#x",
	} {
		got, err := stack.ParseEntryRef(raw, definitions.CategorySkill)
		if err == nil && strings.Contains(got.URL, ".git.git") {
			t.Errorf("%q parsed to %q", raw, got.URL)
		}
		if err == nil {
			t.Errorf("%q should be refused, got %+v", raw, got)
		}
		ext, err := stack.ParseExtendsRef(raw)
		if err == nil {
			t.Errorf("extends %q should be refused, got %+v", raw, ext)
		}
	}
}

// Every refusal returns the zero reference beside its error, so a caller that
// drops the error holds nothing that names a source to resolve.
func TestParse_RefusedEntriesReturnTheZeroReference(t *testing.T) {
	cases := []struct {
		raw string
		cat definitions.Category
	}{
		{"github.com/owner/repo.git", definitions.CategorySkill},
		{"github.com/owner/repo.git@v1", definitions.CategorySkill},
		{"github.com/owner/repo#x", definitions.CategorySkill},
		{"owner/repo#x", definitions.CategorySkill},
		{"foo#bar", definitions.CategorySkill},
		{".git#x", definitions.CategorySkill},
		{"github.com/.git#x", definitions.CategorySkill},
		{"github.com/owner/repo.git#", definitions.CategorySkill},
		{"github.com/owner/repo.git#@v1", definitions.CategorySkill},
		{"github.com/owner/repo.git#a#b", definitions.CategorySkill},
		{"github.com/owner/repo.git.git#x", definitions.CategorySkill},
		{"github.com/owner/repo.git#a/b", definitions.CategorySkill},
		{"github.com/owner/repo.git#..", definitions.CategorySkill},
		{"github.com/owner/repo.git#a//b", definitions.CategoryCommand},
		{"github.com/owner/repo.git#a/..", definitions.CategoryCommand},
		{"github.com/owner/repo.git.git/skills/x", definitions.CategorySkill},
		{"@v1.git/skills/x", definitions.CategorySkill},
		{"./", definitions.CategorySkill},
	}
	for _, c := range cases {
		t.Run(string(c.cat)+"/"+c.raw, func(t *testing.T) {
			entry, err := stack.ParseEntryRef(c.raw, c.cat)
			if err == nil {
				t.Errorf("entry %q should be refused, got %+v", c.raw, entry)
			}
			if !reflect.DeepEqual(entry, stack.EntryRef{}) {
				t.Errorf("entry %q refused with %+v, want the zero EntryRef", c.raw, entry)
			}
			ext, err := stack.ParseExtendsRef(c.raw)
			if err == nil {
				t.Errorf("extends %q should be refused, got %+v", c.raw, ext)
			}
			if !reflect.DeepEqual(ext, stack.ExtendsRef{}) {
				t.Errorf("extends %q refused with %+v, want the zero ExtendsRef", c.raw, ext)
			}
		})
	}
}

// A path entry that cleans to the current directory names nothing, so it is
// refused rather than read as the directory the stack sits in.
func TestParse_PathThatCleansToNothingIsRefused(t *testing.T) {
	for _, raw := range []string{"./", "./.", "./a/.."} {
		entry, err := stack.ParseEntryRef(raw, definitions.CategorySkill)
		if err == nil || !strings.Contains(err.Error(), "resolves to empty") {
			t.Errorf("entry %q: want a refusal saying it resolves to empty, got %+v, %v", raw, entry, err)
		}
		ext, err := stack.ParseExtendsRef(raw)
		if err == nil || !strings.Contains(err.Error(), "resolves to empty") {
			t.Errorf("extends %q: want a refusal saying it resolves to empty, got %+v, %v", raw, ext, err)
		}
	}
}

// A long-form entry with nothing before its `@<ref>` has no repository URL,
// even though `.git/` appears in what follows the `@`.
func TestParse_URLWithNothingBeforeItsRefIsRefused(t *testing.T) {
	const raw = "@v1.git/skills/x"
	entry, err := stack.ParseEntryRef(raw, definitions.CategorySkill)
	if err == nil || !strings.Contains(err.Error(), "empty url") {
		t.Errorf("entry %q: want a refusal naming the empty url, got %+v, %v", raw, entry, err)
	}
	ext, err := stack.ParseExtendsRef(raw)
	if err == nil || !strings.Contains(err.Error(), "empty url") {
		t.Errorf("extends %q: want a refusal naming the empty url, got %+v, %v", raw, ext, err)
	}
}

// An extends entry shaped like a URL on a host whose boundary cannot be
// inferred is refused with the corrected form; one that is not URL-shaped is
// refused as a bare name, with no suggestion.
func TestParseExtendsRef_OnlyAURLShapedEntryGetsACorrectedForm(t *testing.T) {
	_, err := stack.ParseExtendsRef("gitlab.com/group/repo/stacks/x.yaml")
	if err == nil {
		t.Fatal("a URL-shaped extends entry without .git/ should be refused")
	}
	if msg := err.Error(); !strings.Contains(msg, "looks like a URL") || !strings.Contains(msg, `"gitlab.com/group/repo.git/stacks/x.yaml"`) {
		t.Errorf("refusal should suggest the .git/ form: %v", err)
	}

	_, err = stack.ParseExtendsRef("default.yaml")
	if err == nil {
		t.Fatal("a bare name in extends should be refused")
	}
	if msg := err.Error(); strings.Contains(msg, "looks like a URL") || !strings.Contains(msg, "<repo>.git#<name>") {
		t.Errorf("refusal of a bare name should name the accepted forms without a URL suggestion: %v", err)
	}
}

// A bare name and a local path are read as exactly that, with no URL or ref.
func TestParseEntryRef_BareNameAndLocalPathCarryNoURL(t *testing.T) {
	bare, err := stack.ParseEntryRef("foo", definitions.CategorySkill)
	if err != nil {
		t.Fatalf("bare name: %v", err)
	}
	if want := (stack.EntryRef{Raw: "foo", Kind: stack.RefBare, Name: "foo"}); !reflect.DeepEqual(bare, want) {
		t.Errorf("bare name = %+v, want %+v", bare, want)
	}
	local, err := stack.ParseEntryRef("./skills/foo", definitions.CategorySkill)
	if err != nil {
		t.Fatalf("local path: %v", err)
	}
	if want := (stack.EntryRef{Raw: "./skills/foo", Kind: stack.RefPath, Path: "skills/foo"}); !reflect.DeepEqual(local, want) {
		t.Errorf("local path = %+v, want %+v", local, want)
	}
}

// A local path is a path even when it contains `.git/`, ends in `.git` or is
// shaped like a provider URL: it is never read as a repository reference.
func TestParse_LocalPathContainingGitShapesStaysAPath(t *testing.T) {
	for _, raw := range []string{"./vendor/x.git/y", "/abs/x.git/y", "./vendor/x.git"} {
		entry, err := stack.ParseEntryRef(raw, definitions.CategorySkill)
		if err != nil {
			t.Fatalf("ParseEntryRef(%q): %v", raw, err)
		}
		if entry.Kind != stack.RefPath || entry.URL != "" {
			t.Errorf("ParseEntryRef(%q) = %+v, want a local path", raw, entry)
		}
		ext, err := stack.ParseExtendsRef(raw)
		if err != nil {
			t.Fatalf("ParseExtendsRef(%q): %v", raw, err)
		}
		if ext.Kind != stack.RefPath || ext.URL != "" {
			t.Errorf("ParseExtendsRef(%q) = %+v, want a local path", raw, ext)
		}
	}
}

// A repository URL that itself ends in `.git.git` is refused with a message
// that names the doubled suffix, not as some other shape.
func TestParse_DoubledGitSuffixInALongFormURLIsNamed(t *testing.T) {
	const raw = "github.com/owner/repo.git.git/skills/x"
	_, entryErr := stack.ParseEntryRef(raw, definitions.CategorySkill)
	_, extErr := stack.ParseExtendsRef(raw)
	for name, err := range map[string]error{"ParseEntryRef": entryErr, "ParseExtendsRef": extErr} {
		if err == nil {
			t.Fatalf("%s(%q) should be refused", name, raw)
		}
		if !strings.Contains(err.Error(), "names a repository ending in") {
			t.Errorf("%s refusal should name the doubled .git suffix: %v", name, err)
		}
	}
}

// The corrected form is offered only when the text before `#` is a path that
// can be completed to a repository URL, and not for a bare word.
func TestParse_HashRefusalSuggestsTheCatalogFormOnlyForAPath(t *testing.T) {
	_, err := stack.ParseEntryRef("github.com/owner/repo#x", definitions.CategorySkill)
	if err == nil || !strings.Contains(err.Error(), `Did you mean "github.com/owner/repo.git#x"?`) {
		t.Errorf("a host/owner/repo# entry should suggest the .git# form: %v", err)
	}
	_, err = stack.ParseEntryRef("foo#bar", definitions.CategorySkill)
	if err == nil {
		t.Fatal("a bare name with # should be refused")
	}
	if strings.Contains(err.Error(), "Did you mean") {
		t.Errorf("a bare word has nothing to complete: %v", err)
	}
}
