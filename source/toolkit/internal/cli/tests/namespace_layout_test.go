package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// legacyRepo lays out a working tree holding the entry manifest and its
// lockfile at the repository root, outside the Toolkit namespace, as a git
// repository whose index tracks the files named in tracked.
func legacyRepo(t *testing.T, tracked ...string) string {
	t.Helper()
	work := t.TempDir()
	writeFile(t, filepath.Join(work, ".agentic-toolkit.yaml"), "stacks: []\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit.lock.yaml"), emptyLockfile)
	runGitOK(t, work, "init", "-q")
	if len(tracked) > 0 {
		runGitOK(t, work, append([]string{"add", "--"}, tracked...)...)
	}
	return work
}

func TestTheRootLevelLayoutIsRefusedWithTheGitMvThatMovesATrackedFile(t *testing.T) {
	work := legacyRepo(t, ".agentic-toolkit.yaml", ".agentic-toolkit.lock.yaml")
	cache := t.TempDir()
	for _, args := range [][]string{
		{"render", "--cache", cache},
		{"lock", "--cache", cache},
		{"status", "--cache", cache},
		{"plan", "--cache", cache},
		{"fetch", "--cache", cache},
		{"sync", "--cache", cache},
		{"workflow", "show", "triage", "--cache", cache},
		{"bump", "check", "--cache", cache},
		{"init"},
	} {
		_, _, err := runCLI(t, work, args...)
		if err == nil {
			t.Errorf("%v ran over the root-level layout", args)
			continue
		}
		want := "mkdir -p .agentic-toolkit && git mv .agentic-toolkit.yaml .agentic-toolkit/manifest.yaml && git mv .agentic-toolkit.lock.yaml .agentic-toolkit/lock.yaml"
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%v: refusal lacks %q:\n%v", args, want, err)
		}
	}
	if _, err := os.Stat(filepath.Join(work, ".agentic-toolkit")); err == nil {
		t.Error("a refused command created the Toolkit namespace")
	}
}

func TestTheRootLevelLayoutIsRefusedWithAPlainMvForAnUntrackedFile(t *testing.T) {
	work := legacyRepo(t, ".agentic-toolkit.yaml")
	_, _, err := runCLI(t, work, "render", "--cache", t.TempDir())
	if err == nil {
		t.Fatal("render ran over the root-level layout")
	}
	for _, want := range []string{
		"git mv .agentic-toolkit.yaml .agentic-toolkit/manifest.yaml",
		"&& mv .agentic-toolkit.lock.yaml .agentic-toolkit/lock.yaml",
		"legacy_layout",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal lacks %q:\n%v", want, err)
		}
	}
}

func TestTheRootLevelLayoutOutsideAGitRepositoryIsRefusedWithMv(t *testing.T) {
	work := t.TempDir()
	writeFile(t, filepath.Join(work, ".agentic-toolkit.lock.yaml"), emptyLockfile)
	_, _, err := runCLI(t, work, "status", "--cache", t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "mkdir -p .agentic-toolkit && mv .agentic-toolkit.lock.yaml .agentic-toolkit/lock.yaml") {
		t.Errorf("a lone root-level lockfile was not refused with mv: %v", err)
	}
}

// A working tree holding both layouts is refused too: agtk would otherwise
// read one and leave the other to drift, and the remedy is to remove the
// root-level copy rather than move it over the namespace's.
func TestBothLayoutsAreRefused(t *testing.T) {
	work := legacyRepo(t, ".agentic-toolkit.yaml")
	writeFile(t, filepath.Join(work, ".agentic-toolkit", "manifest.yaml"), "stacks: []\n")
	writeFile(t, filepath.Join(work, ".agentic-toolkit", "lock.yaml"), emptyLockfile)

	_, _, err := runCLI(t, work, "render", "--cache", t.TempDir())
	if err == nil {
		t.Fatal("render ran with both layouts present")
	}
	for _, want := range []string{"git rm .agentic-toolkit.yaml", "rm .agentic-toolkit.lock.yaml"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal lacks %q:\n%v", want, err)
		}
	}
	if strings.Contains(err.Error(), "mkdir") {
		t.Errorf("refusal creates a namespace that exists:\n%v", err)
	}
}

// --config names its manifest itself, whatever the file is called, so a
// manifest named like the root-level one is read rather than refused. It sits
// outside any .agentic-toolkit/ directory, so its lockfile is named after it
// and the paths it names resolve from its own directory.
func TestAnExplicitConfigNamedLikeTheRootLevelManifestIsRead(t *testing.T) {
	work := t.TempDir()
	config := filepath.Join(work, ".agentic-toolkit.yaml")
	writeFile(t, config, "root: agentic\nstacks: []\n")
	writeFile(t, filepath.Join(work, "agentic", "workflows", "triage.yaml"), workflowBody("triage", "Triage"))

	if _, _, err := runCLI(t, work, "--config", config, "lock", "--cache", t.TempDir()); err != nil {
		t.Fatalf("lock --config .agentic-toolkit.yaml: %v", err)
	}
	if _, err := os.Stat(filepath.Join(work, ".agentic-toolkit.lock.yaml")); err != nil {
		t.Errorf("lockfile not written beside the manifest under its stem: %v", err)
	}
	stdout, _, err := runCLI(t, work, "--config", config, "workflow", "show", "triage", "--cache", t.TempDir())
	if err != nil {
		t.Fatalf("workflow show --config .agentic-toolkit.yaml: %v", err)
	}
	if !strings.Contains(stdout, "name: Triage") {
		t.Errorf("workflow show did not read the root its own directory holds:\n%s", stdout)
	}
}

// A manifest outside any .agentic-toolkit/ directory roots its paths at its
// own directory and gets <stem>.lock.yaml beside it, so a second manifest in
// the same directory never shares its lockfile.
func TestAnOutsideConfigRootsItsPathsAtItsOwnDirectory(t *testing.T) {
	work := t.TempDir()
	ci := filepath.Join(work, "ci")
	config := filepath.Join(ci, "ci.yaml")
	writeFile(t, config, "root: agentic\nstacks: []\n")
	writeFile(t, filepath.Join(ci, "agentic", "workflows", "triage.yaml"), workflowBody("triage", "From ci"))
	writeFile(t, filepath.Join(work, "agentic", "workflows", "triage.yaml"), workflowBody("triage", "From the cwd"))

	if _, _, err := runCLI(t, work, "--config", config, "lock", "--cache", t.TempDir()); err != nil {
		t.Fatalf("lock --config: %v", err)
	}
	if _, err := os.Stat(filepath.Join(ci, "ci.lock.yaml")); err != nil {
		t.Errorf("lockfile not written as ci.lock.yaml beside the manifest: %v", err)
	}
	for _, stray := range []string{filepath.Join(ci, ".agentic-toolkit"), filepath.Join(work, ".agentic-toolkit")} {
		if _, err := os.Stat(stray); err == nil {
			t.Errorf("%s created for a manifest outside the namespace", stray)
		}
	}
	stdout, _, err := runCLI(t, work, "--config", config, "workflow", "show", "triage", "--cache", t.TempDir())
	if err != nil {
		t.Fatalf("workflow show --config: %v", err)
	}
	if !strings.Contains(stdout, "name: From ci") {
		t.Errorf("workflow show did not resolve root: from the manifest's own directory:\n%s", stdout)
	}
}

// --source writes the lockfile into the apply directory's namespace, which a
// fresh apply directory does not have yet.
func TestLockFromASourceWritesTheLockfileIntoAFreshApplyDirectory(t *testing.T) {
	source := t.TempDir()
	writeFile(t, filepath.Join(source, ".agentic-toolkit", "manifest.yaml"), "stacks: []\n")
	apply := t.TempDir()

	if _, _, err := runCLI(t, apply, "--source", source, "lock", "--cache", t.TempDir()); err != nil {
		t.Fatalf("lock --source: %v", err)
	}
	if _, err := os.Stat(filepath.Join(apply, ".agentic-toolkit", "lock.yaml")); err != nil {
		t.Errorf("lockfile not written into the apply directory: %v", err)
	}
	if _, err := os.Stat(filepath.Join(source, ".agentic-toolkit", "lock.yaml")); err == nil {
		t.Error("lockfile written into the source tree")
	}
}

// The commands a session hook runs warn in one line and do nothing else over
// the root-level layout: a failing hook reads as broken tooling, and one that
// carried on would report a store the repo may not have configured.
func TestMemoryHooksWarnAndSkipOverTheRootLevelLayout(t *testing.T) {
	for _, sub := range []string{"stats", "candidates"} {
		t.Run(sub, func(t *testing.T) {
			work := legacyRepo(t)
			stdout, stderr, err := runCLI(t, work, "memory", sub)
			if err != nil {
				t.Fatalf("memory %s exited non-zero: %v", sub, err)
			}
			if stdout != "" {
				t.Errorf("memory %s reported a store:\n%s", sub, stdout)
			}
			if strings.Count(stderr, "\n") != 1 || !strings.Contains(stderr, "mv .agentic-toolkit.yaml .agentic-toolkit/manifest.yaml") {
				t.Errorf("stderr is not one line naming the move:\n%s", stderr)
			}
			if _, err := os.Stat(filepath.Join(work, ".memory")); err == nil {
				t.Error("a store was created")
			}
		})
	}
}

// A memory command no hook runs refuses like every other command.
func TestMemoryCommandsOutsideHooksRefuseTheRootLevelLayout(t *testing.T) {
	work := legacyRepo(t)
	_, _, err := runCLI(t, work, "memory", "index")
	if err == nil || !strings.Contains(err.Error(), "mv .agentic-toolkit.yaml .agentic-toolkit/manifest.yaml") {
		t.Errorf("memory index was not refused with the move: %v", err)
	}
	if _, err := os.Stat(filepath.Join(work, ".memory")); err == nil {
		t.Error("a store was created")
	}
}

const layoutSkill = "---\ndescription: A skill the layout tests place.\n---\n\nBody.\n"

// oldLayoutRepo lays out a git working tree with the entry manifest (body
// manifest) in the Toolkit namespace and files elsewhere, staging the paths
// in tracked.
func oldLayoutRepo(t *testing.T, manifest string, files map[string]string, tracked ...string) string {
	t.Helper()
	work := t.TempDir()
	writeFile(t, filepath.Join(work, ".agentic-toolkit", "manifest.yaml"), manifest)
	for name, body := range files {
		writeFile(t, filepath.Join(work, filepath.FromSlash(name)), body)
	}
	runGitOK(t, work, "init", "-q")
	if len(tracked) > 0 {
		runGitOK(t, work, append([]string{"add", "--"}, tracked...)...)
	}
	return work
}

// renderRefusal runs render in work and returns the refusal it fails with.
func renderRefusal(t *testing.T, work string) string {
	t.Helper()
	_, _, err := runCLI(t, work, "render", "--cache", t.TempDir())
	if err == nil {
		t.Fatal("render ran over the old layout")
	}
	if !strings.Contains(err.Error(), "legacy_layout") {
		t.Fatalf("render failed, but not with the layout refusal:\n%v", err)
	}
	return err.Error()
}

// renderIsNotRefused runs render in work and fails the test only when it is
// refused for its layout.
func renderIsNotRefused(t *testing.T, work string) {
	t.Helper()
	_, _, err := runCLI(t, work, "render", "--cache", t.TempDir())
	if err != nil && strings.Contains(err.Error(), "legacy_layout") {
		t.Errorf("render refused a layout the repo chose:\n%v", err)
	}
}

func TestTheOldDirectoryLayoutIsRefusedWithTheMovesIntoTheNamespace(t *testing.T) {
	work := oldLayoutRepo(t, "stacks: []\n", map[string]string{
		"agentic/skills/own/SKILL.md":        layoutSkill,
		".memory/notes/a-note.md":            "note\n",
		"definitions/skills/shared/SKILL.md": layoutSkill,
		"stacks/default.yaml":                "skills:\n  - shared\n",
	}, "agentic", ".memory", "definitions", "stacks")

	msg := renderRefusal(t, work)
	want := "git mv agentic .agentic-toolkit/definitions && git mv .memory .agentic-toolkit/memory && git mv definitions .agentic-toolkit/catalog && git mv stacks .agentic-toolkit/catalog/stacks"
	if !strings.Contains(msg, want) {
		t.Errorf("refusal lacks %q:\n%s", want, msg)
	}
	if strings.Contains(msg, "mkdir") {
		t.Errorf("refusal creates a directory that exists or that a move creates:\n%s", msg)
	}
}

// A directory git does not track, such as a store holding only candidates,
// gets a plain mv: git mv refuses a path outside the index.
func TestAnUntrackedOldDirectoryIsRefusedWithAPlainMv(t *testing.T) {
	work := oldLayoutRepo(t, "stacks: []\n", map[string]string{
		"agentic/skills/own/SKILL.md":     layoutSkill,
		".memory/candidates/a-finding.md": "finding\n",
	}, "agentic")

	msg := renderRefusal(t, work)
	want := "git mv agentic .agentic-toolkit/definitions && mv .memory .agentic-toolkit/memory"
	if !strings.Contains(msg, want) {
		t.Errorf("refusal lacks %q:\n%s", want, msg)
	}
}

// Every legacy path in one tree is named in one refusal, the directory a move
// needs created first.
func TestTheRootLevelManifestAndAnOldStacksDirectoryAreRefusedTogether(t *testing.T) {
	work := t.TempDir()
	writeFile(t, filepath.Join(work, ".agentic-toolkit.yaml"), "stacks: []\n")
	writeFile(t, filepath.Join(work, "stacks", "default.yaml"), "extends:\n  - ./base.yaml\n")

	msg := renderRefusal(t, work)
	want := "mkdir -p .agentic-toolkit/catalog && mv .agentic-toolkit.yaml .agentic-toolkit/manifest.yaml && mv stacks .agentic-toolkit/catalog/stacks"
	if !strings.Contains(msg, want) {
		t.Errorf("refusal lacks %q:\n%s", want, msg)
	}
}

// With both layouts present no command is safe to suggest: either directory
// may hold what the other lacks.
func TestBothDirectoryLayoutsAreRefusedWithAMergeByHand(t *testing.T) {
	work := oldLayoutRepo(t, "stacks: []\n", map[string]string{
		"agentic/skills/own/SKILL.md":                      layoutSkill,
		".agentic-toolkit/definitions/skills/new/SKILL.md": layoutSkill,
		".memory/notes/a-note.md":                          "note\n",
	}, "agentic", ".memory")

	msg := renderRefusal(t, work)
	for _, want := range []string{
		"git mv .memory .agentic-toolkit/memory",
		"merge by hand agentic/ into .agentic-toolkit/definitions/",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("refusal lacks %q:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, "mv agentic") {
		t.Errorf("refusal moves a directory over its replacement:\n%s", msg)
	}
}

// A refusal names only the steps it has: one with nothing to move ends on the
// merge, and one with nothing to merge ends on the moves.
func TestARefusalNamesOnlyTheStepsItHas(t *testing.T) {
	t.Run("merge only", func(t *testing.T) {
		work := oldLayoutRepo(t, "stacks: []\n", map[string]string{
			"agentic/skills/own/SKILL.md":                      layoutSkill,
			".agentic-toolkit/definitions/skills/new/SKILL.md": layoutSkill,
		}, "agentic")
		msg := renderRefusal(t, work)
		want := "not from agentic/; merge by hand agentic/ into .agentic-toolkit/definitions/"
		if !strings.HasSuffix(msg, want) {
			t.Errorf("refusal does not end %q:\n%s", want, msg)
		}
		if strings.Contains(msg, "run `") {
			t.Errorf("refusal names a command with nothing to move:\n%s", msg)
		}
	})
	t.Run("move only", func(t *testing.T) {
		work := oldLayoutRepo(t, "stacks: []\n", map[string]string{
			"agentic/skills/own/SKILL.md": layoutSkill,
		}, "agentic")
		msg := renderRefusal(t, work)
		want := "not from agentic/; from " + work + ", run `git mv agentic .agentic-toolkit/definitions`"
		if !strings.HasSuffix(msg, want) {
			t.Errorf("refusal does not end %q:\n%s", want, msg)
		}
		if strings.Contains(msg, "merge by hand") {
			t.Errorf("refusal names a merge with nothing to merge:\n%s", msg)
		}
	})
}

// The directories are judged against the manifest's fields, so without a
// manifest that decodes there is nothing to judge them by: a repo with no
// manifest is not agtk's, and an undecodable one is reported by the command
// that reads it.
func TestAnOldDirectoryIsNotJudgedWithoutAManifest(t *testing.T) {
	t.Run("absent", func(t *testing.T) {
		work := t.TempDir()
		writeFile(t, filepath.Join(work, "agentic", "skills", "own", "SKILL.md"), layoutSkill)
		renderIsNotRefused(t, work)
	})
	t.Run("undecodable", func(t *testing.T) {
		work := oldLayoutRepo(t, "stacks: [\n", map[string]string{
			"agentic/skills/own/SKILL.md": layoutSkill,
		}, "agentic")
		_, _, err := runCLI(t, work, "render", "--cache", t.TempDir())
		if err == nil {
			t.Fatal("render ran over an undecodable manifest")
		}
		if strings.Contains(err.Error(), "legacy_layout") {
			t.Errorf("an undecodable manifest's directories were judged:\n%v", err)
		}
	})
}

// A path the manifest or a stack sets is the repo's decision, not the old
// default, so the directory it names is never asked to move.
func TestAnOldDirectoryTheRepoNamesIsNotRefused(t *testing.T) {
	t.Run("root and memory.root", func(t *testing.T) {
		work := oldLayoutRepo(t, "root: agentic\nmemory:\n  root: .memory\n", map[string]string{
			"agentic/skills/own/SKILL.md": layoutSkill,
			".memory/notes/a-note.md":     "note\n",
		}, "agentic", ".memory")
		renderIsNotRefused(t, work)
	})
	t.Run("bump.catalog", func(t *testing.T) {
		work := oldLayoutRepo(t, "bump:\n  catalog: definitions\n", map[string]string{
			"definitions/skills/shared/SKILL.md": layoutSkill,
			"stacks/default.yaml":                "skills:\n  - shared\n",
		}, "definitions", "stacks")
		renderIsNotRefused(t, work)
	})
	t.Run("a stack's root", func(t *testing.T) {
		work := oldLayoutRepo(t, "stacks: []\n", map[string]string{
			"definitions/skills/shared/SKILL.md": layoutSkill,
			"stacks/default.yaml":                "root: definitions\nskills:\n  - shared\n",
		}, "definitions", "stacks")
		renderIsNotRefused(t, work)
	})
	t.Run("a listed local stack's root", func(t *testing.T) {
		work := oldLayoutRepo(t, "stacks:\n  - ./tooling/stack.yaml\n", map[string]string{
			"definitions/skills/foo/SKILL.md": layoutSkill,
			"tooling/stack.yaml":              "root: ./definitions\nskills:\n  - foo\n",
		}, "definitions", "tooling")
		renderIsNotRefused(t, work)
	})
	t.Run("a namespace catalog stack's root", func(t *testing.T) {
		work := oldLayoutRepo(t, "stacks: []\n", map[string]string{
			"definitions/skills/foo/SKILL.md":              layoutSkill,
			".agentic-toolkit/catalog/stacks/default.yaml": "root: definitions\nskills:\n  - foo\n",
		}, "definitions")
		renderIsNotRefused(t, work)
	})
}

// definitions/ and stacks/ are common names: only a directory with a
// catalog's shape is asked to move. A stack is recognised by its keys, as
// stack.HasStackShape judges them, however wrong the rest of it is.
func TestOnlyADirectoryShapedLikeTheCatalogIsRefused(t *testing.T) {
	t.Run("other content", func(t *testing.T) {
		work := oldLayoutRepo(t, "stacks: []\n", map[string]string{
			"definitions/schema.json": "{}\n",
			"stacks/network.yaml":     "AWSTemplateFormatVersion: \"2010-09-09\"\nResources:\n  Vpc:\n    Type: AWS::EC2::VPC\n",
		}, "definitions", "stacks")
		renderIsNotRefused(t, work)
	})
	t.Run("a category directory holding no definition", func(t *testing.T) {
		work := oldLayoutRepo(t, "stacks: []\n", map[string]string{
			"definitions/hooks/useAuth.ts":      "export function useAuth() {}\n",
			"definitions/skills/notes/draft.md": "A file where no SKILL.md is.\n",
		}, "definitions")
		renderIsNotRefused(t, work)
	})
	t.Run("a category directory holding a definition", func(t *testing.T) {
		work := oldLayoutRepo(t, "stacks: []\n", map[string]string{
			"definitions/hooks/useAuth.ts":    "export function useAuth() {}\n",
			"definitions/skills/foo/SKILL.md": layoutSkill,
		}, "definitions")
		msg := renderRefusal(t, work)
		if !strings.Contains(msg, "git mv definitions .agentic-toolkit/catalog") {
			t.Errorf("refusal lacks the catalog move:\n%s", msg)
		}
	})
	t.Run("a stack with a mistake", func(t *testing.T) {
		work := oldLayoutRepo(t, "stacks: []\n", map[string]string{
			"stacks/default.yaml": "extends:\n  - ./base.yaml\nskills: shared\ndescripton: misspelt\n",
		}, "stacks")
		msg := renderRefusal(t, work)
		if !strings.Contains(msg, "git mv stacks .agentic-toolkit/catalog/stacks") {
			t.Errorf("refusal lacks the stacks move:\n%s", msg)
		}
	})
	t.Run("a stack written as .yml", func(t *testing.T) {
		work := oldLayoutRepo(t, "stacks: []\n", map[string]string{
			"stacks/default.yml": "skills:\n  - shared\n",
		}, "stacks")
		msg := renderRefusal(t, work)
		if !strings.Contains(msg, "git mv stacks .agentic-toolkit/catalog/stacks") {
			t.Errorf("refusal lacks the stacks move:\n%s", msg)
		}
	})
}

// A definitions/ is a catalog when one category directory holds an entry
// point where the catalog layout puts it, whatever the category.
func TestAnEntryPointOfAnyCategoryMakesACatalog(t *testing.T) {
	for name, tc := range map[string]struct {
		file    string
		catalog bool
	}{
		"an agent":                       {"definitions/agents/reviewer/AGENT.md", true},
		"a rule":                         {"definitions/rules/style.md", true},
		"an instruction":                 {"definitions/instructions/notes.md", true},
		"a command":                      {"definitions/commands/lint.md", true},
		"a nested command":               {"definitions/commands/git/commit.md", true},
		"a hook":                         {"definitions/hooks/log-tools.yaml", true},
		"an MCP server written as .yml":  {"definitions/mcp/filesystem.yml", true},
		"a setting":                      {"definitions/settings/deny.yaml", true},
		"a workflow":                     {"definitions/workflows/triage.yaml", true},
		"an agent directory without one": {"definitions/agents/reviewer/README.md", false},
		"a rule directory":               {"definitions/rules/team/style.md", false},
		"a command of another kind":      {"definitions/commands/git/commit.txt", false},
		"a hook directory":               {"definitions/hooks/auth/useAuth.yaml", false},
	} {
		t.Run(name, func(t *testing.T) {
			work := oldLayoutRepo(t, "stacks: []\n", map[string]string{tc.file: layoutSkill}, "definitions")
			if !tc.catalog {
				renderIsNotRefused(t, work)
				return
			}
			msg := renderRefusal(t, work)
			if !strings.Contains(msg, "git mv definitions .agentic-toolkit/catalog") {
				t.Errorf("refusal lacks the catalog move:\n%s", msg)
			}
		})
	}
}

// Only a stack that decodes can name the catalog's directory as its root: a
// stack file that is not valid YAML, a listed local stack that is absent and a
// listed remote stack exempt nothing, and a root stacks/ holding no decodable
// stack is not asked to move.
func TestAStackThatCannotBeReadExemptsNothing(t *testing.T) {
	work := oldLayoutRepo(t, "stacks:\n  - ./tooling/missing.yaml\n  - github.com/owner/repo.git/stacks/default.yaml@main\n", map[string]string{
		"definitions/skills/foo/SKILL.md": layoutSkill,
		"stacks/broken.yaml":              "root: definitions\nskills: [unterminated\n",
	}, "definitions", "stacks")
	msg := renderRefusal(t, work)
	if !strings.Contains(msg, "git mv definitions .agentic-toolkit/catalog") {
		t.Errorf("refusal lacks the catalog move:\n%s", msg)
	}
	if strings.Contains(msg, "mv stacks") {
		t.Errorf("refusal moves a stacks/ holding no stack:\n%s", msg)
	}
}

// A Kubernetes Role carries `rules`, a category's name, beside keys no Stack
// declares. Read as a stack it sets no root, and every command would be
// refused with a move of a directory that holds no stack at all.
func TestAKubernetesRoleInStacksIsNotRefused(t *testing.T) {
	work := oldLayoutRepo(t, "stacks: []\n", map[string]string{
		"stacks/rbac.yaml": "apiVersion: rbac.authorization.k8s.io/v1\nkind: Role\nmetadata:\n  name: reader\nrules:\n  - apiGroups: [\"\"]\n    resources: [pods]\n    verbs: [get]\n",
	}, "stacks")
	renderIsNotRefused(t, work)
}

// A stack whose root is the default, in a source that keeps its catalog in a
// root definitions/, fails naming the layout and the move, not each name it
// could not find. That is how a pin of a remote repo in the old layout fails.
func TestAStackOverAnOldCatalogFailsNamingTheMove(t *testing.T) {
	t.Run("remote", func(t *testing.T) {
		src := t.TempDir()
		writeFile(t, filepath.Join(src, "definitions", "skills", "foo", "SKILL.md"), layoutSkill)
		writeFile(t, filepath.Join(src, "stacks", "default.yaml"), "skills:\n  - foo\n")
		url, _ := fixtureRepoFromDir(t, src)
		work := t.TempDir()
		writeFile(t, filepath.Join(work, ".agentic-toolkit", "manifest.yaml"), "stacks:\n  - "+url+"/stacks/default.yaml@main\n")

		_, _, err := runCLI(t, work, "lock", "--cache", t.TempDir())
		if err == nil {
			t.Fatal("lock resolved a stack over an old catalog")
		}
		for _, want := range []string{"outside the toolkit namespace", "git mv definitions .agentic-toolkit/catalog", "pin a ref"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("failure lacks %q:\n%v", want, err)
			}
		}
	})
	t.Run("local", func(t *testing.T) {
		work := oldLayoutRepo(t, "stacks:\n  - ./tooling/stack.yaml\nbump:\n  catalog: definitions\n", map[string]string{
			"definitions/skills/foo/SKILL.md": layoutSkill,
			"tooling/stack.yaml":              "skills:\n  - foo\n",
		})
		_, _, err := runCLI(t, work, "lock", "--cache", t.TempDir())
		if err == nil {
			t.Fatal("lock resolved a stack over an old catalog")
		}
		for _, want := range []string{"outside the toolkit namespace", "git mv definitions .agentic-toolkit/catalog", "root: definitions"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("failure lacks %q:\n%v", want, err)
			}
		}
	})
}
