package tests

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	outsideBytes = "BYTES FROM OUTSIDE THE PROJECT"
	outsideDoc   = "---\ndescription: d\n---\n\n" + outsideBytes + "\n"
)

// linkProject returns an empty project and a directory beside it holding what
// a committed link must reach neither to read nor to write.
func linkProject(t *testing.T) (work, outside string) {
	t.Helper()
	base := t.TempDir()
	work, outside = filepath.Join(base, "project"), filepath.Join(base, "outside")
	writeFile(t, filepath.Join(work, ".agentic-toolkit", "manifest.yaml"), "stacks: []\n")
	writeFile(t, filepath.Join(outside, "secret.md"), outsideDoc)
	writeFile(t, filepath.Join(outside, "defs", "rules", "x.md"), outsideDoc)
	return work, outside
}

// symlinkAt replaces whatever is at the slash-separated rel under work with a
// link to target.
func symlinkAt(t *testing.T, work, rel, target string) {
	t.Helper()
	full := filepath.Join(work, filepath.FromSlash(rel))
	if err := os.RemoveAll(full); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, full); err != nil {
		t.Skipf("this filesystem does not do symlinks: %v", err)
	}
}

// snapshotFiles maps every path under root to the content of its file, "" for a
// directory.
func snapshotFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		tree[p] = ""
		if !d.IsDir() {
			tree[p] = readFile(t, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

// assertUnchanged fails for every path under root that differs from before.
func assertUnchanged(t *testing.T, root string, before map[string]string) {
	t.Helper()
	if diff := diffTrees(before, snapshotFiles(t, root)); len(diff) > 0 {
		t.Errorf("outside the project: %v", diff)
	}
}

// A committed link never carries a definition, or the context file, in from
// outside the project or from its git metadata.
func TestSyncRefusesToReadThroughALinkThatLeaves(t *testing.T) {
	for _, tc := range []struct {
		name, link, target, want string
	}{
		{
			"the context file", ".agentic-toolkit/repo.md", "../../outside/secret.md",
			"resolve .agentic-toolkit/repo.md: symbolic link .agentic-toolkit/repo.md points outside the tree (../../outside/secret.md)",
		},
		{
			"the context file into .git", ".agentic-toolkit/repo.md", "../.git/config",
			"resolve .agentic-toolkit/repo.md: symbolic link .agentic-toolkit/repo.md points into a .git directory (../.git/config)",
		},
		{
			"a rule", ".agentic-toolkit/definitions/rules/x.md", "../../../../outside/secret.md",
			"resolve .agentic-toolkit/definitions/rules/x.md: symbolic link .agentic-toolkit/definitions/rules/x.md points outside the tree (../../../../outside/secret.md)",
		},
		{
			"an instruction", ".agentic-toolkit/definitions/instructions/x.md", "../../../../outside/secret.md",
			"resolve .agentic-toolkit/definitions/instructions/x.md: symbolic link .agentic-toolkit/definitions/instructions/x.md points outside the tree (../../../../outside/secret.md)",
		},
		{
			"the definitions directory", ".agentic-toolkit/definitions", "../../outside/defs",
			"resolve .agentic-toolkit/definitions/rules: symbolic link .agentic-toolkit/definitions points outside the tree (../../outside/defs)",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			work, outside := linkProject(t)
			writeFile(t, filepath.Join(work, ".git", "config"), outsideDoc)
			symlinkAt(t, work, tc.link, tc.target)
			before := snapshotFiles(t, outside)

			_, _, err := runCLI(t, work, "sync", "--cache", t.TempDir())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("sync = %v, want a refusal saying %q", err, tc.want)
			}
			for _, rendered := range []string{"CLAUDE.md", ".claude"} {
				if _, err := os.Lstat(filepath.Join(work, rendered)); !os.IsNotExist(err) {
					t.Errorf("%s was rendered (%v)", rendered, err)
				}
			}
			assertUnchanged(t, outside, before)
		})
	}
}

// A scanned directory that is a link is refused wherever it points, so that no
// definition under it goes missing without a word.
func TestSyncRefusesALinkedDefinitionsDirectoryInsideTheProject(t *testing.T) {
	work, _ := linkProject(t)
	writeFile(t, filepath.Join(work, "shared", "rules", "x.md"), outsideDoc)
	symlinkAt(t, work, ".agentic-toolkit/definitions", "../shared")

	_, _, err := runCLI(t, work, "sync", "--cache", t.TempDir())
	want := "resolve .agentic-toolkit/definitions/rules: symbolic link resolves to shared/rules, which is not a regular file (a directory)"
	if err == nil || !strings.HasSuffix(err.Error(), want) {
		t.Errorf("sync = %v, want a refusal ending %q", err, want)
	}
}

func TestSyncReadsALinkToAFileInsideTheProject(t *testing.T) {
	work, _ := linkProject(t)
	writeFile(t, filepath.Join(work, "AGENTS.src.md"), "In-project context.\n")
	symlinkAt(t, work, ".agentic-toolkit/repo.md", "../AGENTS.src.md")

	if _, _, err := runCLI(t, work, "sync", "--cache", t.TempDir()); err != nil {
		t.Fatalf("sync: %v", err)
	}
	if got := readFile(t, filepath.Join(work, "CLAUDE.md")); !strings.Contains(got, "In-project context.") {
		t.Errorf("CLAUDE.md lacks the linked context:\n%s", got)
	}
}

// A bare entry whose .yaml is a refused link fails, and the .yml beside it does
// not stand in for it.
func TestLockReportsARefusedLinkRatherThanTheOtherExtension(t *testing.T) {
	work, outside := linkProject(t)
	hooks := ".agentic-toolkit/catalog/hooks/"
	writeFile(t, filepath.Join(work, ".agentic-toolkit", "catalog", "stacks", "default.yaml"), "hooks:\n  - h\n")
	writeFile(t, filepath.Join(work, filepath.FromSlash(hooks), "h.yml"), "event: Stop\ncommand: echo\n")
	symlinkAt(t, work, hooks+"h.yaml", "../../../../outside/secret.md")
	before := snapshotFiles(t, outside)

	_, _, err := runCLI(t, work, "--source", work, "--stack", "default", "lock", "--cache", t.TempDir())
	want := "symbolic link " + hooks + "h.yaml points outside the tree (../../../../outside/secret.md)"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("lock = %v, want a refusal saying %q", err, want)
	}
	assertUnchanged(t, outside, before)
}

func TestRenderWithRefusesALocalStackReadingThroughALinkThatLeaves(t *testing.T) {
	work, outside := linkProject(t)
	stackPath := skillKit(t, "s", "A skill.")
	kit := filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(stackPath))))
	symlinkAt(t, kit, ".agentic-toolkit/catalog/skills/s/SKILL.md", filepath.Join(outside, "secret.md"))
	writeFile(t, filepath.Join(work, ".agentic-toolkit", "lock.yaml"), "version: 2\n")

	_, _, err := runCLI(t, work, "render", "--cache", t.TempDir(), "--with", stackPath)
	want := "symbolic link .agentic-toolkit/catalog/skills/s/SKILL.md points at an absolute path"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("render --with = %v, want a refusal saying %q", err, want)
	}
	if _, err := os.Lstat(filepath.Join(work, ".claude")); !os.IsNotExist(err) {
		t.Errorf(".claude was rendered (%v)", err)
	}
}

// linkRefusal is what a command says of the file it will not write.
func linkRefusal(path string) string {
	return path + " leads outside the project or into a .git directory; remove the symbolic link on that path"
}

// writingCommand is one command that writes a committed file, and that file.
type writingCommand struct {
	name, file string
	args       []string
}

// writers returns every command that writes a committed file, with a project
// each of them would otherwise succeed in.
func writers(t *testing.T) []writingCommand {
	t.Helper()
	return []writingCommand{
		{"lock", ".agentic-toolkit/lock.yaml", []string{"lock", "--cache", t.TempDir()}},
		{"sync", ".agentic-toolkit/lock.yaml", []string{"sync", "--cache", t.TempDir()}},
		{"init", ".agentic-toolkit/manifest.yaml", []string{"init", "--force"}},
		{"code-review init", ".agentic-toolkit/code-review/manifest.yaml", []string{"code-review", "init", "--force"}},
	}
}

// writerProject returns a project that is also a git repository, which
// code-review init needs, and the directory beside it.
func writerProject(t *testing.T) (work, outside string) {
	t.Helper()
	work, outside = linkProject(t)
	runGit(t, work, "init", "--quiet", "-b", "main")
	return work, outside
}

// A committed link at the file a command writes, or on the way to it, neither
// overwrites nor creates anything outside the project.
func TestNoCommandWritesThroughALinkThatLeaves(t *testing.T) {
	for _, cmd := range writers(t) {
		for _, tc := range []struct{ name, target string }{
			{"an existing file", "kept.yaml"},
			{"a file not there", "new.yaml"},
		} {
			t.Run(cmd.name+"/"+tc.name, func(t *testing.T) {
				work, outside := writerProject(t)
				// A stale lockfile, so that lock and sync have it to rewrite.
				writeFile(t, filepath.Join(outside, "kept.yaml"), "version: 2\n")
				up := strings.Repeat("../", strings.Count(cmd.file, "/")+1)
				symlinkAt(t, work, cmd.file, up+"outside/"+tc.target)
				before := snapshotFiles(t, outside)

				_, _, err := runCLI(t, work, cmd.args...)
				want := linkRefusal(filepath.Join(work, filepath.FromSlash(cmd.file)))
				if err == nil || err.Error() != want {
					t.Errorf("%s = %v, want %q", cmd.name, err, want)
				}
				assertUnchanged(t, outside, before)
			})
		}

		t.Run(cmd.name+"/a linked namespace", func(t *testing.T) {
			work, outside := writerProject(t)
			writeFile(t, filepath.Join(outside, "ns", "manifest.yaml"), "stacks: []\n")
			symlinkAt(t, work, ".agentic-toolkit", "../outside/ns")
			before := snapshotFiles(t, outside)

			_, _, err := runCLI(t, work, cmd.args...)
			want := linkRefusal(filepath.Join(work, filepath.FromSlash(cmd.file)))
			if err == nil || !slices.Contains(strings.Split(err.Error(), "\n"), want) {
				t.Errorf("%s = %v, want a line %q", cmd.name, err, want)
			}
			assertUnchanged(t, outside, before)
		})

		t.Run(cmd.name+"/a link inside the project", func(t *testing.T) {
			work, _ := writerProject(t)
			kept := filepath.Join(work, "kept.yaml")
			const old = "version: 2\n"
			writeFile(t, kept, old)
			up := strings.Repeat("../", strings.Count(cmd.file, "/"))
			symlinkAt(t, work, cmd.file, up+"kept.yaml")

			if _, _, err := runCLI(t, work, cmd.args...); err != nil {
				t.Fatalf("%s: %v", cmd.name, err)
			}
			if got := readFile(t, kept); got == old {
				t.Errorf("%s did not write through the link: %q", cmd.name, got)
			}
		})
	}
}

// The refusal comes before anything is resolved against the network.
func TestLockAndSyncRefuseALinkedLockfileBeforeResolving(t *testing.T) {
	for _, command := range []string{"lock", "sync"} {
		t.Run(command, func(t *testing.T) {
			work, _ := linkProject(t)
			writeFile(t, filepath.Join(work, ".agentic-toolkit", "manifest.yaml"), "stacks:\n  - ./absent.yaml\n")
			symlinkAt(t, work, ".agentic-toolkit/lock.yaml", "../../outside/new.yaml")

			_, _, err := runCLI(t, work, command, "--cache", t.TempDir())
			want := linkRefusal(filepath.Join(work, ".agentic-toolkit", "lock.yaml"))
			if err == nil || err.Error() != want {
				t.Errorf("%s = %v, want %q", command, err, want)
			}
		})
	}
}

// Under --source the lockfile is the apply directory's, so that directory is
// what it has to stay inside.
func TestSyncFromASourceRefusesALockfileLinkLeavingTheApplyDirectory(t *testing.T) {
	work, outside := linkProject(t)
	source := t.TempDir()
	writeFile(t, filepath.Join(source, ".agentic-toolkit", "manifest.yaml"), "stacks: []\n")
	symlinkAt(t, work, ".agentic-toolkit/lock.yaml", "../../outside/new.yaml")
	before := snapshotFiles(t, outside)

	_, _, err := runCLI(t, work, "--source", source, "sync", "--cache", t.TempDir())
	want := linkRefusal(filepath.Join(work, ".agentic-toolkit", "lock.yaml"))
	if err == nil || err.Error() != want {
		t.Errorf("sync --source = %v, want %q", err, want)
	}
	assertUnchanged(t, outside, before)
}

// Neither the entry manifest nor the lockfile is read through a link that
// leaves the project: a parse error would quote the file it leads to, and a
// device never ends.
func TestNoCommandReadsAManifestOrLockfileThroughALinkThatLeaves(t *testing.T) {
	for _, file := range []string{"manifest.yaml", "lock.yaml"} {
		for _, args := range [][]string{
			{"lock", "--frozen"}, {"plan"}, {"render"}, {"status"}, {"fetch"}, {"sync"}, {"memory", "stats"},
		} {
			t.Run(file+"/"+strings.Join(args, " "), func(t *testing.T) {
				work, _ := linkProject(t)
				symlinkAt(t, work, ".agentic-toolkit/"+file, "../../outside/secret.md")

				_, _, err := runCLI(t, work, args...)
				want := linkRefusal(filepath.Join(work, ".agentic-toolkit", file))
				if err == nil || err.Error() != want {
					t.Errorf("err = %v, want %q", err, want)
				}
			})
		}
	}
}

// A --config directory below the working directory may itself be a committed
// link, so it does not vouch for what is in it.
func TestAConfigDirectoryThatIsALinkOutIsRefused(t *testing.T) {
	for name, target := range map[string]string{"outside": "../outside/ns", "git": ".git/ns"} {
		t.Run(name, func(t *testing.T) {
			work, outside := linkProject(t)
			writeFile(t, filepath.Join(outside, "ns", "ci.yaml"), "stacks: []\n")
			writeFile(t, filepath.Join(work, ".git", "ns", "ci.yaml"), "stacks: []\n")
			symlinkAt(t, work, "ci", target)
			git := filepath.Join(work, ".git")
			before, gitBefore := snapshotFiles(t, outside), snapshotFiles(t, git)

			for _, args := range [][]string{{"init", "--force"}, {"lock"}} {
				_, _, err := runCLI(t, work, append([]string{"--config", "ci/ci.yaml"}, args...)...)
				want := linkRefusal(filepath.Join(work, "ci", "ci.yaml"))
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("%v = %v, want a refusal saying %q", args, err, want)
				}
			}
			assertUnchanged(t, outside, before)
			assertUnchanged(t, git, gitBefore)
		})
	}
}

// A --config file outside the working directory is the user's own choice, and
// one below it may sit under a link that stays inside.
func TestAConfigFileElsewhereOrUnderALinkInsideWorks(t *testing.T) {
	work, outside := linkProject(t)
	writeFile(t, filepath.Join(outside, "ci.yaml"), "stacks: []\n")
	writeFile(t, filepath.Join(work, "real", "ci.yaml"), "stacks: []\n")
	symlinkAt(t, work, "ci", "real")

	for _, config := range []string{"../outside/ci.yaml", "ci/ci.yaml"} {
		if _, _, err := runCLI(t, work, "--config", config, "lock"); err != nil {
			t.Errorf("lock --config %s: %v", config, err)
		}
	}
	for _, lock := range []string{filepath.Join(outside, "ci.lock.yaml"), filepath.Join(work, "real", "ci.lock.yaml")} {
		if got := readFile(t, lock); !strings.Contains(got, "version: 2") {
			t.Errorf("%s = %q", lock, got)
		}
	}
}

// No definition goes missing without a word because a link stands for it.
func TestSyncReportsALinkThatHidesADefinition(t *testing.T) {
	const defs = ".agentic-toolkit/definitions/"
	for _, tc := range []struct{ name, link, target, want string }{
		{"a linked skill", defs + "skills/s", "../../../shared/s", "resolve " + defs + "skills/s: symbolic link resolves to shared/s, which is not a regular file (a directory)"},
		{"a linked command group", defs + "commands/g", "../../../shared/s", "resolve " + defs + "commands/g: symbolic link resolves to shared/s, which is not a regular file (a directory)"},
		{"a dangling context file", ".agentic-toolkit/repo.md", "../gone.md", "resolve .agentic-toolkit/repo.md: symbolic link leads to gone.md, which does not exist"},
		{"a dangling definitions directory", ".agentic-toolkit/definitions", "../gone", "resolve " + defs + "rules: symbolic link leads to gone, which does not exist"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			work, _ := linkProject(t)
			writeFile(t, filepath.Join(work, "shared", "s", "SKILL.md"), outsideDoc)
			symlinkAt(t, work, tc.link, tc.target)

			_, _, err := runCLI(t, work, "sync", "--cache", t.TempDir())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("sync = %v, want an error saying %q", err, tc.want)
			}
		})
	}
}

// A link beside the definitions that leads to a file is no definition.
func TestSyncIgnoresALinkedFileBesideTheSkills(t *testing.T) {
	work, _ := linkProject(t)
	writeFile(t, filepath.Join(work, "README.md"), "read me\n")
	symlinkAt(t, work, ".agentic-toolkit/definitions/skills/README.md", "../../../README.md")

	if _, _, err := runCLI(t, work, "sync", "--cache", t.TempDir()); err != nil {
		t.Errorf("sync: %v", err)
	}
}

// Under --source the memory commands take the store's place from the manifest
// of the project applied to, not from the source tree's.
func TestMemoryFromASourceRefusesAProjectManifestLinkedOut(t *testing.T) {
	work, _ := linkProject(t)
	source := t.TempDir()
	writeFile(t, filepath.Join(source, ".agentic-toolkit", "manifest.yaml"), "stacks: []\n")
	symlinkAt(t, work, ".agentic-toolkit/manifest.yaml", "../../outside/secret.md")

	_, _, err := runCLI(t, work, "--source", source, "memory", "stats")
	want := linkRefusal(filepath.Join(work, ".agentic-toolkit", "manifest.yaml"))
	if err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
}

// A linked directory does not vouch for what is behind it, from wherever in
// the repository the path is given, and even when it leads into a repository.
func TestAPathGivenThroughALinkOutOfTheRepositoryIsRefused(t *testing.T) {
	work, outside := linkProject(t)
	for _, repo := range []string{work, outside} {
		writeFile(t, filepath.Join(repo, ".git", "HEAD"), "ref: refs/heads/main\n")
	}
	writeFile(t, filepath.Join(outside, ".agentic-toolkit", "manifest.yaml"), "stacks: []\n")
	writeFile(t, filepath.Join(outside, ".agentic-toolkit", "s.yaml"), "description: d\n")
	symlinkAt(t, work, "kit", "../outside")
	writeFile(t, filepath.Join(work, "sub", ".agentic-toolkit", "manifest.yaml"), "stacks: []\n")
	if _, _, err := runCLI(t, filepath.Join(work, "sub"), "lock"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runCLI(t, work, "lock"); err != nil {
		t.Fatal(err)
	}
	before := snapshotFiles(t, outside)

	for _, tc := range []struct {
		dir, file string
		args      []string
	}{
		{"sub", "manifest.yaml", []string{"--config", "../kit/.agentic-toolkit/manifest.yaml", "init", "--force"}},
		{"sub", "manifest.yaml", []string{"--config", "../kit/.agentic-toolkit/manifest.yaml", "lock"}},
		{"sub", "s.yaml", []string{"render", "--with", "../kit/.agentic-toolkit/s.yaml"}},
		{".", "s.yaml", []string{"render", "--with", "kit/.agentic-toolkit/s.yaml"}},
	} {
		_, _, err := runCLI(t, filepath.Join(work, tc.dir), tc.args...)
		want := linkRefusal(filepath.Join(work, "kit", ".agentic-toolkit", tc.file))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("in %s, %v = %v, want a refusal saying %q", tc.dir, tc.args, err, want)
		}
	}
	assertUnchanged(t, outside, before)
}

// Outside any repository no branch wrote the link, so it is the user's own.
func TestAConfigFileTheUserLinkedOutsideAnyRepositoryWorks(t *testing.T) {
	work, outside := linkProject(t)
	writeFile(t, filepath.Join(outside, "dotfiles", "ci.yaml"), "stacks: []\n")
	symlinkAt(t, outside, "cfg/ci.yaml", "../dotfiles/ci.yaml")

	if _, _, err := runCLI(t, work, "--config", "../outside/cfg/ci.yaml", "lock"); err != nil {
		t.Errorf("lock: %v", err)
	}
}

// A file that cannot be written fails the command that writes it, naming it.
func TestInitReportsAFileItCannotWrite(t *testing.T) {
	const manifest = ".agentic-toolkit/manifest.yaml"
	const review = ".agentic-toolkit/code-review/manifest.yaml"
	for _, tc := range []struct {
		name, file, dir, want string
		args                  []string
	}{
		{name: "init over a file for the namespace", file: ".agentic-toolkit", want: "mkdir %s/.agentic-toolkit: ", args: []string{"init", "--force"}},
		{name: "init over a directory", dir: manifest, want: "write %s/" + manifest + ": ", args: []string{"init", "--force"}},
		{name: "code-review init over a directory", dir: review, want: "write %s/" + review + ": ", args: []string{"code-review", "init", "--force"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			work := t.TempDir()
			runGitOK(t, work, "init", "-q")
			if tc.file != "" {
				writeFile(t, filepath.Join(work, tc.file), "x")
			} else if err := os.MkdirAll(filepath.Join(work, tc.dir), 0o750); err != nil {
				t.Fatal(err)
			}
			_, _, err := runCLI(t, work, tc.args...)
			want := strings.ReplaceAll(tc.want, "%s", filepath.ToSlash(work))
			if err == nil || !strings.HasPrefix(err.Error(), want) {
				t.Errorf("err = %v, want one opening %q", err, want)
			}
		})
	}
}
