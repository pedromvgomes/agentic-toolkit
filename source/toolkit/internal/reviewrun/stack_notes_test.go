package reviewrun

import (
	"bytes"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/review"
)

var remoteStack = NoteStack{
	URL:  "github.com/acme/stacks",
	Path: ".agentic-toolkit/catalog/stacks/base.yaml",
	SHA:  "0123456789abcdef0123456789abcdef01234567",
}

func stackNote(name, body string, paths ...string) StackNote {
	return StackNote{Name: name, Body: body, Paths: paths, Stack: remoteStack}
}

func noteNames(notes []Note) []string {
	var out []string
	for _, n := range notes {
		out = append(out, n.Name)
	}
	return out
}

func TestStackNotesComeBeforeTheReposOwnInNameOrder(t *testing.T) {
	r := newGitRepo(t)
	r.write(notePath("a-repo.md"), "REPO RULE\n")
	base := r.commit("base")

	notes, _, err := readNotes(r.dir, base, RulesAt(""), nil, []StackNote{
		stackNote("zeta", "ZETA\n"),
		stackNote("alpha", "ALPHA\n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(noteNames(notes), ","); got != "alpha,zeta,a-repo" {
		t.Errorf("notes applied in the order %s", got)
	}
	if notes[0].Stack == nil || notes[2].Stack != nil {
		t.Errorf("a note's stack was not recorded as where it came from: %+v", notes)
	}
}

// Two Stacks can each ship a note of the same name; ordering by name leaves
// them in the order the Stacks listed them.
func TestStackNotesOfOneNameKeepTheirListedOrder(t *testing.T) {
	r := newGitRepo(t)
	r.write(notePath("a-repo.md"), "REPO RULE\n")
	base := r.commit("base")

	notes, _, err := readNotes(r.dir, base, RulesAt(""), nil, []StackNote{
		stackNote("shared", "FIRST\n"),
		stackNote("shared", "SECOND\n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	var bodies []string
	for _, n := range notes {
		if n.Name == "shared" {
			bodies = append(bodies, n.Body)
		}
	}
	if got := strings.Join(bodies, ""); got != "FIRST\nSECOND\n" {
		t.Errorf("notes named alike applied in the order %q", got)
	}
}

// A repo that disagrees with a Stack's rule writes its own note of that name.
// Its scope narrows the repo's rule; it does not bring the Stack's back
// wherever the repo's does not reach.
func TestARepoNoteReplacesAStackNoteOfItsNameEvenWhereItDoesNotApply(t *testing.T) {
	r := newGitRepo(t)
	r.write(notePath("git.md"), "---\npaths: [\"docs/**\"]\n---\nREPO GIT\n")
	base := r.commit("base")

	notes, _, err := readNotes(r.dir, base, RulesAt(""), []string{"a.go"}, []StackNote{stackNote("git", "STACK GIT\n")})
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 0 {
		t.Errorf("the stack's note survived a repo note of its name: %+v", notes)
	}

	notes, _, err = readNotes(r.dir, base, RulesAt(""), []string{"docs/x.md"}, []StackNote{stackNote("git", "STACK GIT\n")})
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 1 || notes[0].Body != "REPO GIT\n" || notes[0].Stack != nil {
		t.Errorf("readNotes = %+v, want the repo's note alone", notes)
	}
}

func TestAScopedStackNoteReachesOnlyAChangeTouchingItsPaths(t *testing.T) {
	r := newGitRepo(t)
	base := r.commit("base")
	scoped := []StackNote{stackNote("docs", "DOCS\n", "docs/**")}

	notes, _, err := readNotes(r.dir, base, RulesAt(""), []string{"a.go"}, scoped)
	if err != nil || len(notes) != 0 {
		t.Errorf("readNotes = %+v, %v; a scoped note reached a change outside its paths", notes, err)
	}
	notes, _, err = readNotes(r.dir, base, RulesAt(""), []string{"docs/guide.md"}, scoped)
	if err != nil || len(notes) != 1 {
		t.Errorf("readNotes = %+v, %v; a scoped note missed a change touching its paths", notes, err)
	}
}

// The reviewers are given a Stack's note with its includes beneath it, and the
// plan names the Stack and the commit it was read at.
func TestAStackNoteReachesThePromptAndThePlanNamesItsStack(t *testing.T) {
	r := newGitRepo(t)
	r.write(review.ManifestRelPath, testManifest)
	r.write(notePath("repo.md"), "REPO RULE\n")
	r.write("a.go", "package main\n")
	base := r.commit("base")
	r.write("a.go", "package main\n\nvar x = 1\n")
	r.commit("change")

	note := stackNote("git", "STACK NOTE BODY\n")
	note.Includes = []NoteInclude{{Path: "instructions/git", Body: "INCLUDED INSTRUCTION\n"}}
	plan, prompt := prepareNotes(t, Options{Dir: r.dir, Base: base, Head: "HEAD", StackNotes: []StackNote{note}})

	section := prompt[strings.Index(prompt, "# Review notes"):strings.Index(prompt, "# The change")]
	stackAt := strings.Index(section, "STACK NOTE BODY")
	includeAt := strings.Index(section, "INCLUDED INSTRUCTION")
	repoAt := strings.Index(section, "REPO RULE")
	if stackAt < 0 || includeAt < stackAt || repoAt < includeAt {
		t.Errorf("the notes section does not give the stack's note and its include before the repo's:\n%s", section)
	}

	wantPath := "review-notes/git.md from github.com/acme/stacks/.agentic-toolkit/catalog/stacks/base.yaml@0123456789ab"
	applied := plan.Material.AppliedStackNotes()
	if len(applied) != 1 || applied[0].Name != "git" || applied[0].Path != wantPath || applied[0].Stack != remoteStack {
		t.Errorf("AppliedStackNotes() = %+v", applied)
	}

	var out bytes.Buffer
	RenderPlan(&out, plan)
	want := "stack:    git from github.com/acme/stacks .agentic-toolkit/catalog/stacks/base.yaml at " + remoteStack.SHA
	if !strings.Contains(out.String(), want) {
		t.Errorf("the dry run does not name the note's stack and pinned commit:\n%s", out.String())
	}
}

func TestAStackInTheReposOwnTreeIsNamedByItsPathAtTheOriginBase(t *testing.T) {
	local := NoteStack{Path: ".agentic-toolkit/catalog/stacks/team.yaml"}
	n := StackNote{Name: "git", Stack: local}
	if got := n.label(); got != "review-notes/git.md from .agentic-toolkit/catalog/stacks/team.yaml" {
		t.Errorf("label() = %q", got)
	}
	if got := describeStack(local, RulesAt("")); got != ".agentic-toolkit/catalog/stacks/team.yaml at the origin base" {
		t.Errorf("describeStack() = %q", got)
	}
}

// A source pinned whole, with no in-repo path, is named by its repository and
// commit alone.
func TestAStackAtARepositorysRootIsNamedByItsRepositoryAndCommit(t *testing.T) {
	atRoot := NoteStack{URL: "github.com/acme/stacks", SHA: remoteStack.SHA}
	if got := describeStack(atRoot, RulesAt("")); got != "github.com/acme/stacks at "+remoteStack.SHA {
		t.Errorf("describeStack() = %q", got)
	}
	n := StackNote{Name: "git", Stack: atRoot}
	if got := n.label(); got != "review-notes/git.md from github.com/acme/stacks@0123456789ab" {
		t.Errorf("label() = %q", got)
	}
}
