package tests

import (
	"bytes"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/cli"
	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
	"github.com/pedromvgomes/agentic-toolkit/internal/review"
)

// reviewScenario is one code-review command line run against both fronts.
type reviewScenario struct {
	name string
	// setup prepares the environment and returns the working directory one
	// front runs in. It runs once per front, so a fake that records writes
	// starts fresh.
	setup    func(t *testing.T) string
	args     []string
	stdin    string
	wantCode int
	// wantOut is text both fronts must print to stdout, empty for none.
	wantOut string
}

// reviewFrontRun is what one front wrote and exited with, the files it left in
// the working directory and the config directory, and what it wrote to stderr.
type reviewFrontRun struct {
	frontRun
	stderr string
}

var (
	commitSHA = regexp.MustCompile(`\b[0-9a-f]{40}\b`)
	// reviewScratch is the directory a review prepares its detached copy in.
	reviewScratch = regexp.MustCompile(`agtk-review-[0-9]+`)
	// promptSize is a prompt's length, which holds the working directory's.
	promptSize = regexp.MustCompile(`\([0-9]+ bytes\)`)
)

// inReviewRepo is a repository with a committed change to review.
func inReviewRepo(t *testing.T) string {
	t.Helper()
	isolatedConfig(t)
	dir, _ := reviewRepo(t)
	return dir
}

// inProject is a repository with one commit and an uncommitted README edit.
func inProject(t *testing.T) string {
	t.Helper()
	isolatedConfig(t)
	return gitProject(t, map[string]string{"README.md": "# changed\n"})
}

// inProjectWithRemote is inProject with the remote a pull request is addressed
// through.
func inProjectWithRemote(t *testing.T) string {
	t.Helper()
	work := inProject(t)
	runGit(t, work, "remote", "add", "origin", "git@github.com:acme/widgets.git")
	return work
}

// inEmptyDir is a directory no repository holds.
func inEmptyDir(t *testing.T) string {
	t.Helper()
	isolatedConfig(t)
	return t.TempDir()
}

// registeredOnGitHub is a repository whose remote is acme/widgets, on a
// machine holding an App registration, with a GitHub whose pull request 7 has
// the head "abc" and which accepts a review.
func registeredOnGitHub(t *testing.T) string {
	t.Helper()
	work := inProjectWithRemote(t)
	config := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "agentic-toolkit")
	if err := githubapp.Initialize(config, 4242, []byte(keyPEM(t))); err != nil {
		t.Fatal(err)
	}
	useGitHub(t, func(r *http.Request) (int, string) {
		switch r.Method + " " + r.URL.Path {
		case "GET /repos/acme/widgets/installation":
			return 200, `{"id": 99}`
		case "POST /app/installations/99/access_tokens":
			return 201, `{"token": "ghs_x", "expires_at": "2999-01-01T00:00:00Z"}`
		case "GET /repos/acme/widgets/pulls/7":
			return 200, `{"number": 7, "state": "open", "base": {"sha": "def", "ref": "main"}, "head": {"sha": "abc", "ref": "feature/x"}}`
		case "POST /repos/acme/widgets/pulls/7/reviews":
			return 200, `{"id": 1, "html_url": "https://github.com/acme/widgets/pull/7#pullrequestreview-1"}`
		}
		return 404, `{"message":"Not Found"}`
	})
	return work
}

const (
	relayedHead       = `{"review":{"commit_id":"abc","body":"a review","event":"COMMENT","comments":[]},"file_comments":[]}`
	relayedStaleHead  = `{"review":{"commit_id":"old","body":"a review","event":"COMMENT","comments":[]},"file_comments":[]}`
	relayedOtherEvent = `{"review":{"commit_id":"abc","body":"a review","event":"REQUEST_CHANGES","comments":[]},"file_comments":[]}`
)

func reviewScenarios() []reviewScenario {
	return []reviewScenario{
		{"signals", inEmptyDir, []string{"code-review", "signals"}, "", 0, "migrations"},

		{"panels", inProject, []string{"code-review", "panels"}, "", 0, "manifest:"},
		{"panels json", inProject, []string{"code-review", "panels", "--json"}, "", 0, "{"},
		{"panels in a posting context", inProject, []string{"code-review", "panels", "--context", "pr", "--base", "HEAD"}, "", 0, "manifest:"},
		{"panels in an unknown context", inProject, []string{"code-review", "panels", "--context", "bogus"}, "", 1, ""},
		{"panels against a base that does not resolve", inProject, []string{"code-review", "panels", "--base", "no-such-ref"}, "", 1, ""},
		{"panels outside a repository", inEmptyDir, []string{"code-review", "panels"}, "", 1, ""},

		{"explain", inProject, []string{"code-review", "explain"}, "", 0, "range:"},
		{"explain json", inProject, []string{"code-review", "explain", "--json"}, "", 0, "{"},
		{"explain a named panel", inProject, []string{"code-review", "explain", "--panel", "deep"}, "", 0, "range:"},
		{"explain an unknown panel", inProject, []string{"code-review", "explain", "--panel", "no-such-panel"}, "", 1, ""},
		{"explain an unknown context", inProject, []string{"code-review", "explain", "--context", "bogus"}, "", 1, ""},
		{"explain a pull request without a registration", inProjectWithRemote, []string{"code-review", "explain", "--pr", "7"}, "", 1, ""},
		{"explain pull request zero", inProject, []string{"code-review", "explain", "--pr", "0"}, "", 1, ""},
		{"explain a pull request and a base", inProject, []string{"code-review", "explain", "--pr", "7", "--base", "main"}, "", 1, ""},
		{"explain a pull request in another context", inProject, []string{"code-review", "explain", "--pr", "7", "--context", "worktree"}, "", 1, ""},

		{"run dry run", inReviewRepo, []string{"code-review", "run", "--dry-run", "--base", "HEAD~1"}, "", 0, "would be made"},
		{"run dry run json", inReviewRepo, []string{"code-review", "run", "--dry-run", "--json", "--base", "HEAD~1"}, "", 0, "{"},
		{"run dry run with its bounds", inReviewRepo,
			[]string{"code-review", "run", "--dry-run", "--base", "HEAD~1", "--timeout", "3m", "--max-parallel", "2"}, "", 0, "would be made"},
		{"run no post without a pull request", inReviewRepo, []string{"code-review", "run", "--no-post", "--base", "HEAD~1"}, "", 1, ""},
		{"run force without a pull request", inReviewRepo, []string{"code-review", "run", "--force", "--base", "HEAD~1"}, "", 1, ""},
		{"run full without a pull request", inReviewRepo, []string{"code-review", "run", "--full", "--base", "HEAD~1"}, "", 1, ""},
		{"run in an unknown context", inReviewRepo, []string{"code-review", "run", "--dry-run", "--context", "bogus"}, "", 1, ""},
		{"run a pull request without a registration", inProjectWithRemote, []string{"code-review", "run", "--pr", "7"}, "", 1, ""},
		{"run pull request zero", inProject, []string{"code-review", "run", "--pr", "0"}, "", 1, ""},
		{"run a pull request and a head", inProject, []string{"code-review", "run", "--pr", "7", "--head", "main"}, "", 1, ""},
		{"run a pull request with a dry run and no post", inProject, []string{"code-review", "run", "--pr", "7", "--dry-run", "--no-post"}, "", 1, ""},

		{"approve without a pull request number", inProject, []string{"code-review", "approve"}, "", 1, ""},
		{"approve without a registration", inProjectWithRemote, []string{"code-review", "approve", "--pr", "7"}, "", 1, ""},

		{"post without a pull request number", inProject, []string{"code-review", "post"}, relayedHead, 1, ""},
		{"post without a registration", inProjectWithRemote, []string{"code-review", "post", "--pr", "7"}, relayedHead, 1, ""},
		{"post", registeredOnGitHub, []string{"code-review", "post", "--pr", "7"}, relayedHead, 0, "Posted one review to acme/widgets#7"},
		{"post a review of an earlier head", registeredOnGitHub, []string{"code-review", "post", "--pr", "7"}, relayedStaleHead, 1, ""},
		{"post a review asking for another event", registeredOnGitHub, []string{"code-review", "post", "--pr", "7"}, relayedOtherEvent, 1, ""},
		{"post an empty input", registeredOnGitHub, []string{"code-review", "post", "--pr", "7"}, "", 1, ""},
		{"post input that is not a review", registeredOnGitHub, []string{"code-review", "post", "--pr", "7"}, "not json", 1, ""},

		{"init", inProject, []string{"code-review", "init"}, "", 0, "Wrote"},
		{"init dry run", inProject, []string{"code-review", "init", "--dry-run"}, "", 0, "Nothing was written."},
		{"init over a manifest", func(t *testing.T) string {
			work := inProject(t)
			writeIn(t, work, review.ManifestRelPath, "defaults: {}\n")
			return work
		}, []string{"code-review", "init"}, "", 1, ""},
		{"init forced over a manifest", func(t *testing.T) string {
			work := inProject(t)
			writeIn(t, work, review.ManifestRelPath, "defaults: {}\n")
			return work
		}, []string{"code-review", "init", "--force"}, "", 0, "Wrote"},
		{"init outside a repository", inEmptyDir, []string{"code-review", "init"}, "", 1, ""},

		{"register", inEmptyDir, []string{"code-review", "register", "--app-id", "4242", "--key-stdin"}, keyPlaceholder, 0, "Registered GitHub App 4242"},
		{"register from a key file", func(t *testing.T) string {
			work := inEmptyDir(t)
			writeFile(t, filepath.Join(work, "app.pem"), sharedKey(t))
			return work
		}, []string{"code-review", "register", "--app-id", "4242", "--key-file", "<work>/app.pem"}, "", 0, "Registered GitHub App 4242"},
		{"register dry run", inEmptyDir, []string{"code-review", "register", "--app-id", "11", "--key-stdin", "--dry-run"}, "", 0, "Nothing was written."},
		{"register without an app id", inEmptyDir, []string{"code-review", "register"}, "", 1, ""},
		{"register without a key", inEmptyDir, []string{"code-review", "register", "--app-id", "5"}, "", 1, ""},
		{"register with two keys", inEmptyDir,
			[]string{"code-review", "register", "--app-id", "5", "--key-file", "x.pem", "--key-stdin"}, "", 1, ""},
		{"register a key that is not one", inEmptyDir, []string{"code-review", "register", "--app-id", "5", "--key-stdin"}, "not a key", 1, ""},
		{"initialize", inEmptyDir, []string{"code-review", "initialize", "--app-id", "4242", "--key-stdin"}, keyPlaceholder, 0, "Registered GitHub App 4242"},
		{"initialize dry run", inEmptyDir, []string{"code-review", "initialize", "--app-id", "11", "--key-stdin", "--dry-run"}, "", 0, "Nothing was written."},
	}
}

// keyPlaceholder stands for the private key in a scenario's stdin, which is
// generated once per run of the tests: generating one per scenario front is
// slow, and both fronts of a scenario must read the same bytes.
const keyPlaceholder = "<private key>"

var (
	sharedKeyOnce sync.Once
	sharedKeyPEM  string
)

func sharedKey(t *testing.T) string {
	t.Helper()
	sharedKeyOnce.Do(func() { sharedKeyPEM = keyPEM(t) })
	return sharedKeyPEM
}

// treeOf lists the files under root, relative to it and without git's own.
func treeOf(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

// runReviewFront runs sc against one front, the cobra front through
// ExecuteArgs and the spec front through the App. Directories that differ
// between two runs are replaced by placeholders so the runs compare.
func runReviewFront(t *testing.T, sc reviewScenario, viaSpec bool) reviewFrontRun {
	t.Helper()
	work := sc.setup(t)
	config := os.Getenv("XDG_CONFIG_HOME")
	args := slices.Clone(sc.args)
	for i := range args {
		args[i] = strings.ReplaceAll(args[i], "<work>", work)
	}
	stdin := sc.stdin
	if stdin == keyPlaceholder {
		stdin = sharedKey(t)
	}
	var stdout, stderr bytes.Buffer
	var code int
	if viaSpec {
		env := &spec.Env{Stdin: strings.NewReader(stdin), Stdout: &stdout, Stderr: &stderr, WorkDir: work}
		code = cli.ExecuteApp(cli.Options{Env: env}, args)
	} else {
		env := &cli.Env{Stdin: strings.NewReader(stdin), Stdout: &stdout, Stderr: &stderr, WorkDir: work}
		recordUpdateCheck(env)
		code = cli.ExecuteArgs(env, args)
	}
	out := stdout.String()
	for dir, placeholder := range map[string]string{work: "<work>", config: "<config>"} {
		resolved, err := filepath.EvalSymlinks(dir)
		if err != nil {
			resolved = dir
		}
		out = strings.ReplaceAll(strings.ReplaceAll(out, resolved, placeholder), dir, placeholder)
	}
	out = promptSize.ReplaceAllString(out, "(<n> bytes)")
	out = reviewScratch.ReplaceAllString(commitSHA.ReplaceAllString(out, "<sha>"), "agtk-review-<n>")
	tree := append(treeOf(t, work), treeOf(t, config)...)
	return reviewFrontRun{frontRun: frontRun{code: code, stdout: out, tree: tree}, stderr: stderr.String()}
}

func TestEveryCodeReviewCommandRunsTheSameUnderTheAppAsUnderCobra(t *testing.T) {
	for _, sc := range reviewScenarios() {
		t.Run(sc.name, func(t *testing.T) {
			viaCobra := runReviewFront(t, sc, false)
			viaSpec := runReviewFront(t, sc, true)
			if viaCobra.code != sc.wantCode {
				t.Errorf("cobra front exited %d, want %d\n%s\n%s", viaCobra.code, sc.wantCode, viaCobra.stdout, viaCobra.stderr)
			}
			if viaSpec.code != viaCobra.code {
				t.Errorf("spec front exited %d, cobra front %d\n%s", viaSpec.code, viaCobra.code, viaSpec.stderr)
			}
			if viaSpec.stdout != viaCobra.stdout {
				t.Errorf("stdout differs\nspec:  %q\ncobra: %q", viaSpec.stdout, viaCobra.stdout)
			}
			if !strings.Contains(viaCobra.stdout, sc.wantOut) {
				t.Errorf("stdout lacks %q:\n%s", sc.wantOut, viaCobra.stdout)
			}
			if !slices.Equal(viaSpec.tree, viaCobra.tree) {
				t.Errorf("files differ\nspec:  %v\ncobra: %v", viaSpec.tree, viaCobra.tree)
			}
		})
	}
}

// A usage error exits 2 and writes nothing to stdout, and no code-review
// command reaches GitHub for it.
func TestACodeReviewUsageErrorExitsTwoAndWritesNothingToStdoutUnderTheApp(t *testing.T) {
	isolatedConfig(t)
	fake := useGitHub(t, func(*http.Request) (int, string) { return 404, `{"message":"Not Found"}` })
	for _, args := range [][]string{
		{"code-review", "bogus"},
		{"code-review", "run", "extra"},
		{"code-review", "run", "--bogus"},
		{"code-review", "run", "--timeout", "soon"},
		{"code-review", "run", "--timeout", "5"},
		{"code-review", "run", "--pr", "x"},
		{"code-review", "run", "--max-parallel", "many"},
		{"code-review", "approve", "extra"},
		{"code-review", "approve", "--pr", "x"},
		{"code-review", "post", "extra"},
		{"code-review", "post", "--pr", "x"},
		{"code-review", "init", "extra"},
		{"code-review", "init", "--bogus"},
		{"code-review", "register", "--app-id", "x"},
		{"code-review", "register", "extra"},
		{"code-review", "explain", "extra"},
		{"code-review", "explain", "--pr", "x"},
		{"code-review", "panels", "extra"},
		{"code-review", "panels", "--panel", "deep"},
		{"code-review", "panels", "--pr", "7"},
		{"code-review", "signals", "extra"},
		{"code-review", "signals", "--json"},
	} {
		code, stdout, stderr := runApp(t, strings.NewReader(""), args...)
		if code != 2 {
			t.Errorf("agtk %s exited %d, want 2: %s", strings.Join(args, " "), code, stderr)
		}
		if stdout != "" {
			t.Errorf("agtk %s wrote to stdout: %q", strings.Join(args, " "), stdout)
		}
		if stderr == "" {
			t.Errorf("agtk %s failed without saying why", strings.Join(args, " "))
		}
	}
	if len(fake.requests) != 0 {
		t.Errorf("requests made for a usage error: %v", fake.requests)
	}
}

// `initialize` selects the register command, and bare `code-review` prints its
// help listing register and not the alias.
func TestTheRegisterCommandIsSelectedByItsAliasUnderTheApp(t *testing.T) {
	config := isolatedConfig(t)
	code, stdout, stderr := runApp(t, strings.NewReader(sharedKey(t)), "code-review", "initialize", "--app-id", "4242", "--key-stdin")
	if code != 0 {
		t.Fatalf("initialize exited %d: %s", code, stderr)
	}
	if !strings.Contains(stdout, filepath.Join(config, githubapp.KeyFile)) {
		t.Errorf("initialize does not say where the key went:\n%s", stdout)
	}
	if _, err := githubapp.Load(config); err != nil {
		t.Errorf("the registration does not load: %v", err)
	}

	code, stdout, _ = runApp(t, strings.NewReader(""), "code-review")
	if code != 0 {
		t.Fatalf("bare code-review exited %d", code)
	}
	if !strings.Contains(stdout, "register") {
		t.Errorf("help does not list register:\n%s", stdout)
	}
	if strings.Contains(stdout, "initialize") {
		t.Errorf("help lists the alias:\n%s", stdout)
	}
}
