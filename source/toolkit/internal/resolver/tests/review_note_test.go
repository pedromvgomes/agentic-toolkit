package tests

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/review"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

// noteIn returns the review note named name in plan, failing the test when
// there is none.
func noteIn(t *testing.T, plan *resolver.Plan, name string) (resolver.PlannedDefinition, *definitions.ReviewNote) {
	t.Helper()
	for _, d := range plan.Definitions {
		if d.Category == definitions.CategoryReviewNote && d.Name == name {
			n, ok := d.Definition.(*definitions.ReviewNote)
			if !ok {
				t.Fatalf("definition is %T, want *definitions.ReviewNote", d.Definition)
			}
			return d, n
		}
	}
	t.Fatalf("no review note %q in %+v", name, plan.Definitions)
	return resolver.PlannedDefinition{}, nil
}

func reviewNoteBody(include ...string) string {
	if len(include) == 0 {
		return "note body\n"
	}
	out := "---\ninclude:\n"
	for _, inc := range include {
		out += "  - " + inc + "\n"
	}
	return out + "---\nnote body\n"
}

func TestABareReviewNoteResolvesWithTheIncludesItsStackLists(t *testing.T) {
	plan := resolvePlan(t, map[string]string{
		"stack.yaml": stackBody(nil, map[string][]string{
			"instructions": {"git"},
			"rules":        {"style"},
			"review-notes": {"git"},
		}),
		".agentic-toolkit/catalog/instructions/git.md": "---\ndescription: Git rules.\n---\nCommit subjects are conventional.\n",
		".agentic-toolkit/catalog/rules/style.md":      "Bare rule body.\n",
		".agentic-toolkit/catalog/review-notes/git.md": reviewNoteBody("rules/style", "instructions/git"),
	})

	d, n := noteIn(t, plan, "git")
	if d.EntryPath != "git.md" || d.StackName != "local:stack.yaml" {
		t.Errorf("planned note = (entry %q, stack %q)", d.EntryPath, d.StackName)
	}
	if n.Body != "note body\n" {
		t.Errorf("body = %q", n.Body)
	}
	if len(n.Includes) != 2 {
		t.Fatalf("includes = %+v, want two", n.Includes)
	}
	style, git := n.Includes[0], n.Includes[1]
	if style.Ref != "rules/style" || style.Category != definitions.CategoryRule || style.Name != "style" || style.Body != "Bare rule body.\n" {
		t.Errorf("includes[0] = %+v, want the rule, first as the note names it", style)
	}
	if git.Ref != "instructions/git" || git.Category != definitions.CategoryInstruction || git.Body != "Commit subjects are conventional.\n" {
		t.Errorf("includes[1] = %+v, want the instruction's body without its front matter", git)
	}
}

// A review note renders nothing, but it is still the stack's to list: a note
// the stack does not list is not in the plan, whatever the catalog holds.
func TestAReviewNoteTheStackDoesNotListIsNotInThePlan(t *testing.T) {
	plan := resolvePlan(t, map[string]string{
		"stack.yaml": stackBody(nil, map[string][]string{
			"instructions": {"git"},
		}),
		".agentic-toolkit/catalog/instructions/git.md": validInstructionBody("Git"),
		".agentic-toolkit/catalog/review-notes/git.md": reviewNoteBody(),
	})
	if planHas(plan, definitions.CategoryReviewNote, "git") {
		t.Errorf("an unlisted note was resolved: %+v", plan.Definitions)
	}
}

func TestAReviewNoteIncludeTheStackDoesNotListIsAnError(t *testing.T) {
	_, err := resolveEntry(t, withEntryManifest(map[string]string{
		"stack.yaml": stackBody(nil, map[string][]string{
			"review-notes": {"git"},
		}),
		// On disk beside the note, but the stack does not list it.
		".agentic-toolkit/catalog/instructions/git.md": validInstructionBody("Git"),
		".agentic-toolkit/catalog/review-notes/git.md": reviewNoteBody("instructions/git"),
	}), newFakeProvider())
	if err == nil {
		t.Fatal("resolve succeeded with an include the stack does not list")
	}
	for _, want := range []string{`review note "git"`, `include "instructions/git"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not name %s: %v", want, err)
		}
	}
}

// A note's includes are the definitions of the stack that lists it, not of a
// stack it extends: the rule a stack publishes is what that stack lists.
func TestAReviewNoteIncludeListedOnlyByAnExtendedStackIsAnError(t *testing.T) {
	_, err := resolveEntry(t, makeMapFS(map[string]string{
		entryManifestPath: entryBody([]string{"./stacks/team.yaml"}, ""),
		"stacks/team.yaml": stackBody([]string{"./base.yaml"}, map[string][]string{
			"review-notes": {"git"},
		}),
		"stacks/base.yaml": stackBody(nil, map[string][]string{
			"instructions": {"git"},
		}),
		".agentic-toolkit/catalog/instructions/git.md": validInstructionBody("Git"),
		".agentic-toolkit/catalog/review-notes/git.md": reviewNoteBody("instructions/git"),
	}), newFakeProvider())
	if err == nil || !strings.Contains(err.Error(), `include "instructions/git"`) {
		t.Fatalf("err = %v, want the include refused", err)
	}
}

// The repo's own definitions are never consulted: one that replaces the
// included instruction in the rendered output leaves the note's include as
// the stack wrote it, so a branch cannot rewrite the rule it is reviewed
// against.
func TestAReviewNoteIncludeIgnoresTheReposOwnDefinitionOfTheSameName(t *testing.T) {
	provider := composedProvider(map[string]string{
		"stacks/base.yaml": stackBody(nil, map[string][]string{
			"instructions": {"git"},
			"review-notes": {"git"},
		}),
		".agentic-toolkit/catalog/instructions/git.md": "---\ndescription: Git.\n---\nUpstream rule.\n",
		".agentic-toolkit/catalog/review-notes/git.md": reviewNoteBody("instructions/git"),
	})
	entryFS := makeMapFS(map[string]string{
		entryManifestPath: entryBody([]string{composedStackRef}, ""),
		".agentic-toolkit/definitions/instructions/git.md": "---\ndescription: Git.\n---\nThe branch's own rule.\n",
	})

	plan, err := resolveEntry(t, entryFS, provider)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	_, n := noteIn(t, plan, "git")
	if len(n.Includes) != 1 || n.Includes[0].Body != "Upstream rule.\n" {
		t.Errorf("includes = %+v, want the stack's instruction", n.Includes)
	}
}

// A note fetched with its stack carries the stack's repository, its path and
// the commit that repository is pinned at, so a review can name where each
// stack note came from.
func TestAReviewNoteCarriesItsStacksURLAndPinnedSHA(t *testing.T) {
	provider := composedProvider(map[string]string{
		"stacks/base.yaml": stackBody(nil, map[string][]string{
			"instructions": {"git"},
			"review-notes": {"git"},
		}),
		".agentic-toolkit/catalog/instructions/git.md": validInstructionBody("Git"),
		".agentic-toolkit/catalog/review-notes/git.md": reviewNoteBody("instructions/git"),
	})
	plan, err := resolveEntry(t, makeMapFS(map[string]string{
		entryManifestPath: entryBody([]string{composedStackRef}, ""),
	}), provider)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	d, n := noteIn(t, plan, "git")
	if n.StackURL != "github.com/upstream/base.git" || n.StackPath != "stacks/base.yaml" {
		t.Errorf("stack = (%q, %q), want github.com/upstream/base.git at stacks/base.yaml", n.StackURL, n.StackPath)
	}
	if n.StackSHA != "sha:github.com/upstream/base.git@main" {
		t.Errorf("sha = %q, want the pinned commit", n.StackSHA)
	}
	if d.StackName != composedStackRef {
		t.Errorf("planned stack = %q", d.StackName)
	}
}

// A path-extended stack inside a fetched repository is pinned with it.
func TestAReviewNoteOfAPathStackInsideAFetchedRepoCarriesThatRepositorysPin(t *testing.T) {
	provider := composedProvider(map[string]string{
		"stacks/base.yaml": stackBody([]string{"./notes.yaml"}, nil),
		"stacks/notes.yaml": stackBody(nil, map[string][]string{
			"review-notes": {"plain"},
		}),
		".agentic-toolkit/catalog/review-notes/plain.md": reviewNoteBody(),
	})
	plan, err := resolveEntry(t, makeMapFS(map[string]string{
		entryManifestPath: entryBody([]string{composedStackRef}, ""),
	}), provider)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	_, n := noteIn(t, plan, "plain")
	if n.StackURL != "github.com/upstream/base.git" || n.StackPath != "stacks/notes.yaml" || n.StackSHA != "sha:github.com/upstream/base.git@main" {
		t.Errorf("stack = (%q, %q, %q)", n.StackURL, n.StackPath, n.StackSHA)
	}
}

// A stack in the consumer's own checkout has no repository to pin.
func TestAReviewNoteOfALocalStackCarriesItsPathAndNoPin(t *testing.T) {
	plan := resolvePlan(t, map[string]string{
		"stack.yaml": stackBody(nil, map[string][]string{
			"review-notes": {"plain"},
		}),
		".agentic-toolkit/catalog/review-notes/plain.md": reviewNoteBody(),
	})
	_, n := noteIn(t, plan, "plain")
	if n.StackURL != "" || n.StackSHA != "" || n.StackPath != "stack.yaml" {
		t.Errorf("stack = (%q, %q, %q), want only the local path", n.StackURL, n.StackPath, n.StackSHA)
	}
}

func TestALaterStacksReviewNoteWinsTheSameName(t *testing.T) {
	plan, err := resolveEntry(t, makeMapFS(map[string]string{
		entryManifestPath: entryBody([]string{"./stacks/team.yaml"}, ""),
		"stacks/team.yaml": stackBody([]string{"./base.yaml"}, map[string][]string{
			"review-notes": {"./team/git.md"},
		}),
		"stacks/base.yaml": stackBody(nil, map[string][]string{
			"review-notes": {"git"},
		}),
		".agentic-toolkit/catalog/review-notes/git.md": "base\n",
		"stacks/team/git.md":                           "team\n",
	}), newFakeProvider())
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if _, n := noteIn(t, plan, "git"); n.Body != "team\n" || n.StackPath != "stacks/team.yaml" {
		t.Errorf("note = (body %q, stack %q), want the importing stack's", n.Body, n.StackPath)
	}
}

// The repo's own definitions are read from the working tree, so a note there
// would let a branch rewrite its own review's rules. The error points at where
// a repo's notes belong.
func TestAReviewNoteUnderTheEntryRootIsRefusedWithThePathNotesBelongIn(t *testing.T) {
	for name, root := range map[string]string{
		"default root": "",
		"custom root":  "root: ./agentic\n",
	} {
		t.Run(name, func(t *testing.T) {
			dir := ".agentic-toolkit/definitions"
			if root != "" {
				dir = "agentic"
			}
			_, err := resolveEntry(t, makeMapFS(map[string]string{
				entryManifestPath:                 entryBody(nil, root),
				dir + "/review-notes/git.md":      reviewNoteBody(),
				dir + "/review-notes/comments.md": reviewNoteBody(),
			}), newFakeProvider())
			if err == nil {
				t.Fatal("resolve succeeded with review notes under the repo's own root")
			}
			for _, want := range []string{dir + "/review-notes/git.md", dir + "/review-notes/comments.md", review.NotesDir + "/"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the error does not name %s: %v", want, err)
				}
			}
		})
	}
}

// Only markdown is a note's layout; anything else beside it is ignored, as it
// is for every scanned category.
func TestAnEntryRootReviewNotesDirectoryHoldingNoMarkdownIsNotRefused(t *testing.T) {
	plan, err := resolveEntry(t, makeMapFS(map[string]string{
		entryManifestPath: entryBody(nil, ""),
		".agentic-toolkit/definitions/review-notes/.keep": "",
	}), newFakeProvider())
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if len(plan.Definitions) != 0 {
		t.Errorf("definitions = %+v, want none", plan.Definitions)
	}
}

// A review-notes entry under the entry root that cannot be listed fails the
// resolve: whether it holds a note is unknown, and a note there is refused.
func TestAnEntryRootReviewNotesEntryThatCannotBeListedIsAnError(t *testing.T) {
	_, err := resolveEntry(t, makeMapFS(map[string]string{
		entryManifestPath: entryBody(nil, ""),
		".agentic-toolkit/definitions/review-notes": "not a directory",
	}), newFakeProvider())
	if err == nil || !strings.Contains(err.Error(), "scanning .agentic-toolkit/definitions/review-notes") {
		t.Fatalf("err = %v, want the unlistable review-notes entry named", err)
	}
}

// A catalog is where the notes its stacks list live, so resolving it scans
// each note and fills its includes from the catalog's own Definitions.
func TestACatalogResolvesItsReviewNotesWithTheirIncludes(t *testing.T) {
	fsys := makeMapFS(map[string]string{
		"catalog/instructions/git.md": validInstructionBody("Git"),
		"catalog/review-notes/git.md": reviewNoteBody("instructions/git"),
	})
	plan, err := resolver.ResolveCatalog("catalog", fsys, newFakeProvider())
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	_, n := noteIn(t, plan, "git")
	if n.Body != "note body\n" || len(n.Includes) != 1 || n.Includes[0].Category != definitions.CategoryInstruction || n.Includes[0].Name != "git" {
		t.Errorf("note = (body %q, includes %+v), want its body and the instruction it includes", n.Body, n.Includes)
	}
}

func TestACatalogReviewNoteIncludingWhatTheCatalogLacksIsAnError(t *testing.T) {
	_, err := resolver.ResolveCatalog("catalog", makeMapFS(map[string]string{
		"catalog/review-notes/git.md": reviewNoteBody("instructions/git"),
	}), newFakeProvider())
	if err == nil {
		t.Fatal("resolve succeeded with an include the catalog does not hold")
	}
	for _, want := range []string{"catalog/review-notes", `review note "git"`, `include "instructions/git"`, "the catalog lists no"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not name %s: %v", want, err)
		}
	}
}

func TestACatalogReviewNoteWithMalformedFrontMatterIsAnError(t *testing.T) {
	_, err := resolver.ResolveCatalog("catalog", makeMapFS(map[string]string{
		"catalog/review-notes/git.md": "---\ninclude: [\n---\nnote body\n",
	}), newFakeProvider())
	if err == nil || !strings.Contains(err.Error(), "catalog/review-notes/git.md") {
		t.Fatalf("err = %v, want the malformed note named", err)
	}
}

// A stack resolved on its own carries notes too, with its own path.
func TestResolveStackResolvesAReviewNotesIncludes(t *testing.T) {
	fsys := makeMapFS(map[string]string{
		"stacks/solo.yaml": stackBody(nil, map[string][]string{
			"instructions": {"git"},
			"review-notes": {"git"},
		}),
		".agentic-toolkit/catalog/instructions/git.md": validInstructionBody("Git"),
		".agentic-toolkit/catalog/review-notes/git.md": reviewNoteBody("instructions/git"),
	})
	st, err := stack.ParseInFS(fsys, "stacks/solo.yaml")
	if err != nil {
		t.Fatalf("parse stack: %v", err)
	}
	plan, err := resolver.ResolveStack(st, fsys, "stacks/solo.yaml", newFakeProvider())
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if _, n := noteIn(t, plan, "git"); len(n.Includes) != 1 || n.StackPath != "stacks/solo.yaml" {
		t.Errorf("note = %+v", n)
	}
}

// resolveNotes parses the entry manifest in entryFS and resolves its stacks'
// review notes against provider.
func resolveNotes(t *testing.T, entryFS fs.FS, provider *fakeProvider) (*resolver.Plan, error) {
	t.Helper()
	return resolver.ResolveReviewNotes(parseEntry(t, entryFS, entryManifestPath), entryFS, provider)
}

// A stack's notes resolve without the sources a render needs and a note does
// not: the provider holds none of them, so any attempt to read one fails.
func TestResolvingReviewNotesReadsNoSourceOnlyARenderNeeds(t *testing.T) {
	plan, err := resolveNotes(t, withEntryManifest(map[string]string{
		"stack.yaml": stackBody(nil, map[string][]string{
			"skills":       {"github.com/acme/skills.git/skills/tidy@main"},
			"hooks":        {"github.com/acme/hooks.git/hooks/fmt.yaml@main"},
			"instructions": {"github.com/acme/prose.git/instructions/style.md@main", "git"},
			"review-notes": {"git"},
		}),
		".agentic-toolkit/catalog/instructions/git.md":        "---\ndescription: Git.\n---\nLocal git rule.\n",
		".agentic-toolkit/catalog/review-notes/git.md":        reviewNoteBody("instructions/git"),
		".agentic-toolkit/definitions/skills/broken/SKILL.md": "not a skill\n",
	}), newFakeProvider())
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	_, n := noteIn(t, plan, "git")
	if len(n.Includes) != 1 || n.Includes[0].Body != "Local git rule.\n" {
		t.Errorf("includes = %+v, want the stack's local instruction", n.Includes)
	}
	if len(plan.Definitions) != 1 {
		t.Errorf("definitions = %+v, want the note alone", plan.Definitions)
	}
}

// An include a stack lists by URL is read from its source, and a URL entry the
// notes do not include stays unread.
func TestResolvingReviewNotesReadsARemoteInstructionANoteIncludes(t *testing.T) {
	provider := newFakeProvider().register("github.com/acme/prose.git", "main", makeMapFS(map[string]string{
		"instructions/git.md": "---\ndescription: Git.\n---\nRemote git rule.\n",
	}))
	plan, err := resolveNotes(t, withEntryManifest(map[string]string{
		"stack.yaml": stackBody(nil, map[string][]string{
			"instructions": {
				"github.com/acme/unpinned.git/instructions/style.md@main",
				"github.com/acme/prose.git/instructions/git.md@main",
			},
			"review-notes": {"git"},
		}),
		".agentic-toolkit/catalog/review-notes/git.md": reviewNoteBody("instructions/git"),
	}), provider)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	_, n := noteIn(t, plan, "git")
	if len(n.Includes) != 1 || n.Includes[0].Body != "Remote git rule.\n" {
		t.Errorf("includes = %+v, want the remote instruction", n.Includes)
	}
}

// An include whose file is named for something else is still found by the
// name it declares.
func TestResolvingReviewNotesFindsAnIncludeByTheNameItsFileDeclares(t *testing.T) {
	plan, err := resolveNotes(t, withEntryManifest(map[string]string{
		"stack.yaml": stackBody(nil, map[string][]string{
			"rules":        {"./prose/house.md"},
			"review-notes": {"git"},
		}),
		"prose/house.md": "---\nname: style\n---\nHouse style.\n",
		".agentic-toolkit/catalog/review-notes/git.md": reviewNoteBody("rules/style"),
	}), newFakeProvider())
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if _, n := noteIn(t, plan, "git"); len(n.Includes) != 1 || n.Includes[0].Body != "House style.\n" {
		t.Errorf("includes = %+v, want the rule named style", n.Includes)
	}
}

// A later entry of one name replaces an earlier one, so a note's include is the
// body a render ships even when the earlier entry's path names the include.
func TestResolvingReviewNotesLetsALaterEntryOfTheSameNameWin(t *testing.T) {
	files := withEntryManifest(map[string]string{
		"stack.yaml": stackBody(nil, map[string][]string{
			"instructions": {"./a/git.md", "./b/house.md"},
			"review-notes": {"git"},
		}),
		"a/git.md":   "---\ndescription: A.\n---\nFirst body.\n",
		"b/house.md": "---\nname: git\ndescription: B.\n---\nSecond body.\n",
		".agentic-toolkit/catalog/review-notes/git.md": reviewNoteBody("instructions/git"),
	})
	plan, err := resolveNotes(t, files, newFakeProvider())
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	_, n := noteIn(t, plan, "git")
	if len(n.Includes) != 1 || n.Includes[0].Body != "Second body.\n" {
		t.Fatalf("includes = %+v, want the later entry's body", n.Includes)
	}
	full, err := resolveEntry(t, files, newFakeProvider())
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	_, fn := noteIn(t, full, "git")
	if len(fn.Includes) != 1 || fn.Includes[0].Body != n.Includes[0].Body {
		t.Errorf("render includes = %+v, want the same body as the review's", fn.Includes)
	}
}

// A URL entry listed after the entry that meets an include, and not named for
// it, is never read: the provider holds nothing, so reading it would fail.
func TestResolvingReviewNotesReadsNoURLEntryListedAfterAnIncludeIsMet(t *testing.T) {
	plan, err := resolveNotes(t, withEntryManifest(map[string]string{
		"stack.yaml": stackBody(nil, map[string][]string{
			"instructions": {"git", "github.com/acme/prose.git/instructions/style.md@main"},
			"review-notes": {"git"},
		}),
		".agentic-toolkit/catalog/instructions/git.md": "---\ndescription: Git.\n---\nLocal git rule.\n",
		".agentic-toolkit/catalog/review-notes/git.md": reviewNoteBody("instructions/git"),
	}), newFakeProvider())
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if _, n := noteIn(t, plan, "git"); len(n.Includes) != 1 || n.Includes[0].Body != "Local git rule.\n" {
		t.Errorf("includes = %+v, want the stack's local instruction", n.Includes)
	}
}

// unreadIncludes returns the plan's DiagUnreadInclude diagnostics.
func unreadIncludes(plan *resolver.Plan) []resolver.Diagnostic {
	var out []resolver.Diagnostic
	for _, d := range plan.Diagnostics {
		if d.Kind == resolver.DiagUnreadInclude {
			out = append(out, d)
		}
	}
	return out
}

// A URL entry listed after the entry that meets an include, and not named for
// it, could still declare the include through its `name:`. It is left unread,
// and reported once, naming the entry and the include it could replace.
func TestAnUnreadURLEntryThatCouldReplaceAMetIncludeIsReported(t *testing.T) {
	const remote = "github.com/acme/prose.git/instructions/house.md@main"
	plan, err := resolveNotes(t, withEntryManifest(map[string]string{
		"stack.yaml": stackBody(nil, map[string][]string{
			"instructions": {"git", remote},
			"review-notes": {"git"},
		}),
		".agentic-toolkit/catalog/instructions/git.md": "---\ndescription: Git.\n---\nLocal git rule.\n",
		".agentic-toolkit/catalog/review-notes/git.md": reviewNoteBody("instructions/git"),
	}), newFakeProvider())
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if _, n := noteIn(t, plan, "git"); len(n.Includes) != 1 || n.Includes[0].Body != "Local git rule.\n" {
		t.Errorf("includes = %+v, want the stack's local instruction", n.Includes)
	}
	diags := unreadIncludes(plan)
	if len(diags) != 1 {
		t.Fatalf("unread_include diagnostics = %+v, want one", diags)
	}
	d := diags[0]
	if d.Kind.String() != "unread_include" || d.Category != definitions.CategoryInstruction || d.Name != "git" {
		t.Errorf("diagnostic = %+v, want instructions/git", d)
	}
	for _, want := range []string{"instructions[1]", remote, "not read", "instructions/git"} {
		if !strings.Contains(d.Message, want) {
			t.Errorf("message %q does not name %q", d.Message, want)
		}
	}
}

// A URL entry listed before the entry that meets every include cannot replace
// it, and one named for the include is read; neither is reported.
func TestAURLEntryThatCannotReplaceAMetIncludeIsNotReported(t *testing.T) {
	provider := newFakeProvider().register("github.com/acme/prose.git", "main", makeMapFS(map[string]string{
		"instructions/git.md": "---\ndescription: Git.\n---\nRemote git rule.\n",
	}))
	for name, list := range map[string][]string{
		"listed before": {"github.com/acme/unpinned.git/instructions/house.md@main", "git"},
		"named for it":  {"git", "github.com/acme/prose.git/instructions/git.md@main"},
	} {
		t.Run(name, func(t *testing.T) {
			plan, err := resolveNotes(t, withEntryManifest(map[string]string{
				"stack.yaml": stackBody(nil, map[string][]string{
					"instructions": list,
					"review-notes": {"git"},
				}),
				".agentic-toolkit/catalog/instructions/git.md": "---\ndescription: Git.\n---\nLocal git rule.\n",
				".agentic-toolkit/catalog/review-notes/git.md": reviewNoteBody("instructions/git"),
			}), provider)
			if err != nil {
				t.Fatalf("resolve: %v", err)
			}
			if diags := unreadIncludes(plan); len(diags) != 0 {
				t.Errorf("unread_include diagnostics = %+v, want none", diags)
			}
		})
	}
}

// A URL entry named for an include replaces a local entry of that name listed
// before it, as it does in a render.
func TestResolvingReviewNotesLetsALaterURLEntryNamedForTheIncludeWin(t *testing.T) {
	provider := newFakeProvider().register("github.com/acme/prose.git", "main", makeMapFS(map[string]string{
		"instructions/git.md": "---\ndescription: Git.\n---\nRemote git rule.\n",
	}))
	files := withEntryManifest(map[string]string{
		"stack.yaml": stackBody(nil, map[string][]string{
			"instructions": {"git", "github.com/acme/prose.git/instructions/git.md@main"},
			"review-notes": {"git"},
		}),
		".agentic-toolkit/catalog/instructions/git.md": "---\ndescription: Git.\n---\nLocal git rule.\n",
		".agentic-toolkit/catalog/review-notes/git.md": reviewNoteBody("instructions/git"),
	})
	plan, err := resolveNotes(t, files, provider)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	_, n := noteIn(t, plan, "git")
	if len(n.Includes) != 1 || n.Includes[0].Body != "Remote git rule.\n" {
		t.Fatalf("includes = %+v, want the remote instruction", n.Includes)
	}
	full, err := resolveEntry(t, files, provider)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if _, fn := noteIn(t, full, "git"); len(fn.Includes) != 1 || fn.Includes[0].Body != n.Includes[0].Body {
		t.Errorf("render includes = %+v, want the same body as the review's", fn.Includes)
	}
}

// A local entry listed before the entry that meets every include cannot
// replace it, so it is never read: the file it points at is absent, and reading
// it would fail the review.
func TestResolvingReviewNotesReadsNoLocalEntryListedBeforeEveryIncludeIsMet(t *testing.T) {
	plan, err := resolveNotes(t, withEntryManifest(map[string]string{
		"stack.yaml": stackBody(nil, map[string][]string{
			"instructions": {"./absent/house.md", "git"},
			"review-notes": {"git"},
		}),
		".agentic-toolkit/catalog/instructions/git.md": "---\ndescription: Git.\n---\nLocal git rule.\n",
		".agentic-toolkit/catalog/review-notes/git.md": reviewNoteBody("instructions/git"),
	}), newFakeProvider())
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if _, n := noteIn(t, plan, "git"); len(n.Includes) != 1 || n.Includes[0].Body != "Local git rule.\n" {
		t.Errorf("includes = %+v, want the stack's local instruction", n.Includes)
	}
}

// An include met again by a later local entry is met where that later entry
// sits, so an unread URL entry between the two cannot replace it and is not
// reported.
func TestAURLEntryBeforeALaterLocalEntryMeetingTheIncludeIsNotReported(t *testing.T) {
	plan, err := resolveNotes(t, withEntryManifest(map[string]string{
		"stack.yaml": stackBody(nil, map[string][]string{
			"instructions": {"git", "github.com/acme/unpinned.git/instructions/house.md@main", "./b/house.md"},
			"review-notes": {"git"},
		}),
		".agentic-toolkit/catalog/instructions/git.md": "---\ndescription: Git.\n---\nLocal git rule.\n",
		"b/house.md": "---\nname: git\ndescription: B.\n---\nLater git rule.\n",
		".agentic-toolkit/catalog/review-notes/git.md": reviewNoteBody("instructions/git"),
	}), newFakeProvider())
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if _, n := noteIn(t, plan, "git"); len(n.Includes) != 1 || n.Includes[0].Body != "Later git rule.\n" {
		t.Errorf("includes = %+v, want the later local entry's body", n.Includes)
	}
	if diags := unreadIncludes(plan); len(diags) != 0 {
		t.Errorf("unread_include diagnostics = %+v, want none", diags)
	}
}

func TestResolvingReviewNotesStillReadsARemoteStack(t *testing.T) {
	_, err := resolveNotes(t, makeMapFS(map[string]string{
		entryManifestPath: entryBody([]string{composedStackRef}, ""),
	}), newFakeProvider())
	if err == nil || !strings.Contains(err.Error(), "github.com/upstream/base.git") {
		t.Fatalf("err = %v, want the unprovided stack named", err)
	}
}

func TestResolvingReviewNotesRefusesANoteUnderTheReposOwnRoot(t *testing.T) {
	_, err := resolveNotes(t, makeMapFS(map[string]string{
		entryManifestPath: entryBody(nil, ""),
		".agentic-toolkit/definitions/review-notes/git.md": reviewNoteBody(),
	}), newFakeProvider())
	if err == nil || !strings.Contains(err.Error(), review.NotesDir+"/") {
		t.Fatalf("err = %v, want the note refused", err)
	}
}

func TestResolvingReviewNotesRefusesAnIncludeTheStackDoesNotList(t *testing.T) {
	_, err := resolveNotes(t, withEntryManifest(map[string]string{
		"stack.yaml": stackBody(nil, map[string][]string{
			"instructions": {"github.com/acme/prose.git/instructions/other.md@main"},
			"review-notes": {"git"},
		}),
		".agentic-toolkit/catalog/instructions/git.md": validInstructionBody("Git"),
		".agentic-toolkit/catalog/review-notes/git.md": reviewNoteBody("instructions/git"),
	}), newFakeProvider().register("github.com/acme/prose.git", "main", makeMapFS(map[string]string{
		"instructions/other.md": validInstructionBody("Other"),
	})))
	if err == nil || !strings.Contains(err.Error(), `include "instructions/git"`) {
		t.Fatalf("err = %v, want the include refused", err)
	}
}
