package cli

import (
	"bytes"
	"strings"
	"testing"
)

// A caller with no change has no paths to match, so a note scoped to some is
// printed with its scope instead of being left out. The notes come from the
// ref, never from the working tree.
func TestTheNotesCommandPrintsEveryNoteWithItsScope(t *testing.T) {
	isolatedCache(t)
	repo := newNotesRepo(t)
	repo.write(ConfigFileName, "stacks:\n  - ./.agentic-toolkit/catalog/stacks/team.yaml\n")
	repo.write(".agentic-toolkit/catalog/stacks/team.yaml", gitNoteStackDef)
	repo.write(stackNoteFile, stackNoteBody)
	repo.write(stackInstrFile, stackInstrBody)
	repo.write("CONTEXT.md", "THE GLOSSARY\n")
	repo.write(".agentic-toolkit/code-review/notes/10-go.md", "---\npaths: [\"**/*.go\"]\ninclude: [CONTEXT.md, GONE.md]\n---\nREPO NOTE\n")
	repo.commit("base")
	repo.write(".agentic-toolkit/code-review/notes/20-draft.md", "UNCOMMITTED\n")

	var stdout, stderr bytes.Buffer
	if err := runCodeReviewNotes(&Env{WorkDir: repo.dir, Stdout: &stdout, Stderr: &stderr}, "HEAD"); err != nil {
		t.Fatal(err)
	}
	got, at := stdout.String(), 0
	for _, want := range []string{
		"# review-notes/git.md from .agentic-toolkit/catalog/stacks/team.yaml", "Applies to: every path", "STACK NOTE BODY",
		"## Included: instructions/git", "INCLUDED INSTRUCTION",
		"# .agentic-toolkit/code-review/notes/10-go.md", "Applies to: **/*.go", "REPO NOTE", "## Included: CONTEXT.md", "THE GLOSSARY",
	} {
		i := strings.Index(got[at:], want)
		if i < 0 {
			t.Fatalf("%q is missing or out of order in:\n%s", want, got)
		}
		at += i
	}
	if strings.Contains(got, "UNCOMMITTED") {
		t.Error("a note only the working tree holds was printed")
	}
	if !strings.Contains(stderr.String(), "GONE.md") {
		t.Errorf("the missing include is not reported: %q", stderr.String())
	}
}

// A note that cannot be read is an error: a caller that read on would hold the
// code to fewer notes than the repository has.
func TestTheNotesCommandFailsOnANoteItCannotRead(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"the repo's own": {".agentic-toolkit/code-review/notes/10-go.md": "---\npaths: [\n---\nNOTE\n"},
		"a stack's":      {ConfigFileName: "stacks:\n  - ./.agentic-toolkit/catalog/stacks/gone.yaml\n"},
	} {
		t.Run(name, func(t *testing.T) {
			isolatedCache(t)
			repo := newNotesRepo(t)
			for path, body := range files {
				repo.write(path, body)
			}
			repo.commit("base")
			var stdout, stderr bytes.Buffer
			if err := runCodeReviewNotes(&Env{WorkDir: repo.dir, Stdout: &stdout, Stderr: &stderr}, "HEAD"); err == nil {
				t.Errorf("no error; printed:\n%s", stdout.String())
			}
		})
	}
}
