package tests

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/bump"
	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/gitfixture"
	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourceref"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

// catalogRepo is a repository's tree: its stack files and its Catalog.
func catalogRepo(files map[string]string) fstest.MapFS {
	fsys := fstest.MapFS{}
	for p, c := range files {
		fsys[p] = &fstest.MapFile{Data: []byte(c)}
	}
	return fsys
}

func pinIDs(ps []bump.Pin) []string {
	out := make([]string, 0, len(ps))
	for _, p := range ps {
		out = append(out, p.ID())
	}
	return out
}

func scan(t *testing.T, fsys fs.FS, catalog string, rows ...lockfile.ResolvedSource) *bump.Scan {
	t.Helper()
	s, err := bump.ScanCatalog(fsys, catalog, &lockfile.Lockfile{Version: lockfile.Version, Sources: rows})
	if err != nil {
		t.Fatalf("ScanCatalog: %v", err)
	}
	return s
}

func TestUnlockedTagAndBranchPinsAreReportedWithTheirURLAsWritten(t *testing.T) {
	fsys := catalogRepo(map[string]string{
		".agentic-toolkit/catalog/stacks/a.yaml": "skills:\n  - github.com/Owner/Tools.git/skills/x@v1.2.0\n" +
			"extends:\n  - github.com/owner/base.git/.agentic-toolkit/catalog/stacks/base.yaml@main\n",
		".agentic-toolkit/catalog/skills/foo/SKILL.md": skillBody("foo", "one"),
	})
	s := scan(t, fsys, ".agentic-toolkit/catalog")
	want := []string{"git:github.com/Owner/Tools.git@v1.2.0", "git:github.com/owner/base.git@main"}
	if got := pinIDs(s.Pins); !slices.Equal(got, want) {
		t.Errorf("pins = %v, want %v", got, want)
	}
	for _, p := range s.Pins {
		if !slices.Equal(p.Origins, []string{".agentic-toolkit/catalog/stacks/a.yaml"}) {
			t.Errorf("%s origins = %v, want the stack naming it", p.ID(), p.Origins)
		}
	}
}

func TestARootStacksDirectoryIsScannedWhenTheNamespaceHoldsNoStacks(t *testing.T) {
	fsys := catalogRepo(map[string]string{
		"stacks/pub.yaml":                 "root: definitions\nskills:\n  - github.com/o/x.git/skills/foo@v1.0.0\n",
		"definitions/skills/bar/SKILL.md": skillBody("bar", "one"),
	})
	s := scan(t, fsys, "definitions")
	if s.StacksDir != "stacks" {
		t.Errorf("stacks dir = %q, want the root stacks/ the repository keeps", s.StacksDir)
	}
	if len(s.Stacks) != 1 || s.Stacks[0].Path != "stacks/pub.yaml" {
		t.Fatalf("stacks = %+v, want stacks/pub.yaml", s.Stacks)
	}
	want := []string{"git:github.com/o/x.git@v1.0.0"}
	if got := pinIDs(s.Pins); !slices.Equal(got, want) {
		t.Fatalf("pins = %v, want %v", got, want)
	}
	if !slices.Equal(s.Pins[0].Origins, []string{"stacks/pub.yaml"}) {
		t.Errorf("origins = %v, want the root stack naming it", s.Pins[0].Origins)
	}
}

func TestTheNamespaceStacksDirectoryIsScannedOverARootOne(t *testing.T) {
	fsys := catalogRepo(map[string]string{
		".agentic-toolkit/catalog/stacks/a.yaml": "skills:\n  - github.com/o/ns.git/skills/x@v1.0.0\n",
		"stacks/other.yaml":                      "skills:\n  - github.com/o/root.git/skills/y@v1.0.0\n",
		".agentic-toolkit/catalog/skills/.keep":  "",
	})
	s := scan(t, fsys, ".agentic-toolkit/catalog")
	if want := []string{"git:github.com/o/ns.git@v1.0.0"}; !slices.Equal(pinIDs(s.Pins), want) {
		t.Errorf("pins = %v, want %v", pinIDs(s.Pins), want)
	}
}

func TestALockedPinIsNotReportedAndAPinNamedTwiceIsReportedOnce(t *testing.T) {
	fsys := catalogRepo(map[string]string{
		".agentic-toolkit/catalog/stacks/a.yaml": "skills:\n  - github.com/o/locked.git/skills/x@v1.0.0\n  - github.com/o/open.git/skills/y@v2.0.0\n",
		".agentic-toolkit/catalog/stacks/b.yaml": "skills:\n  - github.com/o/locked.git/skills/z@v1.0.0\n  - github.com/o/open.git/skills/w@v2.0.0\n",
		".agentic-toolkit/catalog/stacks/c.yaml": "skills:\n  - github.com/o/bare.git/skills/v\n",
		".agentic-toolkit/catalog/.keep":         "",
	})
	s := scan(t, fsys, ".agentic-toolkit/catalog",
		lockfile.ResolvedSource{URL: "github.com/o/locked.git", Ref: "v1.0.0", SHA: "aaa"},
		// A reference written without a ref names the default branch, which
		// the url's only row does not cover.
		lockfile.ResolvedSource{URL: "github.com/o/bare.git", Ref: "main", SHA: "bbb"},
	)
	if want := []string{"git:github.com/o/bare.git@", "git:github.com/o/open.git@v2.0.0"}; !slices.Equal(pinIDs(s.Pins), want) {
		t.Fatalf("pins = %v, want %v", pinIDs(s.Pins), want)
	}
	if want := []string{"git:github.com/o/locked.git@v1.0.0"}; !slices.Equal(pinIDs(s.Locked), want) {
		t.Errorf("locked = %v, want %v", pinIDs(s.Locked), want)
	}
	if !slices.Equal(s.Locked[0].Origins, []string{".agentic-toolkit/catalog/stacks/a.yaml", ".agentic-toolkit/catalog/stacks/b.yaml"}) {
		t.Errorf("locked origins = %v, want both stacks naming it", s.Locked[0].Origins)
	}
	p := s.Pins[1]
	if !slices.Equal(p.Origins, []string{".agentic-toolkit/catalog/stacks/a.yaml", ".agentic-toolkit/catalog/stacks/b.yaml"}) {
		t.Errorf("origins = %v, want both stacks naming it", p.Origins)
	}
}

func TestACatalogEqualToEveryEffectiveRootPasses(t *testing.T) {
	fsys := catalogRepo(map[string]string{
		".agentic-toolkit/catalog/stacks/a.yaml":        "root: lib\nskills:\n  - foo\n",
		".agentic-toolkit/catalog/stacks/nested/b.yaml": "root: lib/\nskills:\n  - foo\n",
		"lib/skills/foo/SKILL.md":                       skillBody("foo", "one"),
		".agentic-toolkit/catalog/skills/x/SKILL.md":    skillBody("x", "unused"),
	})
	s := scan(t, fsys, "lib")
	if len(s.Stacks) != 2 {
		t.Fatalf("stacks = %+v, want both files under .agentic-toolkit/catalog/stacks/", s.Stacks)
	}
}

func TestACatalogThatDiffersFromAStacksRootIsAnErrorNamingBoth(t *testing.T) {
	fsys := catalogRepo(map[string]string{
		".agentic-toolkit/catalog/stacks/explicit.yaml": "root: lib\nskills:\n  - foo\n",
		".agentic-toolkit/catalog/stacks/default.yaml":  "skills:\n  - foo\n",
		"lib/skills/foo/SKILL.md":                       skillBody("foo", "one"),
		".agentic-toolkit/catalog/skills/.keep":         "",
	})
	_, err := bump.ScanCatalog(fsys, "lib", nil)
	var mm *bump.RootMismatchError
	if !errors.As(err, &mm) {
		t.Fatalf("err = %v, want a *RootMismatchError", err)
	}
	if mm.Stack != ".agentic-toolkit/catalog/stacks/default.yaml" || mm.Root != ".agentic-toolkit/catalog" || mm.Catalog != "lib" {
		t.Errorf("mismatch = %+v, want .agentic-toolkit/catalog/stacks/default.yaml with its default root against lib", mm)
	}
	for _, s := range []string{".agentic-toolkit/catalog/stacks/default.yaml", `".agentic-toolkit/catalog"`, `"lib"`} {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("error %q does not name %s", err, s)
		}
	}
	if strings.Contains(err.Error(), ".agentic-toolkit/catalog/stacks/explicit.yaml") {
		t.Errorf("error %q names a stack whose root is the catalog", err)
	}

	_, err = bump.ScanCatalog(fsys, ".agentic-toolkit/catalog", nil)
	if !errors.As(err, &mm) || mm.Stack != ".agentic-toolkit/catalog/stacks/explicit.yaml" || mm.Root != "lib" {
		t.Errorf("err = %v, want .agentic-toolkit/catalog/stacks/explicit.yaml's explicit root reported", err)
	}
}

// failProvider fails every source: a stack of bare names reaches none.
type failProvider struct{}

func (failProvider) Provide(s sourceref.Source) (fs.FS, resolver.ResolvedRef, error) {
	return nil, resolver.ResolvedRef{}, errors.New("no source is reachable: " + s.URL)
}

func TestAStacksOwnRootStillResolvesItsNames(t *testing.T) {
	fsys := catalogRepo(map[string]string{
		".agentic-toolkit/catalog/stacks/a.yaml": "root: lib\nskills:\n  - foo\n",
		"lib/skills/foo/SKILL.md":                skillBody("foo", "from the root"),
	})
	s := scan(t, fsys, "lib")
	root := s.Stacks[0].RootIn(fsys)
	plan, err := resolver.ResolveStack(root.Stack, root.FS, root.Path, failProvider{})
	if err != nil {
		t.Fatalf("ResolveStack: %v", err)
	}
	if len(plan.Definitions) != 1 || plan.Definitions[0].Category != definitions.CategorySkill || plan.Definitions[0].Name != "foo" {
		t.Errorf("definitions = %+v, want skill foo resolved under lib/", plan.Definitions)
	}
}

func TestACatalogWhoseDefinitionsCarryNoPinContributesNothingAndSaysSo(t *testing.T) {
	fsys := catalogRepo(map[string]string{
		".agentic-toolkit/catalog/skills/foo/SKILL.md": skillBody("foo", "one"),
		".agentic-toolkit/catalog/skills/bar/SKILL.md": skillBody("bar", "two"),
	})
	s := scan(t, fsys, ".agentic-toolkit/catalog")
	if len(s.Pins) != 0 {
		t.Errorf("pins = %v, want none", pinIDs(s.Pins))
	}
	if s.CatalogDefinitions != 2 {
		t.Errorf("catalog definitions = %d, want 2", s.CatalogDefinitions)
	}
	if note := s.CatalogNote(); !strings.Contains(note, "contributes nothing") {
		t.Errorf("note = %q, want it to say the catalog contributes nothing", note)
	}
}

// A catalog holds the review notes its stacks list, so a note there is a
// Definition the scan counts, not a repo's own note it refuses.
func TestACatalogReviewNoteIsScannedAsOneOfItsDefinitions(t *testing.T) {
	fsys := catalogRepo(map[string]string{
		".agentic-toolkit/catalog/instructions/git.md": "---\ndescription: Git rules.\n---\nCommit subjects are conventional.\n",
		".agentic-toolkit/catalog/review-notes/git.md": "---\ninclude:\n  - instructions/git\n---\nHold the change to the rules above.\n",
	})
	s := scan(t, fsys, ".agentic-toolkit/catalog")
	if s.CatalogDefinitions != 2 {
		t.Errorf("catalog definitions = %d, want the instruction and the note", s.CatalogDefinitions)
	}
}

func TestACatalogReviewNoteIncludingWhatTheCatalogLacksFailsTheScan(t *testing.T) {
	fsys := catalogRepo(map[string]string{
		".agentic-toolkit/catalog/review-notes/git.md": "---\ninclude:\n  - instructions/git\n---\nHold the change to the rules above.\n",
	})
	_, err := bump.ScanCatalog(fsys, ".agentic-toolkit/catalog", nil)
	if err == nil || !strings.Contains(err.Error(), `include "instructions/git"`) {
		t.Fatalf("err = %v, want the include the catalog lacks named", err)
	}
}

func TestAMissingCatalogIsAnError(t *testing.T) {
	fsys := catalogRepo(map[string]string{".agentic-toolkit/catalog/stacks/a.yaml": "root: lib\nskills:\n  - foo\n"})
	if _, err := bump.ScanCatalog(fsys, "lib", nil); err == nil {
		t.Error("a catalog that does not exist scanned clean")
	}
}

// repoRoot is this repository's top level.
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs("../../../../..")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".agentic-toolkit", "catalog", "stacks", "default.yaml")); err != nil {
		t.Fatalf("%s is not the repository root: %v", dir, err)
	}
	return dir
}

func TestThisRepositorysShapePasses(t *testing.T) {
	s := scan(t, os.DirFS(repoRoot(t)), ".agentic-toolkit/catalog")
	if len(s.Stacks) == 0 {
		t.Fatal("no stack files scanned under the catalog")
	}
	for _, st := range s.Stacks {
		if st.Stack.Root != "" || st.Root != ".agentic-toolkit/catalog" {
			t.Errorf("%s: root %q (written %q), want the default catalog", st.Path, st.Root, st.Stack.Root)
		}
	}
	if s.CatalogDefinitions == 0 || s.CatalogNote() == "" {
		t.Errorf("catalog: %d definitions, note %q; want the catalog scanned and reported as contributing nothing", s.CatalogDefinitions, s.CatalogNote())
	}
}

func TestAnUnlockedPinComparesFromItsLiveResolvedRef(t *testing.T) {
	r := gitfixture.New(t)
	tagged := r.Commit(ago(60), "tagged", map[string]string{"skills/foo/SKILL.md": skillBody("foo", "one")})
	r.Tag("v1.0.0", tagged)
	newer := r.Commit(ago(30), "newer", map[string]string{"skills/foo/SKILL.md": skillBody("foo", "two")})
	r.Tag("v1.1.0", newer)
	r.Branch("main", newer)

	fsys := catalogRepo(map[string]string{
		".agentic-toolkit/catalog/stacks/a.yaml": "skills:\n  - " + r.URL() + "/skills/foo@v1.0.0\n",
		".agentic-toolkit/catalog/stacks/b.yaml": "skills:\n  - " + r.URL() + "/skills/foo@main\n",
		".agentic-toolkit/catalog/.keep":         "",
	})
	s := scan(t, fsys, ".agentic-toolkit/catalog")
	if len(s.Pins) != 2 {
		t.Fatalf("pins = %v, want the tag and the branch", pinIDs(s.Pins))
	}

	cache := sourcestore.NewCache(t.TempDir())
	live := bump.NewLive(sourcestore.NewProber(cache), compareNow, 7*24*time.Hour)
	rows := map[string]lockfile.ResolvedSource{}
	for _, p := range s.Pins {
		row, err := live.Current(p)
		if err != nil {
			t.Fatalf("Current(%s): %v", p.ID(), err)
		}
		rows[p.Ref] = row
	}
	if rows["v1.0.0"].SHA != tagged || rows["main"].SHA != newer || rows["main"].Ref != "main" {
		t.Fatalf("current sides = %+v, want the tag's commit and the branch head", rows)
	}

	row := rows["v1.0.0"]
	lock := &lockfile.Lockfile{Version: lockfile.Version, Sources: []lockfile.ResolvedSource{row}}
	c, err := bump.Compare(bump.Request{
		Root:   s.Stacks[0].RootIn(fsys),
		Lock:   lock,
		Frozen: sourcestore.NewFrozenProvider(cache, lock),
		Live:   live,
		Move:   bump.Move{URL: row.URL, Ref: row.Ref, CandidateRef: "v1.1.0", CandidateSHA: newer},
	})
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	if !c.Reached || !c.Changed || !hasChange(c.Changes, bump.ChangeDefinition, bump.ChangeModified, "foo") {
		t.Errorf("comparison = %+v, want skill foo modified between the live-resolved tag and v1.1.0", c)
	}
	if c.UpstreamOnly || !slices.Equal(c.Origins, []string{""}) {
		t.Errorf("origins = %v (upstream-only %v), want the scanned stack itself", c.Origins, c.UpstreamOnly)
	}
}

func TestAPinNamedByManyStacksListsItsOriginsSorted(t *testing.T) {
	files := map[string]string{".agentic-toolkit/catalog/.keep": ""}
	var want []string
	for i := range 10 {
		p := fmt.Sprintf(".agentic-toolkit/catalog/stacks/s%02d.yaml", i)
		files[p] = "skills:\n  - github.com/o/shared.git/skills/x@v1.0.0\n"
		want = append(want, p)
	}
	s := scan(t, catalogRepo(files), ".agentic-toolkit/catalog")
	if len(s.Pins) != 1 || !slices.Equal(s.Pins[0].Origins, want) {
		t.Errorf("pins = %+v, want one pin whose origins are the stacks in order", s.Pins)
	}
}

func TestBothYamlSpellingsOfAStackFileAreScannedAndOtherFilesAreNot(t *testing.T) {
	fsys := catalogRepo(map[string]string{
		".agentic-toolkit/catalog/stacks/a.yaml":    "skills:\n  - github.com/o/a.git/skills/x@v1.0.0\n",
		".agentic-toolkit/catalog/stacks/b.yml":     "skills:\n  - github.com/o/b.git/skills/x@v1.0.0\n",
		".agentic-toolkit/catalog/stacks/notes.txt": "skills:\n  - github.com/o/c.git/skills/x@v1.0.0\n",
		".agentic-toolkit/catalog/.keep":            "",
	})
	s := scan(t, fsys, ".agentic-toolkit/catalog")
	want := []string{"git:github.com/o/a.git@v1.0.0", "git:github.com/o/b.git@v1.0.0"}
	if got := pinIDs(s.Pins); !slices.Equal(got, want) {
		t.Errorf("pins = %v, want %v", got, want)
	}
}

// unreadableDir is a repository tree whose directory dir cannot be listed.
type unreadableDir struct {
	fstest.MapFS
	dir string
}

func (u unreadableDir) ReadDir(name string) ([]fs.DirEntry, error) {
	if name == u.dir {
		return nil, errors.New("permission denied")
	}
	return u.MapFS.ReadDir(name)
}

// unreadableFile is a repository tree whose file name cannot be read.
type unreadableFile struct {
	fstest.MapFS
	name string
}

func (u unreadableFile) Open(name string) (fs.File, error) {
	if name == u.name {
		return nil, errors.New("permission denied")
	}
	return u.MapFS.Open(name)
}

func (u unreadableFile) ReadFile(name string) ([]byte, error) {
	if name == u.name {
		return nil, errors.New("permission denied")
	}
	return u.MapFS.ReadFile(name)
}

func TestAScanFailsWhenItsInputsCannotBeRead(t *testing.T) {
	for name, tc := range map[string]struct {
		fsys fs.FS
		want string
	}{
		"the catalog is a file": {catalogRepo(map[string]string{".agentic-toolkit/catalog": "x"}), "is not a directory"},
		"a stack file does not parse": {catalogRepo(map[string]string{
			".agentic-toolkit/catalog/stacks/a.yaml": "skills: [unterminated\n", ".agentic-toolkit/catalog/.keep": "",
		}), ".agentic-toolkit/catalog/stacks/a.yaml"},
		"a catalog definition does not parse": {catalogRepo(map[string]string{
			".agentic-toolkit/catalog/skills/bad/SKILL.md": "---\nname: [unterminated\n---\n",
		}), "bad/SKILL.md"},
		"a directory under stacks cannot be listed": {unreadableDir{catalogRepo(map[string]string{
			".agentic-toolkit/catalog/stacks/sub/a.yaml": "skills:\n  - foo\n", ".agentic-toolkit/catalog/.keep": "",
		}), ".agentic-toolkit/catalog/stacks/sub"}, "permission denied"},
		"the root stacks directory cannot be listed": {unreadableDir{catalogRepo(map[string]string{
			"stacks/a.yaml": "skills:\n  - foo\n", ".agentic-toolkit/catalog/.keep": "",
		}), "stacks"}, "scan stacks/: permission denied"},
		"a root stacks file cannot be read": {unreadableFile{catalogRepo(map[string]string{
			"stacks/a.yaml": "skills:\n  - foo\n", ".agentic-toolkit/catalog/.keep": "",
		}), "stacks/a.yaml"}, "scan stacks/: permission denied"},
	} {
		_, err := bump.ScanCatalog(tc.fsys, ".agentic-toolkit/catalog", nil)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want one naming %q", name, err, tc.want)
		}
	}
}

func TestARootStacksDirectoryHoldingOnlyNonStackYamlIsNotScanned(t *testing.T) {
	fsys := catalogRepo(map[string]string{
		"stacks/network.yaml":                          "Resources:\n  Vpc:\n    Type: AWS::EC2::VPC\n",
		".agentic-toolkit/catalog/skills/foo/SKILL.md": skillBody("foo", "one"),
	})
	s := scan(t, fsys, ".agentic-toolkit/catalog")
	if len(s.Stacks) != 0 {
		t.Errorf("stacks = %v, want none", s.Stacks)
	}
}

func TestANonStackFileBesideARealStackInTheRootStacksDirectoryIsSkipped(t *testing.T) {
	fsys := catalogRepo(map[string]string{
		"stacks/real.yaml":                "root: definitions\nskills:\n  - foo\n",
		"stacks/network.yaml":             "Resources:\n  Vpc:\n    Type: AWS::EC2::VPC\n",
		"definitions/skills/foo/SKILL.md": skillBody("foo", "one"),
	})
	s := scan(t, fsys, "definitions")
	if len(s.Stacks) != 1 || s.Stacks[0].Path != "stacks/real.yaml" {
		t.Errorf("stacks = %v, want only stacks/real.yaml", s.Stacks)
	}
}

// skippedPaths lists the paths a scan reports skipped.
func skippedPaths(s *bump.Scan) []string {
	var out []string
	for _, f := range s.Skipped {
		out = append(out, f.Path)
	}
	return out
}

// assertSkipped fails unless s reports exactly paths skipped, and its note
// names each with a reason containing the matching entry of reasons.
func assertSkipped(t *testing.T, s *bump.Scan, paths []string, reasons ...string) {
	t.Helper()
	if got := skippedPaths(s); !slices.Equal(got, paths) {
		t.Errorf("skipped = %v, want %v", got, paths)
	}
	note := s.SkippedNote()
	lines := strings.Split(note, "\n")
	if len(lines) != len(paths) {
		t.Fatalf("note = %q, want one line per skipped file %v", note, paths)
	}
	for i, p := range paths {
		if !strings.HasPrefix(lines[i], p+": skipped (") {
			t.Errorf("note line %q does not name %s as skipped", lines[i], p)
		}
		if i < len(reasons) && !strings.Contains(lines[i], reasons[i]) {
			t.Errorf("note line %q does not give the reason %q", lines[i], reasons[i])
		}
	}
}

func TestARootStacksFileThatIsNotValidYamlIsReportedSkippedAndTheScanSucceeds(t *testing.T) {
	fsys := catalogRepo(map[string]string{
		"stacks/broken.yaml":              "skills: [unterminated\n",
		"definitions/skills/foo/SKILL.md": skillBody("foo", "one"),
	})
	s := scan(t, fsys, "definitions")
	if len(s.Stacks) != 0 {
		t.Errorf("stacks = %v, want none", s.Stacks)
	}
	assertSkipped(t, s, []string{"stacks/broken.yaml"}, "not valid YAML")
}

func TestAStackShapedRootStacksFileBesideTheNamespaceStacksDirIsReportedShadowed(t *testing.T) {
	fsys := catalogRepo(map[string]string{
		".agentic-toolkit/catalog/stacks/new.yaml": "skills:\n  - github.com/o/ns.git/skills/x@v1.0.0\n",
		"stacks/pub.yaml":                          "skills:\n  - github.com/o/pub.git/skills/y@v1.0.0\n",
		"stacks/deploy.yaml":                       "skills: [unterminated\n",
	})
	s := scan(t, fsys, ".agentic-toolkit/catalog")
	if len(s.Stacks) != 1 || s.Stacks[0].Path != ".agentic-toolkit/catalog/stacks/new.yaml" {
		t.Errorf("stacks = %v, want only the namespace stack", s.Stacks)
	}
	assertSkipped(t, s, []string{"stacks/deploy.yaml", "stacks/pub.yaml"}, "not valid YAML", "shadowed by .agentic-toolkit/catalog/stacks")
}

func TestAScanWithNothingSkippedHasNoSkippedNote(t *testing.T) {
	fsys := catalogRepo(map[string]string{
		"stacks/real.yaml":                "root: definitions\nskills:\n  - foo\n",
		"definitions/skills/foo/SKILL.md": skillBody("foo", "one"),
	})
	s := scan(t, fsys, "definitions")
	if len(s.Skipped) != 0 || s.SkippedNote() != "" {
		t.Errorf("skipped = %v, note %q; want none", s.Skipped, s.SkippedNote())
	}
}

const helmTemplate = "{{- if .Values.enabled }}\napiVersion: v1\nkind: ConfigMap\n{{- end }}\n"

func TestAHelmTemplateInTheRootStacksDirectoryIsReportedSkipped(t *testing.T) {
	alone := scan(t, catalogRepo(map[string]string{
		"stacks/deploy.yaml":                           helmTemplate,
		".agentic-toolkit/catalog/skills/foo/SKILL.md": skillBody("foo", "one"),
	}), ".agentic-toolkit/catalog")
	if alone.StacksDir != stack.StacksDir || len(alone.Stacks) != 0 {
		t.Errorf("stacks dir %q, stacks %v; want %s and none", alone.StacksDir, alone.Stacks, stack.StacksDir)
	}
	assertSkipped(t, alone, []string{"stacks/deploy.yaml"}, "not valid YAML")

	beside := scan(t, catalogRepo(map[string]string{
		"stacks/deploy.yaml":              helmTemplate,
		"stacks/real.yaml":                "root: definitions\nskills:\n  - foo\n",
		"definitions/skills/foo/SKILL.md": skillBody("foo", "one"),
	}), "definitions")
	if len(beside.Stacks) != 1 || beside.Stacks[0].Path != "stacks/real.yaml" {
		t.Errorf("stacks = %v, want only stacks/real.yaml", beside.Stacks)
	}
	assertSkipped(t, beside, []string{"stacks/deploy.yaml"}, "not valid YAML")
}

const siteConfig = "root: public\nport: 8080\n"

func TestARootKeyBesideAForeignKeyDoesNotMakeAStack(t *testing.T) {
	alone := scan(t, catalogRepo(map[string]string{
		"stacks/site.yaml": siteConfig,
		".agentic-toolkit/catalog/skills/foo/SKILL.md": skillBody("foo", "one"),
	}), ".agentic-toolkit/catalog")
	if len(alone.Stacks) != 0 {
		t.Errorf("stacks = %v, want none", alone.Stacks)
	}
	assertSkipped(t, alone, []string{"stacks/site.yaml"}, "port")

	beside := scan(t, catalogRepo(map[string]string{
		"stacks/site.yaml":                siteConfig,
		"stacks/real.yaml":                "root: definitions\nskills:\n  - foo\n",
		"definitions/skills/foo/SKILL.md": skillBody("foo", "one"),
	}), "definitions")
	if len(beside.Stacks) != 1 || beside.Stacks[0].Path != "stacks/real.yaml" {
		t.Errorf("stacks = %v, want only stacks/real.yaml", beside.Stacks)
	}
	assertSkipped(t, beside, []string{"stacks/site.yaml"}, "port")
}

func TestARootStacksFileWithOnlyRootAndDescriptionIsNotAStack(t *testing.T) {
	s := scan(t, catalogRepo(map[string]string{
		"stacks/meta.yaml":                "root: definitions\ndescription: not a stack\n",
		"definitions/skills/foo/SKILL.md": skillBody("foo", "one"),
	}), "definitions")
	if len(s.Stacks) != 0 {
		t.Errorf("stacks = %v, want none", s.Stacks)
	}
	assertSkipped(t, s, []string{"stacks/meta.yaml"}, "no category or extends key")
}

func TestARootStacksFileWithExtendsIsAStackWhateverElseItHolds(t *testing.T) {
	_, err := bump.ScanCatalog(catalogRepo(map[string]string{
		"stacks/pub.yaml":                 "extends:\n  - github.com/o/base.git/stacks/b.yaml@v1.0.0\nport: 8080\n",
		"definitions/skills/foo/SKILL.md": skillBody("foo", "one"),
	}), "definitions", nil)
	if err == nil || !strings.Contains(err.Error(), "stacks/pub.yaml") {
		t.Errorf("err = %v, want the strict parse of stacks/pub.yaml to fail naming it", err)
	}
}

func TestARootStacksFileWithARootAndANearMissCategoryFailsTheScanNamingTheFileAndKey(t *testing.T) {
	for name, body := range map[string]string{
		"singular":          "root: definitions\nskill:\n  - foo\n",
		"an extra s":        "root: definitions\nmcps:\n  - foo\n",
		"another case":      "root: definitions\nSkills:\n  - foo\n",
		"beside a category": "root: definitions\nskills:\n  - foo\nagent:\n  - bar\n",
	} {
		_, err := bump.ScanCatalog(catalogRepo(map[string]string{
			"stacks/pub.yaml":                 body,
			"stacks/real.yaml":                "root: definitions\nskills:\n  - foo\n",
			"definitions/skills/foo/SKILL.md": skillBody("foo", "one"),
		}), "definitions", nil)
		if err == nil || !strings.Contains(err.Error(), "stacks/pub.yaml") {
			t.Errorf("%s: err = %v, want the strict parse of stacks/pub.yaml to fail naming it", name, err)
			continue
		}
		key, _, _ := strings.Cut(strings.TrimPrefix(body, "root: definitions\n"), ":")
		if name == "beside a category" {
			key = "agent"
		}
		if !strings.Contains(err.Error(), key) {
			t.Errorf("%s: err = %v, want it to name the key %q", name, err, key)
		}
	}
}

func TestARootStacksFileWithoutARootIsNotACandidateForANearMissCategory(t *testing.T) {
	s := scan(t, catalogRepo(map[string]string{
		"stacks/notes.yaml":               "skill: go\nlevel: 3\n",
		"stacks/real.yaml":                "root: definitions\nskills:\n  - foo\n",
		"definitions/skills/foo/SKILL.md": skillBody("foo", "one"),
	}), "definitions")
	if len(s.Stacks) != 1 || s.Stacks[0].Path != "stacks/real.yaml" {
		t.Errorf("stacks = %v, want only stacks/real.yaml", s.Stacks)
	}
	assertSkipped(t, s, []string{"stacks/notes.yaml"}, "has keys outside a Stack")
}

func TestARootStacksFileHoldingATopLevelListIsSkipped(t *testing.T) {
	fsys := catalogRepo(map[string]string{
		"stacks/playbook.yaml":            "- hosts: all\n  tasks:\n    - name: ping\n      ping: {}\n",
		"stacks/real.yaml":                "root: definitions\nskills:\n  - foo\n",
		"definitions/skills/foo/SKILL.md": skillBody("foo", "one"),
	})
	s := scan(t, fsys, "definitions")
	if len(s.Stacks) != 1 || s.Stacks[0].Path != "stacks/real.yaml" {
		t.Errorf("stacks = %v, want only stacks/real.yaml", s.Stacks)
	}
}

const kubernetesRole = "apiVersion: rbac.authorization.k8s.io/v1\nkind: Role\nmetadata:\n  name: reader\nrules:\n  - apiGroups: [\"\"]\n    resources: [pods]\n    verbs: [get]\n"

func TestAKubernetesRoleInTheRootStacksDirectoryIsNotAStack(t *testing.T) {
	alone := scan(t, catalogRepo(map[string]string{
		"stacks/rbac.yaml": kubernetesRole,
		".agentic-toolkit/catalog/skills/foo/SKILL.md": skillBody("foo", "one"),
	}), ".agentic-toolkit/catalog")
	if len(alone.Stacks) != 0 {
		t.Errorf("stacks = %v, want none", alone.Stacks)
	}
	assertSkipped(t, alone, []string{"stacks/rbac.yaml"}, "has keys outside a Stack")
	beside := scan(t, catalogRepo(map[string]string{
		"stacks/rbac.yaml":                kubernetesRole,
		"stacks/real.yaml":                "root: definitions\nskills:\n  - foo\n",
		"definitions/skills/foo/SKILL.md": skillBody("foo", "one"),
	}), "definitions")
	if len(beside.Stacks) != 1 || beside.Stacks[0].Path != "stacks/real.yaml" {
		t.Errorf("stacks = %v, want only stacks/real.yaml", beside.Stacks)
	}
	assertSkipped(t, beside, []string{"stacks/rbac.yaml"}, "has keys outside a Stack")
}

func TestASkippedNoteIsOneLinePerFileWhateverTheKeyOrFilenameHolds(t *testing.T) {
	fsys := catalogRepo(map[string]string{
		"stacks/keyed.yaml":              "\"a\\nforged.yaml: skipped (x)\": 1\n",
		"stacks/named\nforged.yaml":      "port: 1\n",
		".agentic-toolkit/catalog/.keep": "",
	})
	s := scan(t, fsys, ".agentic-toolkit/catalog")
	if len(s.Skipped) != 2 {
		t.Fatalf("skipped = %+v, want two", s.Skipped)
	}
	if lines := strings.Split(s.SkippedNote(), "\n"); len(lines) != 2 {
		t.Errorf("note = %q, want one line per skipped file", s.SkippedNote())
	}
	if !slices.Contains(skippedPaths(s), "stacks/named\nforged.yaml") {
		t.Errorf("skipped paths = %q, want the filename kept as it is", skippedPaths(s))
	}
}

func TestARegularFileAtTheNamespaceStacksPathFailsTheScan(t *testing.T) {
	fsys := catalogRepo(map[string]string{
		".agentic-toolkit/catalog/stacks": "x",
		"stacks/pub.yaml":                 "skills:\n  - foo\n",
	})
	_, err := bump.ScanCatalog(fsys, ".agentic-toolkit/catalog", nil)
	if err == nil || !strings.Contains(err.Error(), ".agentic-toolkit/catalog/stacks is not a directory") {
		t.Errorf("err = %v, want one saying the namespace stacks path is not a directory", err)
	}
}

func TestAnUnreadableEntryUnderAShadowedRootStacksDirectoryIsSkipped(t *testing.T) {
	fsys := unreadableDir{catalogRepo(map[string]string{
		".agentic-toolkit/catalog/stacks/new.yaml": "skills:\n  - foo\n",
		"stacks/sub/a.yaml":                        "skills:\n  - foo\n",
	}), "stacks/sub"}
	s := scan(t, fsys, ".agentic-toolkit/catalog")
	assertSkipped(t, s, []string{"stacks/sub"}, "unreadable: permission denied")
	if len(s.Stacks) != 1 {
		t.Errorf("stacks = %v, want only the namespace stack", s.Stacks)
	}
}

func TestAnUnreadableFileUnderAShadowedRootStacksDirectoryIsSkipped(t *testing.T) {
	fsys := unreadableFile{catalogRepo(map[string]string{
		".agentic-toolkit/catalog/stacks/new.yaml": "skills:\n  - foo\n",
		"stacks/a.yaml": "skills:\n  - foo\n",
	}), "stacks/a.yaml"}
	s := scan(t, fsys, ".agentic-toolkit/catalog")
	assertSkipped(t, s, []string{"stacks/a.yaml"}, "unreadable: permission denied")
}

func TestASymlinkedYamlUnderTheRootStacksDirectoryIsSkippedUnread(t *testing.T) {
	fsys := catalogRepo(map[string]string{
		".agentic-toolkit/catalog/stacks/new.yaml": "skills:\n  - foo\n",
		"secret.yaml": "topsecretkey: 1\n",
	})
	fsys["stacks/link.yaml"] = &fstest.MapFile{Data: []byte("topsecretkey: 1\n"), Mode: fs.ModeSymlink}
	s := scan(t, fsys, ".agentic-toolkit/catalog")
	assertSkipped(t, s, []string{"stacks/link.yaml"}, "not a regular file")
	if strings.Contains(s.SkippedNote(), "topsecretkey") {
		t.Errorf("note %q leaks the target's keys", s.SkippedNote())
	}
}

func TestASymlinkedRootStacksDirectoryBesideTheNamespaceStacksDirIsSkippedUnwalked(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".agentic-toolkit/catalog/stacks/new.yaml", "skills:\n  - foo\n")
	write("elsewhere/a.yaml", "topsecretkey: 1\n")
	if err := os.Symlink(filepath.Join(dir, "elsewhere"), filepath.Join(dir, "stacks")); err != nil {
		t.Fatal(err)
	}
	s := scan(t, os.DirFS(dir), ".agentic-toolkit/catalog")
	assertSkipped(t, s, []string{"stacks"}, "not a regular directory")
	body, err := json.Marshal(s.Skipped)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(s.SkippedNote(), "topsecretkey") || strings.Contains(string(body), "topsecretkey") {
		t.Errorf("note %q and body %s leak the target's keys", s.SkippedNote(), body)
	}
}

func writeTree(t *testing.T, dir, rel, body string) {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func assertNoLeak(t *testing.T, s *bump.Scan, secret string) {
	t.Helper()
	body, err := json.Marshal(s.Skipped)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(s.SkippedNote(), secret) || strings.Contains(string(body), secret) {
		t.Errorf("note %q and body %s leak the target's keys", s.SkippedNote(), body)
	}
}

func TestASymlinkedStackFileInAnUnshadowedRootStacksDirectoryIsSkippedUnread(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, "real.yaml", "root: definitions\nskills:\n  - github.com/o/x.git/skills/foo@v1.0.0\ntopsecretkey: 1\n")
	writeTree(t, dir, "definitions/skills/.keep", "")
	if err := os.MkdirAll(filepath.Join(dir, "stacks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "real.yaml"), filepath.Join(dir, "stacks", "default.yaml")); err != nil {
		t.Fatal(err)
	}
	s := scan(t, os.DirFS(dir), "definitions")
	assertSkipped(t, s, []string{"stacks/default.yaml"}, "not a regular file")
	if len(s.Pins) != 0 || len(s.Stacks) != 0 {
		t.Errorf("pins = %v, stacks = %v, want none", s.Pins, s.Stacks)
	}
	assertNoLeak(t, s, "topsecretkey")
}

func TestASymlinkedUnshadowedRootStacksDirectoryIsSkippedUnwalked(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, "elsewhere/a.yaml", "topsecretkey: 1\n")
	writeTree(t, dir, "definitions/skills/.keep", "")
	if err := os.Symlink(filepath.Join(dir, "elsewhere"), filepath.Join(dir, "stacks")); err != nil {
		t.Fatal(err)
	}
	s := scan(t, os.DirFS(dir), "definitions")
	assertSkipped(t, s, []string{"stacks"}, "not a regular directory")
	assertNoLeak(t, s, "topsecretkey")
}

func TestADanglingSymlinkInAnUnshadowedRootStacksDirectoryIsSkipped(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, "definitions/skills/.keep", "")
	if err := os.MkdirAll(filepath.Join(dir, "stacks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "missing.yaml"), filepath.Join(dir, "stacks", "x.yaml")); err != nil {
		t.Fatal(err)
	}
	s := scan(t, os.DirFS(dir), "definitions")
	assertSkipped(t, s, []string{"stacks/x.yaml"}, "not a regular file")
}

// A catalog's stack is consumed on any platform, so a scan reaches what a
// non-Claude fallback requires: a Pin's skill displaced by the catalog's own
// Claude-only one is still Codex's, and a change to the agent only that
// fallback requires is a change. The same stack compared as a plain stack
// root renders for Claude alone and never reaches the agent.
func TestACatalogStackComparesWhatANonClaudeFallbackRequires(t *testing.T) {
	p := newPinned(t,
		map[string]string{
			".agentic-toolkit/catalog/stacks/s.yaml":          "skills:\n  - tidy\n",
			".agentic-toolkit/catalog/skills/tidy/SKILL.md":   "---\nname: tidy\ndescription: d\nrequires:\n  - agents/helper\n---\n\nupstream\n",
			".agentic-toolkit/catalog/agents/helper/AGENT.md": "---\nname: helper\ndescription: d\n---\n\none\n",
		},
		map[string]string{".agentic-toolkit/catalog/agents/helper/AGENT.md": "---\nname: helper\ndescription: d\n---\n\ntwo\n"})
	fsys := catalogRepo(map[string]string{
		".agentic-toolkit/catalog/stacks/local.yaml":    "extends:\n  - " + p.stackURL() + "@v1.0.0\nskills:\n  - tidy\n",
		".agentic-toolkit/catalog/skills/tidy/SKILL.md": "---\nname: tidy\ndescription: d\nplatforms: [claude]\n---\n\nlocal\n",
	})
	s := scan(t, fsys, ".agentic-toolkit/catalog", p.row())

	root := s.Stacks[0].RootIn(fsys)
	c := compare(t, root, p.move(), p.row())
	if !c.Reached || !c.Changed || !hasChange(c.Changes, bump.ChangeDefinition, bump.ChangeModified, "helper") {
		t.Errorf("comparison = %+v, want agent helper modified through tidy's Codex fallback", c)
	}

	root.Catalog = false
	if c := compare(t, root, p.move(), p.row()); c.Changed {
		t.Errorf("a Claude-only stack root reports a change only the Codex fallback reaches: %+v", c.Changes)
	}
}

func TestACatalogStackComparesTheFallbackANarrowedWinnerDisplaces(t *testing.T) {
	const (
		upstream   = ".agentic-toolkit/catalog/skills/tidy/SKILL.md"
		claudeOnly = "---\nname: tidy\ndescription: d\nplatforms: [claude]\n---\n\nlocal\n"
	)
	files := map[string]string{
		".agentic-toolkit/catalog/stacks/s.yaml": "skills:\n  - tidy\n",
		upstream:                                 "---\nname: tidy\ndescription: d\n---\n\none\n",
	}

	p := newPinned(t, files, map[string]string{upstream: "---\nname: tidy\ndescription: d\n---\n\ntwo\n"})
	fsys := catalogRepo(map[string]string{
		".agentic-toolkit/catalog/stacks/local.yaml": "extends:\n  - " + p.stackURL() + "@v1.0.0\nskills:\n  - tidy\n",
		upstream: claudeOnly,
	})
	s := scan(t, fsys, ".agentic-toolkit/catalog", p.row())
	c := compare(t, s.Stacks[0].RootIn(fsys), p.move(), p.row())
	if !c.Reached || !c.Changed || !hasChange(c.Changes, bump.ChangeDefinition, bump.ChangeModified, "tidy") {
		t.Errorf("comparison = %+v, want skill tidy modified through its non-Claude fallback", c)
	}
	if len(c.Shadowed) != 0 {
		t.Errorf("Shadowed = %+v, want none: the Pin still provides tidy where the winner does not render", c.Shadowed)
	}

	same := newPinned(t, files, map[string]string{"README.md": "unrelated\n"})
	fsys = catalogRepo(map[string]string{
		".agentic-toolkit/catalog/stacks/local.yaml": "extends:\n  - " + same.stackURL() + "@v1.0.0\nskills:\n  - tidy\n",
		upstream: claudeOnly,
	})
	s = scan(t, fsys, ".agentic-toolkit/catalog", same.row())
	if c := compare(t, s.Stacks[0].RootIn(fsys), same.move(), same.row()); !c.Reached || c.Changed {
		t.Errorf("a candidate that leaves the fallback alone reports a change: %+v", c)
	}
}
