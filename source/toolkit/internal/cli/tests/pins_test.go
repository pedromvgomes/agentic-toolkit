package tests

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/cli"
	"github.com/pedromvgomes/agentic-toolkit/internal/gitfixture"
	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
)

// twoStackRemote publishes stacks s and t, each listing one skill, on main
// and on the tag v1.
func twoStackRemote(t *testing.T) *gitfixture.Repo {
	t.Helper()
	r := gitfixture.New(t)
	sha := r.Commit(bumpAgo(60), "one", map[string]string{
		".agentic-toolkit/catalog/stacks/s.yaml":       "skills:\n  - foo\n",
		".agentic-toolkit/catalog/stacks/t.yaml":       "skills:\n  - bar\n",
		".agentic-toolkit/catalog/skills/foo/SKILL.md": bumpSkill("foo", "one"),
		".agentic-toolkit/catalog/skills/bar/SKILL.md": bumpSkill("bar", "one"),
	})
	r.Tag("v1", sha)
	return r
}

func mustCLI(t *testing.T, dir string, args ...string) string {
	t.Helper()
	stdout, stderr, err := runCLI(t, dir, args...)
	if err != nil {
		t.Fatalf("agtk %s: %v\n%s%s", strings.Join(args, " "), err, stdout, stderr)
	}
	return stdout
}

func readLock(t *testing.T, dir string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, cli.LockFileName))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// `@HEAD` is the default branch, so it is an entry without a ref: the row that
// names the branch answers it.
func TestAnEntryAtHEADLocksAndRenders(t *testing.T) {
	r := twoStackRemote(t)
	dir := bumpConsumer(t, []string{r.URL() + "/.agentic-toolkit/catalog/stacks/s.yaml@HEAD"}, "", map[string]string{})
	cache := t.TempDir()
	mustCLI(t, dir, "lock", "--cache", cache)
	if lock := readLock(t, dir); !strings.Contains(lock, "ref: main\n") {
		t.Errorf("lockfile = %s; want the default branch's name", lock)
	}
	mustCLI(t, dir, "render", "--cache", cache)
	if got := mustCLI(t, dir, "status", "--cache", cache); !strings.HasSuffix(got, "\nok\n") {
		t.Errorf("status = %s; want ok", got)
	}
}

// A lockfile pins one commit per name, so a tag that has the default branch's
// name and another commit is refused beside an entry without a ref, whichever
// is listed first. The full names lock.
func TestATagNamedLikeTheDefaultBranchIsNotMistakenForIt(t *testing.T) {
	r := twoStackRemote(t)
	older := strings.TrimSpace(runGitOut(t, r.Path(), "rev-parse", "main"))
	newer := r.Commit(bumpAgo(30), "two", map[string]string{"other": "2"})
	runGitOut(t, r.Path(), "update-ref", "refs/tags/main", older)
	s := r.URL() + "/.agentic-toolkit/catalog/stacks/s.yaml"
	tee := r.URL() + "/.agentic-toolkit/catalog/stacks/t.yaml"
	for _, stacks := range [][]string{{s, tee + "@main"}, {tee + "@main", s}} {
		dir := bumpConsumer(t, stacks, "", map[string]string{})
		for _, command := range []string{"lock", "sync"} {
			_, stderr, err := runCLI(t, dir, command, "--cache", t.TempDir())
			if err == nil || !strings.Contains(err.Error()+stderr, "resolved to two commits") ||
				!strings.Contains(err.Error()+stderr, older) || !strings.Contains(err.Error()+stderr, newer) {
				t.Errorf("%s of %q = %v\n%s; want both commits named", command, stacks, err, stderr)
			}
		}
	}

	dir := bumpConsumer(t, []string{s, tee + "@refs/tags/main"}, "", map[string]string{})
	cache := t.TempDir()
	mustCLI(t, dir, "lock", "--cache", cache)
	lock := readLock(t, dir)
	if !strings.Contains(lock, "ref: refs/tags/main\n  sha: "+older) || !strings.Contains(lock, "ref: main\n  sha: "+newer) {
		t.Errorf("lockfile = %s; want the tag at %s and the branch at %s", lock, older, newer)
	}
	mustCLI(t, dir, "render", "--cache", t.TempDir())
}

// A repository referenced with and without a ref has two rows, and the lock
// marks the one the reference naming none resolved to.
func TestARepositoryListedWithAndWithoutARefLocksAndRenders(t *testing.T) {
	r := twoStackRemote(t)
	s := r.URL() + "/.agentic-toolkit/catalog/stacks/s.yaml"
	tagged := r.URL() + "/.agentic-toolkit/catalog/stacks/t.yaml@v1"
	for name, stacks := range map[string][]string{
		"ref-less first":                  {s, tagged},
		"ref-less last":                   {tagged, s},
		"ref-less after the named branch": {s + "@main", tagged, r.URL() + "/.agentic-toolkit/catalog/stacks/t.yaml"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := bumpConsumer(t, stacks, "", map[string]string{})
			cache := t.TempDir()
			mustCLI(t, dir, "lock", "--cache", cache)

			lock := readLock(t, dir)
			rows := strings.Split(lock, "- url: ")[1:]
			if len(rows) != 2 || strings.Count(lock, "default: true") != 1 {
				t.Fatalf("lockfile = %s; want two rows and one mark", lock)
			}
			for _, row := range rows {
				if strings.Contains(row, "ref: main") != strings.Contains(row, "default: true") {
					t.Errorf("row %q: want the mark on main alone", row)
				}
			}
			mustCLI(t, dir, "plan", "--cache", cache)
			mustCLI(t, dir, "render", "--cache", cache)
			if got := mustCLI(t, dir, "status", "--cache", cache); !strings.HasSuffix(got, "\nok\n") {
				t.Errorf("status = %s; want ok", got)
			}
			if got := mustCLI(t, dir, "lock", "--frozen", "--json", "--cache", cache); strings.Count(got, `"default": true`) != 1 {
				t.Errorf("lock --json = %s; want one row marked", got)
			}
		})
	}
}

func TestARepositoryWithOneRowIsNotMarked(t *testing.T) {
	r := twoStackRemote(t)
	dir := bumpConsumer(t, []string{r.URL() + "/.agentic-toolkit/catalog/stacks/s.yaml"}, "", map[string]string{})
	cache := t.TempDir()
	mustCLI(t, dir, "lock", "--cache", cache)

	if lock := readLock(t, dir); strings.Contains(lock, "default") {
		t.Errorf("lockfile = %s; want no mark", lock)
	}
	if got := mustCLI(t, dir, "lock", "--json", "--cache", cache); strings.Contains(got, "default") {
		t.Errorf("lock --json = %s; want no mark", got)
	}
}

// A lockfile with several unmarked rows for a repository leaves a ref-less
// reference unanswered, and both commands say why.
func TestAnUnmarkedSecondRowIsReportedAsSeveralRefs(t *testing.T) {
	r := twoStackRemote(t)
	dir := bumpConsumer(t, []string{
		r.URL() + "/.agentic-toolkit/catalog/stacks/s.yaml",
		r.URL() + "/.agentic-toolkit/catalog/stacks/t.yaml@v1",
	}, "", map[string]string{})
	cache := t.TempDir()
	mustCLI(t, dir, "lock", "--cache", cache)
	unmarked := strings.Replace(readLock(t, dir), "  default: true\n", "", 1)
	if err := os.WriteFile(filepath.Join(dir, cli.LockFileName), []byte(unmarked), 0o600); err != nil {
		t.Fatal(err)
	}
	const why = "the repository is pinned at several refs and the reference names none (run `agtk lock`)"

	_, _, err := runCLI(t, dir, "render", "--cache", cache)
	if err == nil || !strings.Contains(err.Error(), why+": "+r.URL()+"@") {
		t.Errorf("render = %v; want %q", err, why)
	}
	stdout, _, _ := runCLI(t, dir, "status", "--cache", cache)
	if want := "  - source " + r.URL() + "@<default>: " + why + "\n"; !strings.Contains(stdout, want) {
		t.Errorf("status = %s; want %q", stdout, want)
	}
	if strings.Contains(stdout, "not pinned in lockfile\n  - ") || strings.Contains(stdout, "@<default> not pinned") {
		t.Errorf("status = %s; want it not to read as a missing pin", stdout)
	}
}

func TestACommitPinLocksRendersAndIsUnmanaged(t *testing.T) {
	r := twoStackRemote(t)
	sha := r.Commit(bumpAgo(50), "two", map[string]string{"other": "2"})
	r.Commit(bumpAgo(40), "three", map[string]string{"other": "3"})
	dir := bumpConsumer(t, []string{r.URL() + "/.agentic-toolkit/catalog/stacks/s.yaml@" + sha}, "", map[string]string{})
	cache := t.TempDir()

	mustCLI(t, dir, "lock", "--cache", cache)
	if lock := readLock(t, dir); !strings.Contains(lock, "ref: "+sha+"\n  sha: "+sha+"\n") {
		t.Errorf("lockfile = %s; want the commit as ref and sha", lock)
	}
	mustCLI(t, dir, "render", "--cache", cache)
	if got := mustCLI(t, dir, "status", "--cache", cache); !strings.HasSuffix(got, "\nok\n") {
		t.Errorf("status = %s; want ok", got)
	}
	res := runBumpCheck(t, dir)
	if res.code != 0 || !strings.Contains(res.stdout, "git:"+r.URL()+"@"+sha+": unmanaged") || res.stderr != "" {
		t.Errorf("bump check = %d\n%s%s; want the pin unmanaged and exit 0", res.code, res.stdout, res.stderr)
	}
}

// A commit a published stack names, with no lock row, is dated by its own
// commit and judged under the cooldown like any version.
func TestBumpCheckCatalogReadsAPublishedStacksCommitPin(t *testing.T) {
	base := fooRemote(t)
	r := gitfixture.New(t)
	sha := r.Commit(bumpAgo(60), "pinned", map[string]string{".agentic-toolkit/catalog/skills/foo/SKILL.md": bumpSkill("foo", "one")})
	r.Commit(bumpAgo(30), "later", map[string]string{"other": "2"})
	dir := catalogConsumer(t, base, catalogSetting, map[string]string{
		".agentic-toolkit/catalog/stacks/pub.yaml": "skills:\n  - " + skillRef(r, sha) + "\n",
	})

	rep := bumpCheckJSON(t, dir, 0)
	p := rep.Pins[pinByID(t, rep, "git:"+r.URL()+"@"+sha)]
	if p.Status != "unmanaged" || p.LockedSHA != sha || p.Error != "" {
		t.Errorf("pin = %+v; want the commit unmanaged", p)
	}
}

// bump check reads a ref-less reference to a repository with several rows as
// the marked one: that Pin moves, and only it counts the reference.
func TestBumpCheckCreditsARefLessReferenceToTheMarkedRow(t *testing.T) {
	r := gitfixture.New(t)
	barAtV1 := r.URL() + "/.agentic-toolkit/catalog/skills/bar@v1.0.0"
	locked := r.Commit(bumpAgo(60), "locked", map[string]string{
		".agentic-toolkit/catalog/stacks/s.yaml":       "skills:\n  - foo\n  - " + barAtV1 + "\n",
		".agentic-toolkit/catalog/skills/foo/SKILL.md": bumpSkill("foo", "one"),
		".agentic-toolkit/catalog/skills/bar/SKILL.md": bumpSkill("bar", "one"),
	})
	r.Tag("v1.0.0", locked)
	r.Commit(bumpAgo(30), "newer", map[string]string{".agentic-toolkit/catalog/skills/foo/SKILL.md": bumpSkill("foo", "two")})
	stackFile := r.URL() + "/.agentic-toolkit/catalog/stacks/s.yaml"
	dir := bumpConsumer(t, []string{stackFile}, "", map[string]string{},
		lockfile.ResolvedSource{URL: r.URL(), Ref: "main", SHA: locked, Default: true},
		lockfile.ResolvedSource{URL: r.URL(), Ref: "v1.0.0", SHA: locked})

	rep := bumpCheckJSON(t, dir, cli.BumpCheckProposedExitCode)
	main := rep.Pins[pinByID(t, rep, "git:"+r.URL()+"@main")]
	if main.Status != "proposed" || !slices.Equal(main.Origins, []string{cli.ConfigFileName}) {
		t.Errorf("main = %+v; want it proposed, referenced by the manifest", main)
	}
	tagged := rep.Pins[pinByID(t, rep, "git:"+r.URL()+"@v1.0.0")]
	if slices.Contains(tagged.Origins, cli.ConfigFileName) {
		t.Errorf("v1.0.0 origins = %q; want the manifest's ref-less reference not counted", tagged.Origins)
	}
}
