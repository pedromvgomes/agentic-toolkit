package tests

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/pedromvgomes/agentic-toolkit/internal/linkfs"
)

const secret = "BYTES OUTSIDE THE TREE"

// tree builds a directory holding files and links, each link at its path
// pointing at its target verbatim, and returns it. It skips the test when the
// filesystem cannot create symbolic links.
func tree(t *testing.T, files, links map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, body := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for rel, target := range links {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, full); err != nil {
			t.Skipf("this filesystem does not do symlinks: %v", err)
		}
	}
	return root
}

// outsideFile is a file outside every tree, standing in for a credential such
// as ~/.ssh/id_ed25519.
func outsideFile(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "id_ed25519")
	if err := os.WriteFile(p, []byte(secret), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func requireResolves(t *testing.T, root, name, want string) {
	t.Helper()
	got, info, err := linkfs.Resolve(os.DirFS(root), name)
	if err != nil {
		t.Fatalf("Resolve(%s): %v", name, err)
	}
	if got != want {
		t.Errorf("Resolve(%s) = %q, want %q", name, got, want)
	}
	if !info.Mode().IsRegular() {
		t.Errorf("Resolve(%s) reports %v, want a regular file", name, info.Mode())
	}
}

func requireRefused(t *testing.T, root, name, why string) {
	t.Helper()
	got, info, err := linkfs.Resolve(os.DirFS(root), name)
	if err == nil {
		t.Fatalf("Resolve(%s) = %q, %v; want a refusal", name, got, info)
	}
	if got != "" || info != nil {
		t.Errorf("Resolve(%s) returned %q, %v beside an error", name, got, info)
	}
	if why != "" && !strings.Contains(err.Error(), why) {
		t.Errorf("Resolve(%s) error %q does not say %q", name, err, why)
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("Resolve(%s) error carries the target's bytes: %v", name, err)
	}
}

func TestARelativeLinkToASiblingFileResolvesToThatFile(t *testing.T) {
	root := tree(t,
		map[string]string{"skills/a/references/findings.md": "shared"},
		map[string]string{"skills/b/references/findings.md": "../../a/references/findings.md"})
	requireResolves(t, root, "skills/b/references/findings.md", "skills/a/references/findings.md")
}

func TestANameWithNoLinkResolvesToItself(t *testing.T) {
	root := tree(t, map[string]string{"skills/a/SKILL.md": "x"}, nil)
	requireResolves(t, root, "skills/a/SKILL.md", "skills/a/SKILL.md")
	got, info, err := linkfs.Resolve(os.DirFS(root), "skills/a")
	if err != nil || got != "skills/a" || !info.IsDir() {
		t.Errorf("Resolve(skills/a) = %q, %v, %v; want the directory itself", got, info, err)
	}
}

func TestALinkWithAnAbsoluteTargetIsRefused(t *testing.T) {
	root := tree(t, nil, map[string]string{"skills/a/notes.txt": outsideFile(t)})
	requireRefused(t, root, "skills/a/notes.txt", "absolute")
}

func TestALinkThatLeavesTheTreeIsRefused(t *testing.T) {
	outside := outsideFile(t)
	root := tree(t, nil, map[string]string{"skills/a/up.txt": "../../../x"})
	rel, err := filepath.Rel(filepath.Join(root, "skills", "a"), outside)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(rel, filepath.Join(root, "skills", "a", "notes.txt")); err != nil {
		t.Fatal(err)
	}
	requireRefused(t, root, "skills/a/notes.txt", "outside the tree")
	requireRefused(t, root, "skills/a/up.txt", "outside the tree")
}

func TestALinkToADirectoryIsRefused(t *testing.T) {
	root := tree(t,
		map[string]string{"skills/a/references/findings.md": "x"},
		map[string]string{
			"skills/b/inside":  "../a/references",
			"skills/b/outside": filepath.Dir(outsideFile(t)),
		})
	requireRefused(t, root, "skills/b/inside", "not a regular file")
	requireRefused(t, root, "skills/b/outside", "absolute")
}

func TestAChainWithinTheBoundResolvesAndOneBeyondItIsRefused(t *testing.T) {
	within := map[string]string{}
	beyond := map[string]string{}
	for i := 0; i < linkfs.MaxHops; i++ {
		within[fmt.Sprintf("l%d", i)] = fmt.Sprintf("l%d", i+1)
	}
	within[fmt.Sprintf("l%d", linkfs.MaxHops-1)] = "file.txt"
	for i := 0; i <= linkfs.MaxHops; i++ {
		beyond[fmt.Sprintf("l%d", i)] = fmt.Sprintf("l%d", i+1)
	}
	beyond[fmt.Sprintf("l%d", linkfs.MaxHops)] = "file.txt"

	requireResolves(t, tree(t, map[string]string{"file.txt": "x"}, within), "l0", "file.txt")
	requireRefused(t, tree(t, map[string]string{"file.txt": "x"}, beyond), "l0", "more than")
}

func TestACycleOfTwoLinksIsRefused(t *testing.T) {
	root := tree(t, nil, map[string]string{"a": "b", "b": "a"})
	requireRefused(t, root, "a", "more than")
}

func TestALinkedDirectoryOnTheWayIsResolvedTheSameWay(t *testing.T) {
	outside := outsideFile(t)
	root := tree(t,
		map[string]string{"real/findings.md": "shared"},
		map[string]string{
			"skills/a/refs": "../../real",
			"skills/a/away": filepath.Dir(outside),
			"skills/a/up":   "../../..",
		})
	requireResolves(t, root, "skills/a/refs/findings.md", "real/findings.md")
	requireRefused(t, root, "skills/a/away/id_ed25519", "absolute")
	requireRefused(t, root, "skills/a/up/x", "outside the tree")
}

func TestADanglingLinkIsRefused(t *testing.T) {
	root := tree(t, nil, map[string]string{"skills/a/notes.txt": "missing.txt"})
	requireRefused(t, root, "skills/a/notes.txt", "symbolic link leads to skills/a/missing.txt, which does not exist")
}

// A caller skips what does not exist, so a broken link is told apart from a
// file that a linked directory simply does not hold.
func TestOnlyAnAbsentTargetIsABrokenLink(t *testing.T) {
	root := tree(t, map[string]string{"real/kept.md": "x"}, map[string]string{
		"dir":   "real",
		"gone":  "missing/deep",
		"chain": "gone/more",
	})
	for name, absent := range map[string]bool{
		"nowhere.md": true, "dir/nowhere.md": true, "dir/a/b.md": true,
		"gone": false, "gone/x.md": false, "chain": false, "chain/x.md": false,
	} {
		_, _, err := linkfs.Resolve(os.DirFS(root), name)
		if err == nil || errors.Is(err, fs.ErrNotExist) != absent {
			t.Errorf("%s: err = %v, want absent %v", name, err, absent)
		}
	}
}

func TestANameIoFSForbidsIsRefused(t *testing.T) {
	requireRefused(t, t.TempDir(), "../x", "invalid")
}

func TestALinkIntoAGitDirectoryIsRefusedAtAnyDepthAndInAnyCase(t *testing.T) {
	root := tree(t,
		map[string]string{
			".git/FETCH_HEAD": "metadata",
			"sub/.git/config": "metadata",
			"other/HEAD":      "metadata",
		},
		map[string]string{
			"skills/a/fetch.txt":  "../../.git/FETCH_HEAD",
			"skills/a/config.txt": "../../sub/.git/config",
			"skills/a/upper.txt":  "../../.GIT/HEAD",
		})
	requireRefused(t, root, "skills/a/fetch.txt", ".git directory")
	requireRefused(t, root, "skills/a/config.txt", ".git directory")
	requireRefused(t, root, "skills/a/upper.txt", ".git directory")
	requireRefused(t, root, ".git/FETCH_HEAD", ".git directory")
}

// faultyFS serves a MapFS but fails the reads named in it.
type faultyFS struct {
	fstest.MapFS
	failReadLink bool
	failLstat    string
}

func (f faultyFS) ReadLink(name string) (string, error) {
	if f.failReadLink {
		return "", &fs.PathError{Op: "readlink", Path: name, Err: errors.New("readlink broke")}
	}
	return f.MapFS.ReadLink(name)
}

func (f faultyFS) Lstat(name string) (fs.FileInfo, error) {
	if name == f.failLstat {
		return nil, &fs.PathError{Op: "lstat", Path: name, Err: errors.New("lstat broke")}
	}
	return f.MapFS.Lstat(name)
}

func requireRefusedIn(t *testing.T, fsys fs.FS, name, why string) {
	t.Helper()
	got, _, err := linkfs.Resolve(fsys, name)
	if err == nil {
		t.Fatalf("Resolve(%s) = %q; want an error", name, got)
	}
	if got != "" {
		t.Errorf("Resolve(%s) returned %q beside an error", name, got)
	}
	if !strings.Contains(err.Error(), why) {
		t.Errorf("Resolve(%s) error %q does not say %q", name, err, why)
	}
}

func TestALinkWhoseTargetCannotBeReadSurfacesTheReadError(t *testing.T) {
	fsys := faultyFS{
		MapFS:        fstest.MapFS{"l": &fstest.MapFile{Data: []byte("x"), Mode: fs.ModeSymlink}},
		failReadLink: true,
	}
	requireRefusedIn(t, fsys, "l", "readlink broke")
}

func TestALinkWithAnEmptyTargetIsRefused(t *testing.T) {
	fsys := fstest.MapFS{"l": &fstest.MapFile{Mode: fs.ModeSymlink}}
	requireRefusedIn(t, fsys, "l", "has an empty target")
}

func TestAFinalNameThatCannotBeStatedSurfacesTheError(t *testing.T) {
	fsys := faultyFS{
		MapFS:     fstest.MapFS{"l": &fstest.MapFile{Data: []byte("."), Mode: fs.ModeSymlink}},
		failLstat: ".",
	}
	requireRefusedIn(t, fsys, "l", "lstat broke")
}

func TestALinkToTheRootIsRefusedAsADirectory(t *testing.T) {
	fsys := fstest.MapFS{"l": &fstest.MapFile{Data: []byte("."), Mode: fs.ModeSymlink}}
	requireRefusedIn(t, fsys, "l", "resolves to ., which is not a regular file (a directory)")
}

func TestALinkToANonRegularNonDirectoryNamesItsType(t *testing.T) {
	fsys := fstest.MapFS{
		"pipe": &fstest.MapFile{Mode: fs.ModeNamedPipe},
		"l":    &fstest.MapFile{Data: []byte("pipe"), Mode: fs.ModeSymlink},
	}
	requireRefusedIn(t, fsys, "l", "resolves to pipe, which is not a regular file (p---------)")
}

// A target of two or more bytes with a colon second, such as `c:` or `C:x`,
// names a volume on Windows and is refused as absolute before it is joined.
func TestALinkWithAVolumeTargetIsRefusedAsAbsolute(t *testing.T) {
	for _, target := range []string{"c:", "C:x"} {
		fsys := fstest.MapFS{"l": &fstest.MapFile{Data: []byte(target), Mode: fs.ModeSymlink}}
		requireRefusedIn(t, fsys, "l", "points at an absolute path ("+target+")")
	}
}
