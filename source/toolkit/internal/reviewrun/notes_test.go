package reviewrun

import (
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/review"
)

func notePath(name string) string { return review.NotesDir + "/" + name }

// prepareNotes runs Prepare and returns the plan's notes and the first
// reviewer's prompt.
func prepareNotes(t *testing.T, opts Options) (*Plan, string) {
	t.Helper()
	opts.Context = review.ContextWorktree
	plan, _, _, root, err := Prepare(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return plan, plan.Runs[0].Prompt
}

func TestARepoWithNoNotesGetsNoNotesSection(t *testing.T) {
	r := newGitRepo(t)
	r.write(review.ManifestRelPath, testManifest)
	r.write("CONTEXT.md", "a glossary nobody named\n")
	r.write("a.go", "package main\n")
	base := r.commit("base")
	r.write("a.go", "package main\n\nvar x = 1\n")
	r.commit("change")

	plan, prompt := prepareNotes(t, Options{Dir: r.dir, Base: base, Head: "HEAD"})
	if len(plan.Material.Notes) != 0 {
		t.Errorf("notes applied in a repo with none: %v", plan.Material.NotePaths())
	}
	if strings.Contains(prompt, "# Review notes") || strings.Contains(prompt, "a glossary nobody named") {
		t.Error("a repo with no notes had a document read for it")
	}
}

func TestANoteWithoutFrontMatterAppliesToEveryChange(t *testing.T) {
	r := newGitRepo(t)
	r.write(notePath("rules.md"), "Hold every change to this.\n")
	base := r.commit("base")

	notes, missing, err := readNotes(r.dir, base, RulesAt(""), []string{"anything/at/all.go"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 1 || notes[0].Body != "Hold every change to this.\n" || len(missing) != 0 {
		t.Fatalf("readNotes = %+v, missing %v", notes, missing)
	}
}

// A narrowed pass reads only its own range, but a note's scope is the whole
// change: a file the branch's earlier commits touched still brings in the note
// that names it.
func TestAScopedNoteHoldsAcrossANarrowedPass(t *testing.T) {
	r := newGitRepo(t)
	r.write(review.ManifestRelPath, testManifest)
	r.write(notePath("docs.md"), "---\npaths: [\"docs/**\"]\n---\nDOCS RULE\n")
	r.write("docs/guide.md", "old\n")
	r.write("a.go", "package main\n")
	origin := r.commit("origin")
	r.write("docs/guide.md", "new\n")
	narrowed := r.commit("docs change")
	r.write("a.go", "package main\n\nvar x = 1\n")
	r.commit("a fix")

	_, prompt := prepareNotes(t, Options{Dir: r.dir, Base: narrowed, OriginBase: origin, Head: "HEAD"})
	if !strings.Contains(prompt, "DOCS RULE") {
		t.Error("a note scoped to a path the whole change touches was dropped by a narrowed pass")
	}

	_, prompt = prepareNotes(t, Options{Dir: r.dir, Base: narrowed, Head: "HEAD"})
	if strings.Contains(prompt, "DOCS RULE") {
		t.Error("a note scoped to a path the change does not touch was applied")
	}
}

// An excluded file is not reviewed, so it does not bring in a note either.
func TestAnExcludedFileDoesNotPullANoteIn(t *testing.T) {
	r := newGitRepo(t)
	r.write(review.ManifestRelPath, testManifest+"exclude: [\"fixtures/**\"]\n")
	r.write(notePath("fixtures.md"), "---\npaths: [\"fixtures/**\"]\n---\nFIXTURE RULE\n")
	r.write("fixtures/data.txt", "old\n")
	r.write("a.go", "package main\n")
	base := r.commit("base")
	r.write("fixtures/data.txt", "new\n")
	r.write("a.go", "package main\n\nvar x = 1\n")
	r.commit("change")

	plan, _ := prepareNotes(t, Options{Dir: r.dir, Base: base, Head: "HEAD"})
	if len(plan.Material.Notes) != 0 {
		t.Errorf("an excluded file brought in %v", plan.Material.NotePaths())
	}
}

// Notes and their includes come from the origin base. What the branch or the
// working tree says instead is part of the change, never a rule it is judged
// by, and a note only the branch adds is not read at all.
func TestNotesAndIncludesAreReadAtTheOriginBase(t *testing.T) {
	r := newGitRepo(t)
	r.write(review.ManifestRelPath, testManifest)
	r.write(notePath("rules.md"), "---\ninclude: [docs/RULES.md]\n---\nBASE NOTE\n")
	r.write("docs/RULES.md", "BASE RULES\n")
	r.write("a.go", "package main\n")
	base := r.commit("base")

	r.write(notePath("rules.md"), "---\ninclude: [docs/RULES.md]\n---\nHEAD NOTE\n")
	r.write(notePath("added.md"), "HEAD-ONLY NOTE\n")
	r.write("docs/RULES.md", "HEAD RULES\n")
	r.commit("rewrite the rules")
	r.write("docs/RULES.md", "WORKTREE RULES\n")
	r.write("a.go", "package main\n\nvar x = 1\n")

	plan, prompt := prepareNotes(t, Options{Dir: r.dir, Base: base})
	section := prompt[strings.Index(prompt, "# Review notes"):strings.Index(prompt, "# The change")]
	for _, want := range []string{"BASE NOTE", "BASE RULES"} {
		if !strings.Contains(section, want) {
			t.Errorf("the notes section omits the origin base's %q", want)
		}
	}
	for _, unwanted := range []string{"HEAD NOTE", "HEAD RULES", "WORKTREE RULES", "HEAD-ONLY NOTE"} {
		if strings.Contains(section, unwanted) {
			t.Errorf("the notes section carries %q, which only the branch says", unwanted)
		}
	}
	if got := plan.Material.NotePaths(); len(got) != 1 || got[0] != notePath("rules.md") {
		t.Errorf("NotePaths() = %v", got)
	}
}

func TestAnIncludeTheOriginBaseLacksIsReported(t *testing.T) {
	r := newGitRepo(t)
	r.write(notePath("rules.md"), "---\ninclude: [docs/RULES.md, CONTEXT.md]\n---\nbody\n")
	r.write("CONTEXT.md", "glossary\n")
	base := r.commit("base")

	notes, missing, err := readNotes(r.dir, base, RulesAt(""), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 1 || len(notes[0].Includes) != 1 || notes[0].Includes[0].Path != "CONTEXT.md" {
		t.Fatalf("readNotes = %+v", notes)
	}
	if len(missing) != 1 || !strings.Contains(missing[0], "docs/RULES.md") || !strings.Contains(missing[0], notePath("rules.md")) {
		t.Errorf("missing = %v, want docs/RULES.md named with its note", missing)
	}
}

func TestAnIncludeThatIsNotARepoFileIsRefused(t *testing.T) {
	for name, inc := range map[string]string{
		"absolute":  "/etc/passwd",
		"escaping":  "../outside.md",
		"climbing":  "docs/../../outside.md",
		"directory": "docs",
	} {
		t.Run(name, func(t *testing.T) {
			r := newGitRepo(t)
			r.write(notePath("rules.md"), "---\ninclude: [\""+inc+"\"]\n---\nbody\n")
			r.write("docs/RULES.md", "rules\n")
			base := r.commit("base")

			if _, _, err := readNotes(r.dir, base, RulesAt(""), nil, nil); err == nil {
				t.Errorf("the include %q was accepted", inc)
			}
		})
	}
}

func TestAFrontMatterKeyOtherThanPathsAndIncludeIsRefused(t *testing.T) {
	r := newGitRepo(t)
	r.write(notePath("rules.md"), "---\npath: [\"docs/**\"]\n---\nbody\n")
	base := r.commit("base")

	_, _, err := readNotes(r.dir, base, RulesAt(""), nil, nil)
	if err == nil || !strings.Contains(err.Error(), notePath("rules.md")) {
		t.Errorf("a misspelt front-matter key was not refused by name: %v", err)
	}
}

func TestANoteInASubdirectoryIsNotRead(t *testing.T) {
	r := newGitRepo(t)
	r.write(notePath("nested/rules.md"), "NESTED\n")
	base := r.commit("base")

	notes, _, err := readNotes(r.dir, base, RulesAt(""), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 0 {
		t.Errorf("a note in a subdirectory was read: %+v", notes)
	}
}

func TestNotesApplyInFilenameOrder(t *testing.T) {
	r := newGitRepo(t)
	for _, name := range []string{"b.md", "10-z.md", "a.md"} {
		r.write(notePath(name), name+"\n")
	}
	r.write(notePath("not-a-note.txt"), "text\n")
	base := r.commit("base")

	notes, _, err := readNotes(r.dir, base, RulesAt(""), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, n := range notes {
		got = append(got, strings.TrimPrefix(n.Path, review.NotesDir+"/"))
	}
	if strings.Join(got, ",") != "10-z.md,a.md,b.md" {
		t.Errorf("notes applied in the order %v", got)
	}
}

func TestFrontMatterHoldingOnlyACommentAppliesEverywhere(t *testing.T) {
	src, err := parseNote("n.md", []byte("---\n# nothing yet\n---\nbody\n"))
	if err != nil {
		t.Fatal(err)
	}
	if src.body != "body\n" || len(src.paths) != 0 || len(src.include) != 0 {
		t.Errorf("parseNote = %+v", src)
	}
}

func TestFrontMatterHoldingOnlyABlankLineAppliesEverywhere(t *testing.T) {
	src, err := parseNote("n.md", []byte("---\n\n---\nbody\n"))
	if err != nil {
		t.Fatal(err)
	}
	if src.body != "body\n" || len(src.paths) != 0 || len(src.include) != 0 {
		t.Errorf("parseNote = %+v", src)
	}
}
