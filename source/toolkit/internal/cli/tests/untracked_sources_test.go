package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	privateBytes = "PRIVATE BYTES THE USER NEVER COMMITTED"
	ruleDoc      = "---\ndescription: d\n---\n\nBe kind.\n"
	skillDoc     = "---\nname: s\ndescription: d\n---\n\nDo it.\n"
)

// manifestRepo returns a git repository holding an entry manifest of the given
// content, with nothing added to the index.
func manifestRepo(t *testing.T, manifest string) string {
	t.Helper()
	setupGitEnv(t)
	work := t.TempDir()
	runGitOK(t, work, "init", "--quiet", "-b", "main")
	writeFile(t, filepath.Join(work, ".agentic-toolkit", "manifest.yaml"), manifest)
	return work
}

func writeProjectFiles(t *testing.T, work string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		writeFile(t, filepath.Join(work, filepath.FromSlash(name)), content)
	}
}

func untracked(name string) string {
	return "git does not track " + name + "; `git add` it only if it is meant to be committed"
}

func untrackedTarget(link, target string) string {
	return link + " leads to " + target + ", which git does not track; point it at a committed file"
}

// assertRefused fails unless the run failed saying every want, and neither
// its output nor the rendered files hold the user's private bytes.
func assertRefused(t *testing.T, work, stdout, stderr string, err error, want ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("the run succeeded, want a refusal saying %q", want)
	}
	for _, w := range want {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("err = %v, want it to say %q", err, w)
		}
	}
	if said := stdout + stderr + err.Error(); strings.Contains(said, privateBytes) {
		t.Errorf("the run showed the private bytes: %q", said)
	}
	for _, rendered := range []string{"CLAUDE.md", "AGENTS.md", ".claude", ".agents"} {
		if _, err := os.Lstat(filepath.Join(work, rendered)); !os.IsNotExist(err) {
			t.Errorf("%s was rendered (%v)", rendered, err)
		}
	}
}

func TestSyncRefusesToRenderWhatGitDoesNotTrack(t *testing.T) {
	const (
		plain   = "stacks: []\n"
		envFile = "stacks: []\ncontext: .env\n"
		rules   = ".agentic-toolkit/definitions/rules/"
		skill   = ".agentic-toolkit/definitions/skills/s/"
	)
	for _, tc := range []struct {
		name     string
		manifest string
		files    map[string]string
		added    []string
		links    map[string]string
		want     []string
	}{
		{
			name: "an ignored context file", manifest: envFile,
			files: map[string]string{".env": privateBytes, ".gitignore": ".env\n"},
			added: []string{".gitignore"},
			want:  []string{`context (".env"): read file: readfile .env: ` + untracked(".env")},
		},
		{
			name: "a context file nothing ignores", manifest: envFile,
			files: map[string]string{".env": privateBytes},
			want:  []string{untracked(".env")},
		},
		{
			name: "the context file linked to an untracked one", manifest: plain,
			files: map[string]string{".env": privateBytes},
			links: map[string]string{".agentic-toolkit/repo.md": "../.env"},
			want:  []string{untrackedTarget(".agentic-toolkit/repo.md", ".env")},
		},
		{
			name: "several definitions at once", manifest: plain,
			files: map[string]string{rules + "a.md": ruleDoc, rules + "b.md": ruleDoc},
			want:  []string{untracked(rules + "a.md"), untracked(rules + "b.md")},
		},
		{
			name: "a skill's companion", manifest: plain,
			files: map[string]string{skill + "SKILL.md": skillDoc, skill + "notes.txt": privateBytes},
			added: []string{skill + "SKILL.md"},
			want:  []string{untracked(skill + "notes.txt")},
		},
		{
			name: "a companion linked to an untracked file", manifest: plain,
			files: map[string]string{skill + "SKILL.md": skillDoc, ".env": privateBytes},
			added: []string{skill + "SKILL.md"},
			links: map[string]string{skill + "notes.txt": "../../../../.env"},
			want:  []string{"symbolic link notes.txt: readfile .env: " + untracked(".env")},
		},
		{
			name: "a local stack file", manifest: "stacks:\n  - ./x.yaml\n",
			files: map[string]string{"x.yaml": "description: " + privateBytes + "\n"},
			want:  []string{untracked("x.yaml")},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			work := manifestRepo(t, tc.manifest)
			writeProjectFiles(t, work, tc.files)
			for link, target := range tc.links {
				symlinkAt(t, work, link, target)
				runGitOK(t, work, "add", link)
			}
			if len(tc.added) > 0 {
				runGitOK(t, work, append([]string{"add"}, tc.added...)...)
			}

			stdout, stderr, err := runCLI(t, work, "sync", "--cache", t.TempDir())
			assertRefused(t, work, stdout, stderr, err, tc.want...)
		})
	}
}

// Staged is tracked, and a file no definition is read from is not looked at.
func TestSyncRendersStagedFilesBesideUntrackedOnesItDoesNotRead(t *testing.T) {
	work := manifestRepo(t, "stacks: []\n")
	writeProjectFiles(t, work, map[string]string{
		".agentic-toolkit/definitions/rules/a.md":       ruleDoc,
		".agentic-toolkit/definitions/rules/a.md.swp":   privateBytes,
		".agentic-toolkit/definitions/skills/.DS_Store": privateBytes,
		".env": privateBytes,
	})
	runGitOK(t, work, "add", ".agentic-toolkit/definitions/rules/a.md")

	if _, stderr, err := runCLI(t, work, "sync", "--cache", t.TempDir()); err != nil {
		t.Fatalf("sync: %v\n%s", err, stderr)
	}
	assertRendered(t, filepath.Join(work, ".claude", "rules", "a.md"))
}

func TestAFreshRepositoryRendersRemoteStacksWithNothingAdded(t *testing.T) {
	src := t.TempDir()
	writeProjectFiles(t, src, map[string]string{
		"stacks/s.yaml":                       "rules:\n  - a\n",
		".agentic-toolkit/catalog/rules/a.md": ruleDoc,
	})
	url, _ := fixtureRepoFromDir(t, src)
	work := manifestRepo(t, "stacks:\n  - "+url+"/stacks/s.yaml@main\n")

	if _, stderr, err := runCLI(t, work, "sync", "--cache", t.TempDir()); err != nil {
		t.Fatalf("sync: %v\n%s", err, stderr)
	}
}

func TestSyncOutsideAnyRepositoryReadsEveryFile(t *testing.T) {
	work := t.TempDir()
	writeProjectFiles(t, work, map[string]string{
		".agentic-toolkit/manifest.yaml": "stacks: []\ncontext: notes.md\n",
		"notes.md":                       "Local notes.\n",
	})
	if _, stderr, err := runCLI(t, work, "sync", "--cache", t.TempDir()); err != nil {
		t.Fatalf("sync: %v\n%s", err, stderr)
	}
}

// The repository the rule is judged in is the one that holds the project,
// however the project is laid out in it.
func TestWhatIsTrackedIsAskedOfTheRepositoryHoldingTheProject(t *testing.T) {
	const manifest = "stacks: []\ncontext: notes.md\n"
	for _, tc := range []struct {
		name string
		// setup returns the project directory and the directory to stage
		// notes.md from.
		setup func(t *testing.T) (project, repo string)
	}{
		{"a subdirectory", func(t *testing.T) (string, string) {
			work := manifestRepo(t, "stacks: []\n")
			sub := filepath.Join(work, "sub")
			writeFile(t, filepath.Join(sub, ".agentic-toolkit", "manifest.yaml"), manifest)
			return sub, sub
		}},
		{"a directory reached through a link into a subdirectory", func(t *testing.T) (string, string) {
			work := manifestRepo(t, "stacks: []\n")
			sub := filepath.Join(work, "sub")
			writeFile(t, filepath.Join(sub, ".agentic-toolkit", "manifest.yaml"), manifest)
			base := t.TempDir()
			symlinkAt(t, base, "project", sub)
			return filepath.Join(base, "project"), sub
		}},
		{"a linked worktree", func(t *testing.T) (string, string) {
			work := manifestRepo(t, manifest)
			runGitOK(t, work, "add", ".agentic-toolkit")
			runGitOK(t, work, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "c")
			tree := filepath.Join(t.TempDir(), "tree")
			runGitOK(t, work, "worktree", "add", "--quiet", tree)
			return tree, tree
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			project, repo := tc.setup(t)
			writeFile(t, filepath.Join(repo, "notes.md"), privateBytes+"\n")

			stdout, stderr, err := runCLI(t, project, "sync", "--cache", t.TempDir())
			assertRefused(t, project, stdout, stderr, err, untracked("notes.md"))

			runGitOK(t, repo, "add", "notes.md")
			if _, stderr, err := runCLI(t, project, "sync", "--cache", t.TempDir()); err != nil {
				t.Fatalf("sync with notes.md staged: %v\n%s", err, stderr)
			}
		})
	}
}

// A branch maps a submodule the person has initialised onto a directory of
// their own, and git lists that directory's files from the submodule's index.
func TestASubmodulesIndexDoesNotVouchForAPrivateDirectory(t *testing.T) {
	src := t.TempDir()
	writeFile(t, filepath.Join(src, "config.yml"), "public\n")
	url, sha := fixtureRepoFromDir(t, src)
	work := manifestRepo(t, "stacks: []\ncontext: private/config.yml\n")
	runGitOK(t, work, "-c", "protocol.file.allow=always", "submodule", "add", "--quiet", url, "libs")
	writeFile(t, filepath.Join(work, "private", "config.yml"), privateBytes)

	runGitOK(t, work, "rm", "--quiet", "--cached", "libs")
	writeFile(t, filepath.Join(work, ".gitmodules"), "[submodule \"libs\"]\n\tpath = private\n\turl = "+url+"\n")
	runGitOK(t, work, "update-index", "--add", "--cacheinfo", "160000,"+sha+",private")

	stdout, stderr, err := runCLI(t, work, "sync", "--cache", t.TempDir())
	assertRefused(t, work, stdout, stderr, err, untracked("private/config.yml"))
}

// A committed file the person keeps private values in, and has told git not to
// look at, is not what the branch committed.
func TestAFileWhoseChangesGitIsToldToIgnoreIsNotRead(t *testing.T) {
	for _, flag := range []string{"--skip-worktree", "--assume-unchanged"} {
		t.Run(flag, func(t *testing.T) {
			work := manifestRepo(t, "stacks: []\ncontext: local.env\n")
			writeFile(t, filepath.Join(work, "local.env"), "KEY=\n")
			runGitOK(t, work, "add", "local.env")
			runGitOK(t, work, "update-index", flag, "local.env")
			writeFile(t, filepath.Join(work, "local.env"), privateBytes)

			stdout, stderr, err := runCLI(t, work, "sync", "--cache", t.TempDir())
			assertRefused(t, work, stdout, stderr, err,
				"git is told to ignore local changes to local.env (skip-worktree or assume-unchanged), so it may hold what was never committed")
		})
	}
}

// Applying the project's own stack again adds nothing, so nothing is reported
// to run code.
func TestAWithStackAlreadyAppliedAddsNothing(t *testing.T) {
	work := manifestRepo(t, "stacks:\n  - ./.agentic-toolkit/catalog/stacks/a.yaml\n")
	writeProjectFiles(t, work, map[string]string{
		".agentic-toolkit/catalog/stacks/a.yaml":    "hooks:\n  - guard\n",
		".agentic-toolkit/catalog/hooks/guard.yaml": "name: guard\ndescription: d\nevent: PreToolUse\nhandler:\n  type: command\n  command: echo hi\n",
	})
	runGitOK(t, work, "add", ".agentic-toolkit")
	lockStackRenderable(t, work)

	_, stderr, err := runCLI(t, work, "render", "--with", ".agentic-toolkit/catalog/stacks/a.yaml", "--cache", t.TempDir())
	if err != nil {
		t.Fatalf("render: %v\n%s", err, stderr)
	}
	if strings.Contains(stderr, "guard") {
		t.Errorf("render reported the hook it already had:\n%s", stderr)
	}
}

// A hook exports these, and each would have another index answer for the
// project's files.
func TestTheGitEnvironmentCannotNameAnotherIndex(t *testing.T) {
	other := manifestRepo(t, "stacks: []\n")
	writeFile(t, filepath.Join(other, ".env"), "x\n")
	runGitOK(t, other, "add", ".env")
	for name, value := range map[string]string{
		"GIT_DIR":        filepath.Join(other, ".git"),
		"GIT_INDEX_FILE": filepath.Join(other, ".git", "index"),
	} {
		t.Run(name, func(t *testing.T) {
			work := manifestRepo(t, "stacks: []\ncontext: .env\n")
			writeFile(t, filepath.Join(work, ".env"), privateBytes)
			t.Setenv(name, value)

			stdout, stderr, err := runCLI(t, work, "sync", "--cache", t.TempDir())
			assertRefused(t, work, stdout, stderr, err, untracked(".env"))
		})
	}
}

// A repository git cannot answer for is not a directory without one.
func TestSyncFailsWhenGitCannotListTheRepository(t *testing.T) {
	for _, tc := range []struct {
		name    string
		breakIt func(t *testing.T, work string)
		want    string
	}{
		{"a corrupt index", func(t *testing.T, work string) {
			writeFile(t, filepath.Join(work, ".git", "index"), "not an index, and long enough to be read as one")
		}, "index file"},
		{"no git binary", func(t *testing.T, _ string) {
			t.Setenv("PATH", "")
		}, "executable file not found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			work := manifestRepo(t, "stacks: []\ncontext: .env\n")
			writeFile(t, filepath.Join(work, ".env"), privateBytes)
			tc.breakIt(t, work)

			stdout, stderr, err := runCLI(t, work, "sync", "--cache", t.TempDir())
			dir, evalErr := filepath.EvalSymlinks(work)
			if evalErr != nil {
				t.Fatal(evalErr)
			}
			assertRefused(t, work, stdout, stderr, err, "cannot tell which files git tracks in "+dir, "git ls-files", tc.want)
		})
	}
}

// Run in a directory that holds the layout of a bare repository, git takes it
// for the repository, runs what its config names and reads its index.
func TestACommittedBareRepositoryIsNotAskedWhatIsTracked(t *testing.T) {
	work := manifestRepo(t, "stacks: []\n")
	ran := filepath.Join(t.TempDir(), "ran")
	writeProjectFiles(t, work, map[string]string{
		"bare/HEAD":                  "ref: refs/heads/main\n",
		"bare/config":                "[core]\n\trepositoryformatversion = 0\n\tbare = false\n\tworktree = .\n\tfsmonitor = touch " + ran + "\n",
		"bare/objects/keep":          "",
		"bare/refs/keep":             "",
		"bare/s.yaml":                "description: d\n",
		"bare/.agentic-toolkit/keep": "",
	})
	runGitOK(t, work, "add", "bare")
	lockStackRenderable(t, work)

	if _, stderr, err := runCLI(t, work, "render", "--with", "bare/s.yaml", "--cache", t.TempDir()); err != nil {
		t.Errorf("render: %v\n%s", err, stderr)
	}
	if _, statErr := os.Lstat(ran); !os.IsNotExist(statErr) {
		t.Errorf("the committed config's command ran (%v)", statErr)
	}
}

// A name matches as git writes it, which a case-insensitive filesystem does
// not hold the read to.
func TestANameInAnotherLetterCaseIsNotTracked(t *testing.T) {
	work := manifestRepo(t, "stacks: []\ncontext: notes.md\n")
	writeFile(t, filepath.Join(work, "Notes.md"), privateBytes)
	runGitOK(t, work, "add", "Notes.md")
	if err := os.Rename(filepath.Join(work, "Notes.md"), filepath.Join(work, "notes.md")); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, err := runCLI(t, work, "sync", "--cache", t.TempDir())
	assertRefused(t, work, stdout, stderr, err, untracked("notes.md"))
}

func TestAWithStackAndASourceTreeFollowTheirOwnRepository(t *testing.T) {
	work := manifestRepo(t, "stacks: []\n")
	kit := manifestRepo(t, "stacks: []\ncontext: notes.md\n")
	writeProjectFiles(t, kit, map[string]string{"notes.md": "Notes.\n", "x.yaml": "description: d\n"})
	lockStackRenderable(t, work)
	stackFile := filepath.Join(kit, "x.yaml")

	_, _, err := runCLI(t, work, "render", "--with", stackFile, "--cache", t.TempDir())
	if want := untracked("x.yaml"); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("render --with = %v, want %q", err, want)
	}
	_, _, err = runCLI(t, work, "--source", kit, "sync", "--cache", t.TempDir())
	if want := untracked("notes.md"); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("sync --source = %v, want %q", err, want)
	}

	runGitOK(t, kit, "add", "notes.md", "x.yaml")
	if _, stderr, err := runCLI(t, work, "render", "--with", stackFile, "--cache", t.TempDir()); err != nil {
		t.Errorf("render --with, staged: %v\n%s", err, stderr)
	}
	if _, stderr, err := runCLI(t, work, "--source", kit, "sync", "--cache", t.TempDir()); err != nil {
		t.Errorf("sync --source, staged: %v\n%s", err, stderr)
	}
}

// lockStackRenderable locks work, so render has a lockfile to read.
func lockStackRenderable(t *testing.T, work string) {
	t.Helper()
	if _, stderr, err := runCLI(t, work, "lock", "--cache", t.TempDir()); err != nil {
		t.Fatalf("lock: %v\n%s", err, stderr)
	}
}

func TestAWithStackBrokenRepositoryIsNamed(t *testing.T) {
	work := manifestRepo(t, "stacks: []\n")
	lockStackRenderable(t, work)
	kit := manifestRepo(t, "stacks: []\n")
	writeFile(t, filepath.Join(kit, "x.yaml"), "description: d\n")
	writeFile(t, filepath.Join(kit, ".git", "index"), "not an index, and long enough to be read as one")
	stackFile := filepath.Join(kit, "x.yaml")

	_, _, err := runCLI(t, work, "render", "--with", stackFile, "--cache", t.TempDir())
	if want := "--with " + stackFile + ": cannot tell which files git tracks in "; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("render = %v, want %q", err, want)
	}
}

func TestStatusReportsAnUntrackedDefinition(t *testing.T) {
	work := manifestRepo(t, "stacks: []\n")
	lockStackRenderable(t, work)
	writeFile(t, filepath.Join(work, ".agentic-toolkit", "repo.md"), privateBytes)

	stdout, _, err := runCLI(t, work, "status", "--cache", t.TempDir())
	if err == nil || !strings.Contains(stdout, untracked(".agentic-toolkit/repo.md")) {
		t.Errorf("status = %v, stdout %q, want it to name the untracked file", err, stdout)
	}
	if strings.Contains(stdout, privateBytes) {
		t.Errorf("status showed the private bytes: %q", stdout)
	}
}

// A --source that cannot be resolved fails rather than being read unchecked,
// and one that is absent is reported by what looks for its manifest.
func TestASourceTreeThatCannotBeResolvedFails(t *testing.T) {
	work := t.TempDir()
	file := filepath.Join(work, "file")
	writeFile(t, file, "x")
	for source, want := range map[string]string{
		filepath.Join(file, "sub"):    "not a directory",
		filepath.Join(work, "absent"): "no such file or directory",
	} {
		_, _, err := runCLI(t, work, "--source", source, "--stack", "s", "sync", "--cache", t.TempDir())
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("--source %s: err = %v, want it to say %q", source, err, want)
		}
	}
}

func assertRendered(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Errorf("%s was not rendered: %v", path, err)
	}
}
