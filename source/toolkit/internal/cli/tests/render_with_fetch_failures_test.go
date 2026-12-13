package tests

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fetchedStacksRepo is a repository holding a stack, an entry manifest under
// two names, and a directory.
func fetchedStacksRepo(t *testing.T) (url, sha string) {
	t.Helper()
	src := t.TempDir()
	writeSkillStack(t, src, "default", "fresh", "Fresh body.")
	writeFile(t, filepath.Join(src, "ok.yaml"), "skills: []\n")
	writeFile(t, filepath.Join(src, "consumer.yaml"), "stacks:\n  - ./elsewhere.yaml\n")
	writeFile(t, filepath.Join(src, ".agentic-toolkit/manifest.yaml"), "stacks:\n  - ./elsewhere.yaml\n")
	writeFile(t, filepath.Join(src, "dir/inner.yaml"), "skills: []\n")
	return fixtureRepoFromDir(t, src)
}

// A --with URL naming something other than a stack file fails the render,
// naming the argument and the commit it was read at, and writes nothing.
func TestRenderWithAURLThatNamesNoStackFileFails(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	url, sha := fetchedStacksRepo(t)
	before := snapshotTree(t, work)

	for name, tc := range map[string]struct {
		file string
		want string
	}{
		"a missing file":            {"absent.yaml", "absent.yaml at " + sha + ": "},
		"a directory":               {"dir", "dir at " + sha + " is not a regular file"},
		"an entry manifest by name": {".agentic-toolkit/manifest.yaml", "is an entry manifest, not a stack"},
		"an entry manifest by body": {"consumer.yaml", "is an entry manifest, not a stack"},
	} {
		t.Run(name, func(t *testing.T) {
			arg := url + "/" + tc.file + "@main"
			_, _, err := runCLI(t, work, "render", "--cache", cache, "--with", arg)
			if err == nil {
				t.Fatal("render succeeded")
			}
			if !strings.Contains(err.Error(), "--with "+arg+": ") || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not name the argument and say %q", err, tc.want)
			}
			if diff := diffTrees(before, snapshotTree(t, work)); len(diff) != 0 {
				t.Errorf("a failed render --with wrote: %v", diff)
			}
		})
	}
}

// A stack file that is there but cannot be read fails the render, naming the
// argument.
func TestRenderWithAURLWhoseStackFileCannotBeReadFails(t *testing.T) {
	work, cache, _, _ := withWorkdir(t)
	url, _ := fetchedStacksRepo(t)
	arg := url + "/ok.yaml@main"
	if _, stderr, err := runCLI(t, work, "render", "--cache", cache, "--with", arg); err != nil {
		t.Fatalf("first render: %v\n%s", err, stderr)
	}

	var cached string
	err := filepath.WalkDir(cache, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && d.Name() == "ok.yaml" {
			cached = p
		}
		return err
	})
	if err != nil || cached == "" {
		t.Fatalf("the fetched stack file is not in the cache: %q, %v", cached, err)
	}
	if err := os.Chmod(cached, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(cached, 0o644) })
	if _, err := os.ReadFile(cached); err == nil {
		return
	}

	_, _, err = runCLI(t, work, "render", "--cache", cache, "--with", arg)
	if err == nil || !strings.Contains(err.Error(), "--with "+arg+": ") || !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("render = %v, want a failure naming the argument and the permission denial", err)
	}
}
