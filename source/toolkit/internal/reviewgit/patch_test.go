package reviewgit

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A submodule's diff is only the commits it names, so its code is hidden however the
// change touches it, and a file that spells a submodule's header lines is not one.
func TestPatchHidesTheCodeOfAChangedSubmodule(t *testing.T) {
	dir := t.TempDir()
	gitIn(t, dir, "init", "--quiet")
	gitIn(t, dir, "config", "user.email", "t@example.com")
	gitIn(t, dir, "config", "user.name", "t")
	one, two := strings.Repeat("1", 40), strings.Repeat("2", 40)
	pin := func(path, sha string) {
		gitIn(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+sha+","+path)
	}
	write := func(path, body string) {
		if err := os.WriteFile(filepath.Join(dir, path), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		gitIn(t, dir, "add", "--", path)
	}
	commit := func() string {
		gitIn(t, dir, "commit", "--quiet", "-m", "c")
		return gitIn(t, dir, "rev-parse", "HEAD")
	}
	header := "index 1111111..2222222 160000\nnew file mode 160000\ndeleted file mode 160000\n"
	pin("moved", one)
	pin("removed", one)
	pin("same", one)
	write("replaced", "text\n")
	write("text", header)
	base := commit()
	pin("added", one)
	pin("moved", two)
	gitIn(t, dir, "rm", "--quiet", "--cached", "removed", "replaced")
	pin("replaced", one)
	write("text", header+"more\n"+header)
	write("new", header)
	head := commit()

	patch, hidden, err := Repo{Dir: dir}.Patch(base, head)
	if want := []string{"added", "moved", "removed", "replaced"}; err != nil || !slices.Equal(hidden, want) {
		t.Errorf("hidden = %q (%v), want %q", hidden, err, want)
	}
	if want := "-Subproject commit " + one + "\n+Subproject commit " + two + "\n"; !strings.Contains(patch, want) {
		t.Errorf("the patch lacks the moved submodule's commits:\n%s", patch)
	}
}

// A Git LFS pointer's diff is only the pointer, so the file it stands for is hidden.
func TestPatchHidesTheContentsOfAChangedLFSPointer(t *testing.T) {
	dir := t.TempDir()
	gitIn(t, dir, "init", "--quiet")
	gitIn(t, dir, "config", "user.email", "t@example.com")
	gitIn(t, dir, "config", "user.name", "t")
	pointer := func(digit string) string {
		return "version https://git-lfs.github.com/spec/v1\noid sha256:" + strings.Repeat(digit, 64) + "\nsize 12\n"
	}
	write := func(path, body string) {
		if err := os.WriteFile(filepath.Join(dir, path), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		gitIn(t, dir, "add", "--", path)
	}
	commit := func() string {
		gitIn(t, dir, "commit", "--quiet", "-m", "c")
		return gitIn(t, dir, "rev-parse", "HEAD")
	}
	write("changed", pointer("1"))
	write("removed", pointer("2"))
	write("converted", "text\n")
	base := commit()
	write("added", pointer("3"))
	write("changed", pointer("4"))
	gitIn(t, dir, "rm", "--quiet", "removed")
	write("converted", pointer("5"))
	write("prose", "the oid sha256: line\n")
	head := commit()

	patch, hidden, err := Repo{Dir: dir}.Patch(base, head)
	if want := []string{"added", "changed", "converted", "removed"}; err != nil || !slices.Equal(hidden, want) {
		t.Errorf("hidden = %q (%v), want %q", hidden, err, want)
	}
	if want := "+oid sha256:" + strings.Repeat("4", 64) + "\n"; !strings.Contains(patch, want) {
		t.Errorf("the patch lacks the changed pointer:\n%s", patch)
	}
}

// A file's name can hold bytes its contents do not, and says nothing about whether they can be read.
func TestPatchShowsTextWhoseNameIsNotUTF8(t *testing.T) {
	dir := t.TempDir()
	gitIn(t, dir, "init", "--quiet")
	gitIn(t, dir, "config", "user.email", "t@example.com")
	gitIn(t, dir, "config", "user.name", "t")
	gitIn(t, dir, "config", "core.quotePath", "false")
	gitIn(t, dir, "commit", "--quiet", "--allow-empty", "-m", "c")
	base := gitIn(t, dir, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(dir, "text"), []byte("a line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Written to the index alone, since not every filesystem takes the name.
	blob := gitIn(t, dir, "hash-object", "-w", "text")
	gitIn(t, dir, "update-index", "--add", "--cacheinfo", "100644,"+blob+",caf\xe9")
	gitIn(t, dir, "commit", "--quiet", "-m", "c")

	patch, hidden, err := Repo{Dir: dir}.Patch(base, gitIn(t, dir, "rev-parse", "HEAD"))
	if err != nil || len(hidden) != 0 || !strings.Contains(patch, "b/caf\xe9\n") || !strings.Contains(patch, "+a line\n") {
		t.Errorf("hidden = %q (%v), want none and the line shown:\n%q", hidden, err, patch)
	}
}

// A file that is not readable text keeps its whole header, and the files around it
// are shown as git writes them.
func TestPatchPutsOneLineInPlaceOfContentsThatAreNotText(t *testing.T) {
	dir := t.TempDir()
	gitIn(t, dir, "init", "--quiet")
	gitIn(t, dir, "config", "user.email", "t@example.com")
	gitIn(t, dir, "config", "user.name", "t")
	gitIn(t, dir, "commit", "--quiet", "--allow-empty", "-m", "c")
	base := gitIn(t, dir, "rev-parse", "HEAD")
	blobs := map[string]string{}
	for name, body := range map[string]string{"a": "first\n", "b": "\x00\n", "c": "last"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		gitIn(t, dir, "add", "--", name)
		blobs[name] = gitIn(t, dir, "rev-parse", "--short", ":"+name)
	}
	gitIn(t, dir, "commit", "--quiet", "-m", "c")
	header := func(name string) string {
		return "diff --git a/" + name + " b/" + name + "\nnew file mode 100644\nindex 0000000.." + blobs[name] +
			"\n--- /dev/null\n+++ b/" + name + "\n"
	}
	// The bytes left out are "@@ -0,0 +1 @@\n+\x00\n".
	want := header("a") + "@@ -0,0 +1 @@\n+first\n" +
		header("b") + "Binary file: its contents are not shown (17 bytes of diff left out).\n" +
		header("c") + "@@ -0,0 +1 @@\n+last\n\\ No newline at end of file\n"

	patch, hidden, err := Repo{Dir: dir}.Patch(base, gitIn(t, dir, "rev-parse", "HEAD"))
	if err != nil || patch != want || !slices.Equal(hidden, []string{"b"}) {
		t.Errorf("hidden = %q (%v), want b alone, and the patch\n%q\nwant\n%q", hidden, err, patch, want)
	}
}

func TestPatchOfACommitNobodyHoldsIsAnErrorWithNoPatch(t *testing.T) {
	dir := t.TempDir()
	gitIn(t, dir, "init", "--quiet")
	gone := strings.Repeat("1", 40)
	if patch, hidden, err := (Repo{Dir: dir}).Patch(gone, gone); err == nil || patch != "" || hidden != nil {
		t.Errorf("patch = %q, hidden = %q, err = %v, want an error alone", patch, hidden, err)
	}
}
