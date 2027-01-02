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
