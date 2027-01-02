package tests

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
)

func reviewNoteFS(name, body string) fstest.MapFS {
	return fstest.MapFS{
		".agentic-toolkit/catalog/review-notes/" + name + ".md": &fstest.MapFile{Data: []byte(body)},
	}
}

func parseReviewNote(t *testing.T, name, body string) (*definitions.ReviewNote, error) {
	t.Helper()
	def, err := definitions.ParseInCatalog(reviewNoteFS(name, body), ".agentic-toolkit/catalog/review-notes/"+name+".md")
	if err != nil {
		return nil, err
	}
	n, ok := def.(*definitions.ReviewNote)
	if !ok {
		t.Fatalf("got %T, want *ReviewNote", def)
	}
	return n, nil
}

func TestReviewNoteIsACategoryUnderTheReviewNotesDirectory(t *testing.T) {
	if !slices.Contains(definitions.AllCategories, definitions.CategoryReviewNote) {
		t.Fatalf("CategoryReviewNote not in AllCategories: %v", definitions.AllCategories)
	}
	if got := definitions.CategoryReviewNote.CategoryDir(); got != "review-notes" {
		t.Errorf("CategoryDir() = %q, want 'review-notes'", got)
	}
	if got := definitions.CategoryFromDir("review-notes"); got != definitions.CategoryReviewNote {
		t.Errorf("CategoryFromDir('review-notes') = %q, want CategoryReviewNote", got)
	}
}

func TestAReviewNoteReadsPathsAndIncludesAndIsNamedByItsFile(t *testing.T) {
	n, err := parseReviewNote(t, "git", "---\npaths:\n  - \"**/*.go\"\ninclude:\n  - instructions/git\n  - rules/style\n---\n\nCommit subjects are conventional.\n")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if n.Category() != definitions.CategoryReviewNote {
		t.Errorf("category = %q", n.Category())
	}
	if n.Name != "git" {
		t.Errorf("name = %q, want the file's stem", n.Name)
	}
	if got := strings.Join(n.Paths, ","); got != "**/*.go" {
		t.Errorf("paths = %q", got)
	}
	if got := strings.Join(n.Include, ","); got != "instructions/git,rules/style" {
		t.Errorf("include = %q", got)
	}
	if n.Body != "Commit subjects are conventional.\n" {
		t.Errorf("body = %q, want the text after the front matter", n.Body)
	}
	if len(n.Includes) != 0 || n.StackURL != "" || n.StackSHA != "" {
		t.Errorf("a parse filled what only resolution knows: %+v", n)
	}
}

// A note without front matter applies to every review and includes nothing,
// as a repo's own note does.
func TestAReviewNoteWithoutFrontMatterIsAllBody(t *testing.T) {
	n, err := parseReviewNote(t, "plain", "Every change is reviewed against this.\n")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if n.Body != "Every change is reviewed against this.\n" || len(n.Paths) != 0 || len(n.Include) != 0 {
		t.Errorf("note = %+v", n)
	}
}

func TestAReviewNoteCanEndAtTheClosingDelimiter(t *testing.T) {
	for _, tc := range []struct{ name, text, body string }{
		{"EOF", "---\ninclude:\n  - instructions/git\n---", ""},
		{"CRLF and trailing spaces", "---\r\ninclude: [instructions/git]\r\n--- \t", ""},
		{"body", "---\ninclude: [instructions/git]\n---\n\nfirst\n\nlast\n---", "first\n\nlast\n---"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, err := parseReviewNote(t, "git", tc.text)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(n.Include, []string{"instructions/git"}) || n.Body != tc.body {
				t.Errorf("include = %q, body = %q, want [instructions/git] and %q", n.Include, n.Body, tc.body)
			}
		})
	}
}

func TestAReviewNoteNeedsAWholeClosingDelimiterLine(t *testing.T) {
	for _, end := range []string{"", "----", "---extra", " ---", "--- body"} {
		_, err := parseReviewNote(t, "git", "---\ninclude: [instructions/git]\n"+end)
		if !definitions.IsKind(err, definitions.ErrFrontmatterUnclosed) {
			t.Errorf("ending %q: got %v, want %s", end, err, definitions.ErrFrontmatterUnclosed)
		}
	}
}

func TestOnlyTheClosingDelimiterCanOmitTheNewline(t *testing.T) {
	for _, tc := range []struct{ text, body string }{{"---", "---"}, {"---\n---", ""}} {
		n, err := parseReviewNote(t, "plain", tc.text)
		if err != nil {
			t.Fatal(err)
		}
		if n.Body != tc.body {
			t.Errorf("%q: body = %q, want %q", tc.text, n.Body, tc.body)
		}
	}
}

func TestAReviewNoteParsesThroughParseFile(t *testing.T) {
	fsys := fstest.MapFS{"comments.md": &fstest.MapFile{Data: []byte("---\ninclude: [instructions/comments]\n---\nbody\n")}}
	def, err := definitions.ParseFile(fsys, definitions.CategoryReviewNote, "comments.md")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if def.GetCommon().Name != "comments" {
		t.Errorf("name = %q", def.GetCommon().Name)
	}
}

// The front matter is decoded strictly, and none of Common's keys is a review
// note's: a key nothing reads is a rule the stack believes it wrote.
func TestAReviewNoteRefusesEveryKeyButPathsAndInclude(t *testing.T) {
	for _, key := range []string{"description: x", "name: git", "tags: [a]", "requires: [instructions/git]", "path: [\"*.go\"]"} {
		t.Run(key, func(t *testing.T) {
			_, err := parseReviewNote(t, "git", "---\n"+key+"\n---\nbody\n")
			if !definitions.IsKind(err, definitions.ErrUnknownField) {
				t.Errorf("err = %v, want %s", err, definitions.ErrUnknownField)
			}
		})
	}
}

func TestAReviewNoteRefusesAnIncludeThatIsNotAnInstructionOrARule(t *testing.T) {
	for _, inc := range []string{
		"skills/git",
		"instructions",
		"instructions/",
		"instructions/team/git",
		"instructions/..",
		"docs/CONTRIBUTING.md",
		"./instructions/git",
		"instruction/git",
	} {
		t.Run(inc, func(t *testing.T) {
			_, err := parseReviewNote(t, "git", "---\ninclude:\n  - \""+inc+"\"\n---\nbody\n")
			if !definitions.IsKind(err, definitions.ErrReviewNoteInclude) {
				t.Fatalf("err = %v, want %s", err, definitions.ErrReviewNoteInclude)
			}
			if !strings.Contains(err.Error(), "review-notes/git.md") || !strings.Contains(err.Error(), inc) {
				t.Errorf("the error does not name the note and the include: %v", err)
			}
		})
	}
}

func TestParseReviewNoteIncludeNamesTheCategoryAndTheDefinition(t *testing.T) {
	for inc, want := range map[string]struct {
		cat  definitions.Category
		name string
	}{
		"instructions/git": {definitions.CategoryInstruction, "git"},
		"rules/style":      {definitions.CategoryRule, "style"},
	} {
		cat, name, err := definitions.ParseReviewNoteInclude(inc)
		if err != nil || cat != want.cat || name != want.name {
			t.Errorf("ParseReviewNoteInclude(%q) = (%q, %q, %v), want (%q, %q)", inc, cat, name, err, want.cat, want.name)
		}
	}
}

// An include that names no instruction or rule names no category and no
// definition, so a caller that reads past the error resolves nothing.
func TestParseReviewNoteIncludeNamesNothingForAMalformedInclude(t *testing.T) {
	for _, inc := range []string{
		"instructions",
		"instructions/",
		"skills/tidy",
		"instructions/team/git",
		"rules/..",
	} {
		cat, name, err := definitions.ParseReviewNoteInclude(inc)
		if err == nil {
			t.Errorf("ParseReviewNoteInclude(%q) = (%q, %q), want an error", inc, cat, name)
			continue
		}
		if cat != "" || name != "" {
			t.Errorf("ParseReviewNoteInclude(%q) = (%q, %q, %v), want no category and no name", inc, cat, name, err)
		}
	}
}

func TestAReviewNoteMustBeFlat(t *testing.T) {
	fsys := fstest.MapFS{".agentic-toolkit/catalog/review-notes/team/git.md": &fstest.MapFile{Data: []byte("body\n")}}
	if _, err := definitions.ParseInCatalog(fsys, ".agentic-toolkit/catalog/review-notes/team/git.md"); !definitions.IsKind(err, definitions.ErrInvalidName) {
		t.Errorf("err = %v, want %s", err, definitions.ErrInvalidName)
	}
}

func TestWalkCatalogFindsOnlyFlatMarkdownFilesUnderReviewNotes(t *testing.T) {
	dir := definitions.DefinitionsDir + "/review-notes/"
	fsys := fstest.MapFS{
		dir + "comments.md":   &fstest.MapFile{Data: []byte("body\n")},
		dir + "sub/nested.md": &fstest.MapFile{Data: []byte("body\n")},
		dir + "notes.txt":     &fstest.MapFile{Data: []byte("body\n")},
	}
	entries, err := definitions.WalkCatalog(fsys)
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	got := map[string]definitions.Category{}
	for _, e := range entries {
		got[e.RelPath] = e.Category
	}
	want := map[string]definitions.Category{"comments.md": definitions.CategoryReviewNote}
	if len(got) != len(want) {
		t.Fatalf("entries = %v, want %v", got, want)
	}
	for rel, cat := range want {
		if got[rel] != cat {
			t.Errorf("entry %q = %q, want %q", rel, got[rel], cat)
		}
	}
}
