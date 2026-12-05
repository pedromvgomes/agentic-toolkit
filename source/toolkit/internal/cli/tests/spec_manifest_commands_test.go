package tests

import (
	"bytes"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/cli"
)

// frontRun is what one front of a command wrote and exited with, its working
// and cache directories replaced by placeholders so two runs in different
// directories compare.
type frontRun struct {
	code   int
	stdout string
	tree   []string
}

// manifestScenario is one command line run against both fronts of a command.
type manifestScenario struct {
	name string
	// repo lays out the working directory; url and sha name the fixture source.
	repo func(t *testing.T, work, cache, url, sha string)
	// args are the arguments, "<cache>" standing for the cache directory.
	args     []string
	wantCode int
}

// withLockfile writes the entry manifest and a lockfile pinning the fixture.
func withLockfile(t *testing.T, work, _, url, sha string) {
	t.Helper()
	writeEntryManifest(t, work, url, "main")
	writeLockfile(t, filepath.Join(work, ".agentic-toolkit.lock.yaml"), url, "main", sha)
}

// withManifest writes the entry manifest alone.
func withManifest(t *testing.T, work, _, url, _ string) {
	t.Helper()
	writeEntryManifest(t, work, url, "main")
}

// withRendered pins the fixture, hydrates the cache and renders it.
func withRendered(t *testing.T, work, cache, url, sha string) {
	t.Helper()
	withLockfile(t, work, cache, url, sha)
	for _, cmd := range []string{"fetch", "render"} {
		if _, _, err := runCLI(t, work, cmd, "--cache", cache); err != nil {
			t.Fatalf("%s: %v", cmd, err)
		}
	}
}

// withDrift renders the fixture, then removes a file the render tracked.
func withDrift(t *testing.T, work, cache, url, sha string) {
	t.Helper()
	withRendered(t, work, cache, url, sha)
	writeFile(t, filepath.Join(work, ".claude", "skills", "foo", "SKILL.md"), "edited\n")
}

func withWorkflow(t *testing.T, work, _, _, _ string) {
	t.Helper()
	writeFile(t, filepath.Join(work, ".agentic-toolkit.yaml"), "stacks: []\n")
	writeFile(t, filepath.Join(work, "agentic", "workflows", "release.yaml"), workflowBody("release", "Release"))
	writeFile(t, filepath.Join(work, ".agentic-toolkit.lock.yaml"), emptyLockfile)
}

func none(*testing.T, string, string, string, string) {}

func manifestScenarios() []manifestScenario {
	return []manifestScenario{
		{"init", none, []string{"init"}, 0},
		{"init with stacks", none, []string{"init", "--stacks", "github.com/o/r.git/stacks/default.yaml@main"}, 0},
		{"init over an existing file", withManifest, []string{"init"}, 1},
		{"init forced over an existing file", withManifest, []string{"init", "-f"}, 0},
		{"init with source", none, []string{"init", "--source", "tree"}, 1},
		{"lock", withManifest, []string{"lock", "--cache", "<cache>"}, 0},
		{"lock json", withManifest, []string{"lock", "--json", "--cache", "<cache>"}, 0},
		{"lock without a manifest", none, []string{"lock", "--cache", "<cache>"}, 1},
		{"lock frozen without a lockfile", withManifest, []string{"lock", "--frozen", "--json", "--cache", "<cache>"}, 1},
		{"lock frozen against a lockfile that would change", withRendered, []string{"lock", "--frozen", "--cache", "<cache>"}, 1},
		{"fetch", withLockfile, []string{"fetch", "--cache", "<cache>"}, 0},
		{"fetch without a lockfile", withManifest, []string{"fetch", "--cache", "<cache>"}, 1},
		{"plan", withLockfile, []string{"plan", "--cache", "<cache>"}, 0},
		{"plan json", withLockfile, []string{"plan", "--json", "--quiet", "--cache", "<cache>"}, 0},
		{"plan without a lockfile", withManifest, []string{"plan", "--cache", "<cache>"}, 1},
		{"render", withLockfile, []string{"render", "--cache", "<cache>"}, 0},
		{"render dry run", withLockfile, []string{"render", "--dry-run", "--cache", "<cache>"}, 0},
		{"render with an invalid scope", withLockfile, []string{"render", "--scope", "bogus", "--cache", "<cache>"}, 1},
		{"sync", withManifest, []string{"sync", "--cache", "<cache>"}, 0},
		{"sync dry run", withLockfile, []string{"sync", "--dry-run", "--cache", "<cache>"}, 0},
		{"status clean", withRendered, []string{"status", "--cache", "<cache>"}, 0},
		{"status json clean", withRendered, []string{"status", "--json", "--cache", "<cache>"}, 0},
		{"status without a lockfile", withManifest, []string{"status", "--cache", "<cache>"}, 1},
		{"status drift", withDrift, []string{"status", "--cache", "<cache>"}, 1},
		{"status json drift", withDrift, []string{"status", "--json", "--cache", "<cache>"}, 1},
		{"workflow show", withWorkflow, []string{"workflow", "show", "release", "--cache", "<cache>"}, 0},
		{"workflow show json", withWorkflow, []string{"workflow", "show", "release", "--json", "--cache", "<cache>"}, 0},
		{"workflow show unknown id", withWorkflow, []string{"workflow", "show", "nope", "--cache", "<cache>"}, 1},
		{"workflow schema", none, []string{"workflow", "schema"}, 0},
	}
}

// runFront runs args against one front in a fresh working directory laid out
// by sc, the cobra front through ExecuteArgs and the spec front through the
// App.
func runFront(t *testing.T, sc manifestScenario, url, sha, cache string, viaSpec bool) frontRun {
	t.Helper()
	work := t.TempDir()
	sc.repo(t, work, cache, url, sha)
	args := make([]string, len(sc.args))
	for i, a := range sc.args {
		args[i] = strings.ReplaceAll(a, "<cache>", cache)
	}

	var stdout, stderr bytes.Buffer
	var code int
	if viaSpec {
		env := &spec.Env{Stdout: &stdout, Stderr: &stderr, WorkDir: work}
		code = cli.ExecuteApp(cli.Options{Env: env}, args)
	} else {
		env := &cli.Env{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, WorkDir: work}
		code = cli.ExecuteArgs(env, args)
	}
	out := strings.NewReplacer(work, "<work>", cache, "<cache>").Replace(stdout.String())
	return frontRun{code: code, stdout: out, tree: listTree(t, work)}
}

func TestEveryManifestCommandRunsTheSameUnderTheAppAsUnderCobra(t *testing.T) {
	url, sha := fixtureRepoFromDir(t, "testdata/primary")
	cache := t.TempDir()
	for _, sc := range manifestScenarios() {
		t.Run(sc.name, func(t *testing.T) {
			viaCobra := runFront(t, sc, url, sha, cache, false)
			viaSpec := runFront(t, sc, url, sha, cache, true)
			if viaCobra.code != sc.wantCode {
				t.Errorf("cobra front exited %d, want %d", viaCobra.code, sc.wantCode)
			}
			if viaSpec.code != viaCobra.code {
				t.Errorf("spec front exited %d, cobra front %d", viaSpec.code, viaCobra.code)
			}
			if viaSpec.stdout != viaCobra.stdout {
				t.Errorf("stdout differs\nspec:  %q\ncobra: %q", viaSpec.stdout, viaCobra.stdout)
			}
			if !reflect.DeepEqual(viaSpec.tree, viaCobra.tree) {
				t.Errorf("files written differ\nspec:  %v\ncobra: %v", viaSpec.tree, viaCobra.tree)
			}
		})
	}
}

func TestManifestCommandsRefuseStackWithoutSourceAsAUsageError(t *testing.T) {
	for _, args := range [][]string{{"plan", "--stack", "x"}, {"workflow", "schema", "--stack", "x"}} {
		var stderr bytes.Buffer
		env := &spec.Env{Stdout: &bytes.Buffer{}, Stderr: &stderr, WorkDir: t.TempDir()}
		if code := cli.ExecuteApp(cli.Options{Env: env}, args); code != 2 {
			t.Errorf("agtk %s exited %d, want 2: %s", strings.Join(args, " "), code, stderr.String())
		}
	}
}
