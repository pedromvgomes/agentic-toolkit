package bump

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"testing"
	"testing/fstest"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

func TestAnAgentHashesItsWholeBundleAndAHookOnlyItsOwnFile(t *testing.T) {
	tree := func(companion, unrelated string) fstest.MapFS {
		return fstest.MapFS{
			"AGENT.md": file("agent"),
			"notes.md": file(companion),
			".agentic-toolkit/catalog/hooks/guard.yaml":   file("hook"),
			".agentic-toolkit/catalog/hooks/README.md":    file(unrelated),
			".agentic-toolkit/catalog/skills/s/SKILL.md":  file("skill"),
			".agentic-toolkit/catalog/skills/s/helper.md": file(companion),
		}
	}
	hash := func(c definitions.Category, entry string, fsys fs.FS) string {
		t.Helper()
		h, err := hashDefinition(resolver.PlannedDefinition{Category: c, SourceFS: fsys, EntryPath: entry}, true)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	one, two := tree("a", "x"), tree("b", "x")
	if hash(definitions.CategoryAgent, "AGENT.md", one) == hash(definitions.CategoryAgent, "AGENT.md", two) {
		t.Error("a changed companion file of an agent bundle is not part of its hash")
	}
	if hash(definitions.CategorySkill, "SKILL.md", one) == hash(definitions.CategorySkill, "SKILL.md", two) {
		t.Error("a changed companion file of a skill bundle is not part of its hash")
	}
	other := tree("a", "y")
	if hash(definitions.CategoryHook, ".agentic-toolkit/catalog/hooks/guard.yaml", one) != hash(definitions.CategoryHook, ".agentic-toolkit/catalog/hooks/guard.yaml", other) {
		t.Error("a file beside a hook is part of the hook's hash")
	}
}

func TestHashDefinitionNeedsASourceFilesystem(t *testing.T) {
	if h, err := hashDefinition(resolver.PlannedDefinition{Category: definitions.CategoryHook}, true); err == nil || h != "" {
		t.Errorf("a definition with no source filesystem hashed to %q, %v", h, err)
	}
	if _, err := scriptsOfDefinition(resolver.PlannedDefinition{Category: definitions.CategoryHook}, true); err == nil {
		t.Error("a definition with no source filesystem hashed its scripts")
	}
}

func TestContentOfNamesTheDefinitionItCannotHash(t *testing.T) {
	good := fstest.MapFS{"SKILL.md": file("s")}
	link := fstest.MapFS{"link": {Data: []byte("real"), Mode: fs.ModeSymlink}, "real/x": file("x")}
	skill := func(srcFS, repoFS fs.FS, from string) *resolver.Plan {
		d := resolver.PlannedDefinition{Category: definitions.CategorySkill, Name: "foo", SourceFS: srcFS, RepoFS: repoFS, EntryPath: "SKILL.md"}
		if from != "" {
			d.Actions = []stack.Action{{Copy: &stack.CopyAction{From: from}}}
		}
		return &resolver.Plan{Definitions: []resolver.PlannedDefinition{d}}
	}
	for name, tc := range map[string]struct {
		plan *resolver.Plan
		want string
	}{
		"no source filesystem": {skill(nil, nil, ""), "skills/foo"},
		"copy through a link":  {skill(good, link, "link/x"), `skills/foo copy from "link/x"`},
	} {
		_, err := contentOf(tc.plan, &Provider{}, map[srcKey]bool{{}: true}, true)
		if err == nil || !contains(err.Error(), tc.want) {
			t.Errorf("%s: error = %v, want one naming %q", name, err, tc.want)
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// openFails is a filesystem whose files cannot be opened, and whose links
// cannot be read, though they list and stat.
type openFails struct{ fstest.MapFS }

func (o openFails) Open(name string) (fs.File, error) {
	if name == "." || name == "d" {
		return o.MapFS.Open(name)
	}
	return nil, errors.New("open refused")
}

func (o openFails) ReadLink(string) (string, error) { return "", errors.New("readlink refused") }

// readFails is a filesystem whose files open and then fail to read.
type readFails struct{ fstest.MapFS }

type brokenFile struct{ fs.File }

func (brokenFile) Read([]byte) (int, error) { return 0, errors.New("read refused") }

func (r readFails) Open(name string) (fs.File, error) {
	f, err := r.MapFS.Open(name)
	if err != nil || name == "." || name == "d" {
		return f, err
	}
	return brokenFile{f}, nil
}

var _ io.Reader = brokenFile{}

func TestHashTreeFailsWhenAFileCannotBeReadOrALinkCannotBeFollowed(t *testing.T) {
	files := fstest.MapFS{"d": {Mode: fs.ModeDir | 0o755}, "d/f": file("x")}
	if h, err := hashTree(openFails{files}, "d", nil); err == nil || h != "" {
		t.Errorf("a file that cannot be opened: %q, %v", h, err)
	}
	if h, err := hashTree(openFails{files}, "d/f", nil); err == nil || h != "" {
		t.Errorf("a file named directly that cannot be opened: %q, %v", h, err)
	}
	if h, err := hashTree(readFails{files}, "d", nil); err == nil || h != "" {
		t.Errorf("a file that cannot be read: %q, %v", h, err)
	}
	links := fstest.MapFS{"d": {Mode: fs.ModeDir | 0o755}, "d/l": {Data: []byte("t"), Mode: fs.ModeSymlink}}
	if h, err := hashTree(openFails{links}, "d", nil); err == nil || h != "" {
		t.Errorf("a link that cannot be read: %q, %v", h, err)
	}
}

func TestHashTreeRefusesAnythingButRegularFilesAndLinks(t *testing.T) {
	pipe := fstest.MapFS{"d": {Mode: fs.ModeDir | 0o755}, "d/p": {Mode: fs.ModeNamedPipe}}
	if h, err := hashTree(pipe, "d", nil); err == nil || h != "" {
		t.Errorf("a named pipe in a tree: %q, %v", h, err)
	}
	if h, err := hashTree(pipe, "d/p", nil); err == nil || h != "" {
		t.Errorf("a named pipe by name: %q, %v", h, err)
	}
}

func TestTheLockedSideCachesWhatItHashesAndNothingElse(t *testing.T) {
	b := &Base{hash: map[srcKey]map[string]item{}}
	k := srcKey{URL: pinURL, Ref: "v1"}
	want := map[string]item{"x": {hash: "h"}}
	b.hash[k] = want
	got, err := b.content(k)
	if err != nil || len(got) != 1 || got["x"].hash != "h" {
		t.Errorf("content = %v, %v; want the cached hashes", got, err)
	}
	other := srcKey{URL: pinURL, Ref: "v2"}
	b.plan = &resolver.Plan{Definitions: []resolver.PlannedDefinition{{Category: definitions.CategoryHook, Name: "g", SourceURL: pinURL, SourceRef: "v2"}}}
	if _, err := b.content(other); err == nil {
		t.Error("a definition with no source filesystem hashed")
	}
	if _, cached := b.hash[other]; cached {
		t.Error("a failed hash was cached")
	}
	b.plan = &resolver.Plan{}
	if _, err := b.content(other); err != nil {
		t.Fatalf("content of a source nothing resolves from: %v", err)
	}
	if _, cached := b.hash[other]; !cached {
		t.Error("a hash that succeeded was not cached")
	}
}

var _ = time.Second

func TestContentOfHashesStackFilesAndSkipsWhatItHasNoTreeFor(t *testing.T) {
	const id = pinURL + "/.agentic-toolkit/catalog/stacks/s.yaml@v1"
	k := srcKey{URL: pinURL, Ref: "v1"}
	plan := &resolver.Plan{StackOrder: []string{"", "local:.agentic-toolkit/catalog/stacks/mine.yaml", id}}
	prov := &Provider{requested: map[srcKey]srcKey{k: k}, resolved: map[srcKey]fs.FS{}}
	set := map[srcKey]bool{k: true}

	if got, err := contentOf(plan, prov, set, true); err != nil || len(got) != 0 {
		t.Errorf("a stack read from a source nothing fetched: %v, %v; want no content", got, err)
	}
	prov.resolved[k] = fstest.MapFS{".agentic-toolkit/catalog/stacks/s.yaml": file("skills:\n  - foo\n")}
	got, err := contentOf(plan, prov, set, true)
	if err != nil || len(got) != 1 {
		t.Fatalf("content = %v, %v; want the one stack file", got, err)
	}
	for key, it := range got {
		if it.change.Kind != ChangeStackFile || it.change.Path != ".agentic-toolkit/catalog/stacks/s.yaml" || it.change.SourceURL != pinURL || key == "" {
			t.Errorf("item %q = %+v, want the stack file at its path and source", key, it.change)
		}
	}
	if got, err := contentOf(plan, prov, map[srcKey]bool{}, true); err != nil || len(got) != 0 {
		t.Errorf("a stack outside the compared sources: %v, %v; want no content", got, err)
	}
	prov.resolved[k] = fstest.MapFS{".agentic-toolkit/catalog/stacks/s.yaml": {Mode: fs.ModeNamedPipe}}
	if _, err := contentOf(plan, prov, set, true); err == nil || !contains(err.Error(), "stack "+id) {
		t.Errorf("an unhashable stack file: error = %v, want the stack named", err)
	}
}

func TestContentOfSkipsAnActionThatCopiesNothing(t *testing.T) {
	plan := &resolver.Plan{Definitions: []resolver.PlannedDefinition{{
		Category: definitions.CategorySkill, Name: "foo", EntryPath: "SKILL.md",
		SourceFS: fstest.MapFS{"SKILL.md": file("s")},
		Actions:  []stack.Action{{}},
	}}}
	got, err := contentOf(plan, &Provider{}, map[srcKey]bool{{}: true}, true)
	if err != nil || len(got) != 1 {
		t.Errorf("content = %v, %v; want the skill alone", got, err)
	}
}

// listFails is a filesystem whose directory cannot be listed.
type listFails struct{ fstest.MapFS }

func (listFails) ReadDir(string) ([]fs.DirEntry, error) { return nil, errors.New("list refused") }

// infoFails lists entries whose Info fails.
type infoFails struct{ fstest.MapFS }

type noInfo struct{ fs.DirEntry }

func (noInfo) Info() (fs.FileInfo, error) { return nil, errors.New("info refused") }

func (i infoFails) ReadDir(name string) ([]fs.DirEntry, error) {
	entries, err := i.MapFS.ReadDir(name)
	for k, e := range entries {
		entries[k] = noInfo{e}
	}
	return entries, err
}

func TestHashTreeFailsWhenADirectoryCannotBeWalked(t *testing.T) {
	files := fstest.MapFS{"d": {Mode: fs.ModeDir | 0o755}, "d/f": file("x")}
	if h, err := hashTree(listFails{files}, "d", nil); err == nil || h != "" {
		t.Errorf("a directory that cannot be listed: %q, %v", h, err)
	}
	keepAll := func(string, fs.FileMode) bool { return true }
	if h, err := hashTree(infoFails{files}, "d", keepAll); err == nil || h != "" {
		t.Errorf("an entry whose mode cannot be read: %q, %v", h, err)
	}
}

func TestALockedBundleRecordsALinkRenderWouldRefuseByItsTargetAndACandidateFails(t *testing.T) {
	repo := fstest.MapFS{
		"skills/foo/SKILL.md": file("s"),
		"skills/foo/link.md":  {Data: []byte("/etc/hosts"), Mode: fs.ModeSymlink},
	}
	sub, err := fs.Sub(repo, "skills/foo")
	if err != nil {
		t.Fatal(err)
	}
	for name, d := range map[string]resolver.PlannedDefinition{
		"a refused link": {Category: definitions.CategorySkill, Name: "foo", EntryPath: "SKILL.md", SourceFS: sub, SourceDir: "skills/foo", RepoFS: repo},
		"no repository":  {Category: definitions.CategorySkill, Name: "foo", EntryPath: "SKILL.md", SourceFS: sub, SourceDir: "skills/foo"},
	} {
		if h, err := hashDefinition(d, false); err != nil || h == "" {
			t.Errorf("%s on the locked side: %q, %v; want a hash", name, h, err)
		}
		if h, err := hashDefinition(d, true); err == nil || h != "" || !contains(err.Error(), "link.md") {
			t.Errorf("%s on the candidate side: %q, %v; want an error naming the link", name, h, err)
		}
	}
}

func TestACompanionLinkHashesTheBytesOfTheFileItResolvesTo(t *testing.T) {
	hash := func(target string) string {
		t.Helper()
		repo := fstest.MapFS{
			"skills/foo/SKILL.md":     file("s"),
			"skills/foo/notes.md":     {Data: []byte("../bar/notes.md"), Mode: fs.ModeSymlink},
			"skills/bar/notes.md":     file(target),
			"skills/bar/unrelated.md": file("u"),
		}
		sub, err := fs.Sub(repo, "skills/foo")
		if err != nil {
			t.Fatal(err)
		}
		h, err := hashDefinition(resolver.PlannedDefinition{Category: definitions.CategorySkill, EntryPath: "SKILL.md", SourceFS: sub, SourceDir: "skills/foo", RepoFS: repo}, true)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	if hash("one") == hash("two") {
		t.Error("a change to the file a companion link resolves to is not part of the bundle's hash")
	}
}

// lstatFails stats everything but the names in failing, which it refuses.
type lstatFails struct {
	fstest.MapFS
	failing map[string]bool
}

func (l lstatFails) Lstat(name string) (fs.FileInfo, error) {
	if l.failing[name] {
		return nil, errors.New("lstat refused")
	}
	return l.MapFS.Lstat(name)
}

func TestALockedBundleWhoseRefusedLinkCannotBeStatedFailsTheHash(t *testing.T) {
	src := lstatFails{
		MapFS: fstest.MapFS{
			"SKILL.md": file("s"),
			"link.md":  {Data: []byte("/etc/hosts"), Mode: fs.ModeSymlink},
		},
		failing: map[string]bool{"link.md": true},
	}
	d := resolver.PlannedDefinition{Category: definitions.CategorySkill, Name: "foo", EntryPath: "SKILL.md", SourceFS: src}
	if h, err := hashDefinition(d, false); err == nil || h != "" || !contains(err.Error(), "lstat refused") {
		t.Errorf("a link that cannot be stated hashed to %q, %v; want the lstat failure", h, err)
	}
}

func TestAResolvedLinkRecordFailsWhenTheLinkOrItsTargetCannotBeRead(t *testing.T) {
	links := fstest.MapFS{"l": {Data: []byte("t"), Mode: fs.ModeSymlink}}
	var w bytes.Buffer
	err := hashResolvedLink(&w, openFails{links}, fstest.MapFS{"t": file("x")}, "l", "l", "t", true)
	if err == nil || !contains(err.Error(), "readlink refused") || w.Len() != 0 {
		t.Errorf("an unreadable link: %v, wrote %q; want the readlink failure and nothing written", err, w.String())
	}

	w.Reset()
	err = hashResolvedLink(&w, links, fstest.MapFS{}, "l", "l", "t", true)
	if err == nil || !contains(err.Error(), "symbolic link l:") || w.Len() != 0 {
		t.Errorf("an unreadable canonical file: %v, wrote %q; want an error naming the link and nothing written", err, w.String())
	}
}

// Render copies a file's execute bit, so a version that changes only that bit
// changes what is rendered.
func TestTheExecuteBitOfAFileAndOfALinksTargetIsPartOfTheHash(t *testing.T) {
	hash := func(own, linked fs.FileMode) string {
		t.Helper()
		repo := fstest.MapFS{
			"skills/foo/run.sh":  {Data: []byte("x"), Mode: own},
			"skills/foo/link.sh": {Data: []byte("../bar/run.sh"), Mode: fs.ModeSymlink},
			"skills/bar/run.sh":  {Data: []byte("x"), Mode: linked},
		}
		sub, err := fs.Sub(repo, "skills/foo")
		if err != nil {
			t.Fatal(err)
		}
		h, err := hashDefinition(resolver.PlannedDefinition{Category: definitions.CategorySkill, SourceFS: sub, SourceDir: "skills/foo", RepoFS: repo}, true)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	plain := hash(0o644, 0o644)
	if hash(0o755, 0o644) == plain {
		t.Error("a companion's execute bit is not part of the bundle's hash")
	}
	if hash(0o644, 0o755) == plain {
		t.Error("the execute bit of the file a companion link names is not part of the bundle's hash")
	}
	if hash(0o600, 0o600) != plain {
		t.Error("permission bits render does not copy are part of the hash")
	}
}

// Render copies the execute bit of a companion and of a copied file, and of
// nothing else, so only theirs can change what a Bump renders.
func TestOnlyTheExecuteBitRenderCopiesChangesTheComparison(t *testing.T) {
	const stackID = "github.com/o/r.git/stacks/a.yaml@main"
	k := srcKey{URL: "github.com/o/r.git", Ref: "main"}
	content := func(flipped string) map[string]item {
		t.Helper()
		mode := func(name string) fs.FileMode {
			if name == flipped {
				return 0o755
			}
			return 0o644
		}
		f := func(name string) *fstest.MapFile { return &fstest.MapFile{Data: []byte("x"), Mode: mode(name)} }
		repo := fstest.MapFS{
			"skills/s/SKILL.md":  f("SKILL.md"),
			"skills/s/helper.md": f("companion"),
			"rules/r.md":         f("rule"),
			"docs/copied.md":     f("copy"),
			"stacks/a.yaml":      f("stack"),
		}
		sub, err := fs.Sub(repo, "skills/s")
		if err != nil {
			t.Fatal(err)
		}
		plan := &resolver.Plan{
			StackOrder: []string{stackID},
			Definitions: []resolver.PlannedDefinition{
				{Category: definitions.CategorySkill, Name: "s", SourceURL: k.URL, SourceRef: k.Ref, SourceFS: sub, RepoFS: repo, SourceDir: "skills/s", EntryPath: "SKILL.md",
					Actions: []stack.Action{{Copy: &stack.CopyAction{From: "docs/copied.md"}}}},
				{Category: definitions.CategoryRule, Name: "r", SourceURL: k.URL, SourceRef: k.Ref, SourceFS: repo, RepoFS: repo, EntryPath: "rules/r.md"},
			},
		}
		prov := &Provider{requested: map[srcKey]srcKey{k: k}, resolved: map[srcKey]fs.FS{k: repo}}
		out, err := contentOf(plan, prov, map[srcKey]bool{k: true}, true)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	base := content("")
	if len(base) != 4 {
		t.Fatalf("content = %v, want a skill, its copy, a rule and a stack", base)
	}
	for _, name := range []string{"SKILL.md", "rule", "stack"} {
		if got := diff(base, content(name)); len(got) != 0 {
			t.Errorf("%s: changes = %+v, want none", name, got)
		}
	}
	for name, kind := range map[string]ChangeKind{"companion": ChangeDefinition, "copy": ChangeCopy} {
		if got := diff(base, content(name)); len(got) != 1 || got[0].Kind != kind || !got[0].Script {
			t.Errorf("%s: changes = %+v, want one %s naming a script", name, got, kind)
		}
	}
}

func TestTheExecuteBitBehindALinkedEntryFileIsNotPartOfTheHash(t *testing.T) {
	hash := func(mode fs.FileMode) string {
		t.Helper()
		repo := fstest.MapFS{
			"skills/foo/SKILL.md": {Data: []byte("../bar/SKILL.md"), Mode: fs.ModeSymlink},
			"skills/bar/SKILL.md": {Data: []byte("x"), Mode: mode},
		}
		sub, err := fs.Sub(repo, "skills/foo")
		if err != nil {
			t.Fatal(err)
		}
		h, err := hashDefinition(resolver.PlannedDefinition{Category: definitions.CategorySkill, SourceFS: sub, SourceDir: "skills/foo", RepoFS: repo, EntryPath: "SKILL.md"}, true)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	if hash(0o644) != hash(0o755) {
		t.Error("the execute bit of a linked entry file, which render does not copy, is part of the hash")
	}
}

func TestAHashedRecordHoldsTheExecuteBitOfACopiedFileOnly(t *testing.T) {
	repo := fstest.MapFS{
		"run.sh": {Data: []byte("x"), Mode: 0o700},
		"l":      {Data: []byte("run.sh"), Mode: fs.ModeSymlink},
	}
	for copied, bit := range map[bool]string{true: "true", false: "false"} {
		var file, link bytes.Buffer
		if err := hashFile(&file, repo, "run.sh", "rel", copied); err != nil {
			t.Fatal(err)
		}
		if err := hashResolvedLink(&link, repo, repo, "l", "rel", "run.sh", copied); err != nil {
			t.Fatal(err)
		}
		if want := "rel\x00" + bit + "\x001\x00x"; file.String() != want {
			t.Errorf("file record = %q, want %q", file.String(), want)
		}
		if want := "rel\x00resolved\x006\x00run.sh\x00" + bit + "\x001\x00x"; link.String() != want {
			t.Errorf("link record = %q, want %q", link.String(), want)
		}
	}
}
