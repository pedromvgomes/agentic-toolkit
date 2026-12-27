package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/adapters/fsops"
	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/review"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
)

const (
	stackFile       = ".agentic-toolkit/catalog/stacks/base.yaml"
	stackNoteFile   = ".agentic-toolkit/catalog/review-notes/git.md"
	stackInstrFile  = ".agentic-toolkit/catalog/instructions/git.md"
	stackNoteBody   = "---\ninclude: [instructions/git]\n---\nSTACK NOTE BODY\n"
	stackInstrBody  = "---\ndescription: Git rules.\n---\nINCLUDED INSTRUCTION\n"
	gitNoteStackDef = "instructions:\n  - git\nreview-notes:\n  - git\n"
)

// notesRepo is a git repository whose commits nothing on the machine signs.
type notesRepo struct {
	t   *testing.T
	dir string
}

func newNotesRepo(t *testing.T) *notesRepo {
	t.Helper()
	dir := initRepo(t)
	gitIn(t, dir, "config", "commit.gpgsign", "false")
	return &notesRepo{t: t, dir: dir}
}

func (r *notesRepo) write(name, body string) {
	r.t.Helper()
	full := filepath.Join(r.dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func (r *notesRepo) commit(msg string) string {
	r.t.Helper()
	gitIn(r.t, r.dir, "add", "-A")
	gitIn(r.t, r.dir, "commit", "--allow-empty", "-q", "-m", msg)
	cmd := exec.Command("git", "rev-parse", "HEAD")
	cmd.Dir = r.dir
	out, err := cmd.Output()
	if err != nil {
		r.t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

// publishedStack is a Stack's publisher: a bare repository reachable by a
// file:// URL, which a fetch would reach, holding a stack with one note that
// includes one instruction.
func publishedStack(t *testing.T) (url, sha, bare string) {
	t.Helper()
	pub := newNotesRepo(t)
	pub.write(stackFile, gitNoteStackDef)
	pub.write(stackNoteFile, stackNoteBody)
	pub.write(stackInstrFile, stackInstrBody)
	sha = pub.commit("publish")
	bare = filepath.Join(t.TempDir(), "stacks.git")
	gitIn(t, pub.dir, "clone", "--bare", "-q", ".", bare)
	return "file://" + bare, sha, bare
}

// isolatedCache points the machine's source cache at an empty directory and
// returns it.
func isolatedCache(t *testing.T) *sourcestore.Cache {
	t.Helper()
	xdg := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", xdg)
	cache, err := sourcestore.DefaultCache()
	if err != nil {
		t.Fatal(err)
	}
	return cache
}

func pinLock(url, sha string) *lockfile.Lockfile {
	return &lockfile.Lockfile{
		Version: lockfile.Version,
		Sources: []lockfile.ResolvedSource{{URL: url, Ref: "main", SHA: sha}},
	}
}

// writeLock writes a lockfile pinning url at sha into repo's working tree. A
// commit made after it holds it; one made before it does not.
func writeLock(t *testing.T, repo, url, sha string) {
	t.Helper()
	body := fmt.Sprintf("version: %d\nsources:\n  - url: %s\n    ref: main\n    sha: %s\n", lockfile.Version, url, sha)
	full := filepath.Join(repo, filepath.FromSlash(LockFileName))
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// publishedStackTwice is a Stack's publisher holding two commits, both in the
// machine's source cache: first carries stackNoteBody, second rewrites the
// note to "LAX NOTE BODY\n".
func publishedStackTwice(t *testing.T, cache *sourcestore.Cache) (url, first, second string) {
	t.Helper()
	pub := newNotesRepo(t)
	pub.write(stackFile, gitNoteStackDef)
	pub.write(stackNoteFile, stackNoteBody)
	pub.write(stackInstrFile, stackInstrBody)
	first = pub.commit("publish")
	pub.write(stackNoteFile, "---\ninclude: [instructions/git]\n---\nLAX NOTE BODY\n")
	second = pub.commit("loosen the note")
	bare := filepath.Join(t.TempDir(), "stacks.git")
	gitIn(t, pub.dir, "clone", "--bare", "-q", ".", bare)
	url = "file://" + bare
	for _, sha := range []string{first, second} {
		if err := sourcestore.NewFrozenProvider(cache, pinLock(url, sha)).Hydrate(); err != nil {
			t.Fatalf("hydrate %s: %v", sha, err)
		}
	}
	return url, first, second
}

func remoteManifest(url string) string {
	return "stacks:\n  - " + url + "/" + stackFile + "@main\n"
}

// A remote Stack's notes and their includes reach a review through the
// lockfile and the cache alone: the publisher is gone by the time the review
// reads them.
func TestAConsumerComposingARemoteStackIsHeldToItsNotesAndIncludes(t *testing.T) {
	url, sha, bare := publishedStack(t)
	cache := isolatedCache(t)
	if err := sourcestore.NewFrozenProvider(cache, pinLock(url, sha)).Hydrate(); err != nil {
		t.Fatalf("hydrate: %v", err)
	}
	if err := os.Rename(bare, bare+".gone"); err != nil {
		t.Fatal(err)
	}

	repo := newNotesRepo(t)
	repo.write(ConfigFileName, remoteManifest(url))
	repo.write("a.go", "package a\n")
	writeLock(t, repo.dir, url, sha)
	base := repo.commit("base")

	notes, err := stackNotesAtBase(repo.dir, base)
	if err != nil {
		t.Fatalf("stackNotesAtBase: %v", err)
	}
	if len(notes) != 1 {
		t.Fatalf("notes = %+v, want the stack's one", notes)
	}
	n := notes[0]
	if n.Name != "git" || n.Body != "STACK NOTE BODY\n" {
		t.Errorf("note = %+v", n)
	}
	if len(n.Includes) != 1 || n.Includes[0].Path != "instructions/git" || n.Includes[0].Body != "INCLUDED INSTRUCTION\n" {
		t.Errorf("includes = %+v, want the instruction's body without its front matter", n.Includes)
	}
	if n.Stack.URL != url || n.Stack.Path != stackFile || n.Stack.SHA != sha {
		t.Errorf("stack = %+v, want %s %s at %s", n.Stack, url, stackFile, sha)
	}
}

// The dry run and the JSON record name each Stack's note with its Stack and
// the commit that Stack is pinned at.
func TestADryRunNamesEachStackNotesStackAndPinnedCommit(t *testing.T) {
	url, sha, _ := publishedStack(t)
	cache := isolatedCache(t)
	if err := sourcestore.NewFrozenProvider(cache, pinLock(url, sha)).Hydrate(); err != nil {
		t.Fatalf("hydrate: %v", err)
	}
	repo := newNotesRepo(t)
	repo.write(ConfigFileName, remoteManifest(url))
	repo.write(review.NotesDir+"/repo.md", "REPO RULE\n")
	repo.write("a.go", "package a\n")
	writeLock(t, repo.dir, url, sha)
	base := repo.commit("base")
	repo.write("a.go", "package a\n\nvar x = 1\n")
	repo.commit("change")

	var out bytes.Buffer
	env := &Env{Stdin: strings.NewReader(""), Stdout: &out, Stderr: io.Discard, WorkDir: repo.dir}
	target := reviewTarget{base: base, head: "HEAD", context: "worktree"}
	if _, err := reviewChange(context.Background(), env, target, runFlags{dryRun: true, json: true}, clientSeam{}, failingEngine); err != nil {
		t.Fatalf("dry run: %v", err)
	}
	var plan reviewPlanJSON
	if err := json.Unmarshal(out.Bytes(), &plan); err != nil {
		t.Fatalf("decode %q: %v", out.String(), err)
	}
	if len(plan.Notes) != 2 || plan.Notes[1] != review.NotesDir+"/repo.md" {
		t.Errorf("notes = %v, want the stack's note before the repo's", plan.Notes)
	}
	if len(plan.StackNotes) != 1 {
		t.Fatalf("stack_notes = %+v", plan.StackNotes)
	}
	got := plan.StackNotes[0]
	if got.Name != "git" || got.StackURL != url || got.StackPath != stackFile || got.StackSHA != sha || got.Path != plan.Notes[0] {
		t.Errorf("stack_notes[0] = %+v", got)
	}
	if !strings.Contains(plan.Runs[0].Prompt, "INCLUDED INSTRUCTION") {
		t.Error("the stack note's include did not reach the reviewers")
	}

	out.Reset()
	if _, err := reviewChange(context.Background(), env, target, runFlags{dryRun: true}, clientSeam{}, failingEngine); err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if want := "stack:    git from " + url + " " + stackFile + " at " + sha; !strings.Contains(out.String(), want) {
		t.Errorf("the dry run does not say %q:\n%s", want, out.String())
	}
}

// A pin the lockfile holds and a commit the cache lacks fails the review, and
// the review fetches nothing to make up for it, though the publisher is there
// to be fetched from.
func TestAReviewCannotFetchAStack(t *testing.T) {
	url, sha, _ := publishedStack(t)
	cache := isolatedCache(t)
	repo := newNotesRepo(t)
	repo.write(ConfigFileName, remoteManifest(url))
	writeLock(t, repo.dir, url, sha)
	base := repo.commit("base")

	engine := &cannedEngine{review: reviewFor(true)}
	env := &Env{Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: io.Discard, WorkDir: repo.dir}
	_, err := reviewChange(context.Background(), env, reviewTarget{base: base, head: "HEAD", context: "worktree"}, runFlags{}, clientSeam{}, engine.run)
	if err == nil || !strings.Contains(err.Error(), "agtk sync") {
		t.Fatalf("a cold cache did not fail the review naming agtk sync: %v", err)
	}
	if len(engine.calls) != 0 {
		t.Error("a review with a stack it could not read ran its panel")
	}
	if cache.HasSource(url, sha) {
		t.Error("the review fetched the pinned commit into the cache")
	}
	if entries, _ := os.ReadDir(cache.Root()); len(entries) != 0 {
		t.Errorf("the cache gained %d entries during a review", len(entries))
	}
}

func TestAStackTheLockfileDoesNotPinFailsTheReviewNamingAgtkSync(t *testing.T) {
	url, _, _ := publishedStack(t)
	isolatedCache(t)
	repo := newNotesRepo(t)
	repo.write(ConfigFileName, remoteManifest(url))
	base := repo.commit("base")

	_, err := stackNotesAtBase(repo.dir, base)
	if err == nil || !strings.Contains(err.Error(), "agtk sync") || !strings.Contains(err.Error(), url) {
		t.Errorf("a stack with no pin: %v", err)
	}
	// The base commits no lockfile, so the machine's is read and `agtk sync`
	// here is the remedy; nothing sends the repair to the base.
	if err != nil && strings.Contains(err.Error(), "at the base itself") {
		t.Errorf("a pin the machine's lockfile lacks was sent to the base: %v", err)
	}
}

// Which commit of a remote Stack is read is the origin base's lockfile's to
// decide. A branch that re-pins the Stack to another commit the cache holds,
// in the lockfile it commits and checks out, changes nothing.
func TestABranchEditToTheCommittedLockfileDoesNotChangeWhichCommitIsRead(t *testing.T) {
	cache := isolatedCache(t)
	url, first, second := publishedStackTwice(t, cache)

	repo := newNotesRepo(t)
	repo.write(ConfigFileName, remoteManifest(url))
	writeLock(t, repo.dir, url, first)
	base := repo.commit("base")
	writeLock(t, repo.dir, url, second)
	repo.commit("re-pin the stack")

	notes, err := stackNotesAtBase(repo.dir, base)
	if err != nil {
		t.Fatalf("stackNotesAtBase: %v", err)
	}
	if len(notes) != 1 || notes[0].Body != "STACK NOTE BODY\n" || notes[0].Stack.SHA != first {
		t.Errorf("notes = %+v, want the note at the base's pin %s", notes, first)
	}
}

// A repo that keeps its lockfile out of git is read at the pins of the one on
// the machine.
func TestABaseThatCommitsNoLockfileIsReadAtTheMachinesPins(t *testing.T) {
	cache := isolatedCache(t)
	url, _, second := publishedStackTwice(t, cache)

	repo := newNotesRepo(t)
	repo.write(".gitignore", "/"+LockFileName+"\n")
	repo.write(ConfigFileName, remoteManifest(url))
	writeLock(t, repo.dir, url, second)
	base := repo.commit("base")
	if present, err := pathAtBase(repo.dir, base, "origin base", LockFileName); err != nil || present {
		t.Fatalf("the fixture commits a lockfile: %v, %v", present, err)
	}

	notes, err := stackNotesAtBase(repo.dir, base)
	if err != nil {
		t.Fatalf("stackNotesAtBase: %v", err)
	}
	if len(notes) != 1 || notes[0].Body != "LAX NOTE BODY\n" || notes[0].Stack.SHA != second {
		t.Errorf("notes = %+v, want the note at the machine's pin %s", notes, second)
	}
}

// The base's pin is read from the cache or not at all: a branch that re-pins
// to a commit the cache holds does not stand in for one the cache lacks.
func TestABasePinTheCacheLacksFailsTheReviewNamingAgtkSync(t *testing.T) {
	url, absent, _ := publishedStack(t)
	cache := isolatedCache(t)
	cachedURL, cached, _ := publishedStackTwice(t, cache)
	if cachedURL == url {
		t.Fatal("the fixture's publishers share a url")
	}

	repo := newNotesRepo(t)
	repo.write(ConfigFileName, remoteManifest(url))
	writeLock(t, repo.dir, url, absent)
	base := repo.commit("base")
	repo.write(ConfigFileName, remoteManifest(cachedURL))
	writeLock(t, repo.dir, cachedURL, cached)
	repo.commit("point at a cached stack")

	_, err := stackNotesAtBase(repo.dir, base)
	if err == nil || !strings.Contains(err.Error(), "agtk sync") || !strings.Contains(err.Error(), absent) {
		t.Errorf("a base pin the cache lacks: %v", err)
	}
	if cache.HasSource(url, absent) {
		t.Error("the review fetched the base's pin into the cache")
	}
}

// A lockfile the base commits is the base's, so one that does not parse fails
// the review rather than falling back to the machine's.
func TestAnUnparsableLockfileAtTheBaseFailsTheReview(t *testing.T) {
	cache := isolatedCache(t)
	url, first, _ := publishedStackTwice(t, cache)

	repo := newNotesRepo(t)
	repo.write(ConfigFileName, remoteManifest(url))
	repo.write(LockFileName, "version: 2\nsurprise: true\n")
	base := repo.commit("base")
	writeLock(t, repo.dir, url, first)
	repo.commit("repair the lockfile")

	_, err := stackNotesAtBase(repo.dir, base)
	if err == nil || !strings.Contains(err.Error(), "origin base") || !strings.Contains(err.Error(), LockFileName) {
		t.Fatalf("an unparsable lockfile at the base: %v", err)
	}
	// The branch above repairs the lockfile and is still refused, so the error
	// has to send the repair to the base rather than to this branch.
	if !strings.Contains(err.Error(), "repaired at the base itself") || !strings.Contains(err.Error(), "never reads the branch's lockfile") {
		t.Errorf("the error does not say the repair lands at the base: %v", err)
	}
}

// A base pin the cache lacks is cached from a checkout of the origin base:
// syncing the branch caches the branch's pins, which the review does not read.
func TestABasePinTheCacheLacksNamesACheckoutOfTheOriginBase(t *testing.T) {
	url, absent, _ := publishedStack(t)
	isolatedCache(t)
	repo := newNotesRepo(t)
	repo.write(ConfigFileName, remoteManifest(url))
	writeLock(t, repo.dir, url, absent)
	base := repo.commit("base")

	_, err := stackNotesAtBase(repo.dir, base)
	if !errors.Is(err, sourcestore.ErrSourceNotCached) {
		t.Fatalf("a base pin the cache lacks: %v, want %v", err, sourcestore.ErrSourceNotCached)
	}
	if !strings.Contains(err.Error(), "the origin base's") || !strings.Contains(err.Error(), "on a checkout of the origin base") {
		t.Errorf("the error does not send the fetch to a checkout of the origin base: %v", err)
	}
}

// A pin the base's committed lockfile lacks is added at the base: the branch's
// lockfile, which `agtk sync` on the branch writes, is never read.
func TestAPinTheBasesLockfileLacksMustBeAddedAtTheBase(t *testing.T) {
	url, _, _ := publishedStack(t)
	cache := isolatedCache(t)
	otherURL, other, _ := publishedStackTwice(t, cache)

	repo := newNotesRepo(t)
	repo.write(ConfigFileName, remoteManifest(url))
	writeLock(t, repo.dir, otherURL, other)
	base := repo.commit("base")

	_, err := stackNotesAtBase(repo.dir, base)
	if !errors.Is(err, sourcestore.ErrPinNotFound) {
		t.Fatalf("a pin the base's lockfile lacks: %v, want %v", err, sourcestore.ErrPinNotFound)
	}
	if !strings.Contains(err.Error(), "committed at the origin base lacks a pin") || !strings.Contains(err.Error(), "added at the base itself") || !strings.Contains(err.Error(), url) {
		t.Errorf("the error does not say the pin must be added at the base: %v", err)
	}
}

// Several rows and no mark for an entry without a ref is repaired at the base
// too: a lock run on the branch marks a lockfile the review never reads.
func TestAnUnmarkedLockfileAtTheBaseMustBeRelockedAtTheBase(t *testing.T) {
	cache := isolatedCache(t)
	url, first, second := publishedStackTwice(t, cache)

	repo := newNotesRepo(t)
	repo.write(ConfigFileName, strings.Replace(remoteManifest(url), "@main", "", 1))
	writeLock(t, repo.dir, url, first)
	lockPath := filepath.Join(repo.dir, filepath.FromSlash(LockFileName))
	raw, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	row := fmt.Sprintf("  - url: %s\n    ref: v1\n    sha: %s\n", url, second)
	if err := os.WriteFile(lockPath, append(raw, row...), 0o600); err != nil {
		t.Fatal(err)
	}
	base := repo.commit("base")

	_, err = stackNotesAtBase(repo.dir, base)
	if !errors.Is(err, lockfile.ErrSeveralRefs) || !strings.Contains(err.Error(), "added at the base itself") {
		t.Errorf("an unmarked lockfile at the base: %v; want ErrSeveralRefs and the repair at the base", err)
	}
}

// A lockfile the base commits as a symlink is withheld from the view of the
// base, and fails the review rather than reading as no lockfile.
func TestASymlinkedLockfileAtTheBaseFailsTheReview(t *testing.T) {
	cache := isolatedCache(t)
	url, first, _ := publishedStackTwice(t, cache)

	repo := newNotesRepo(t)
	repo.write(ConfigFileName, remoteManifest(url))
	writeLock(t, repo.dir, url, first)
	lock := filepath.Join(repo.dir, filepath.FromSlash(LockFileName))
	if err := os.Rename(lock, lock+".real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("lock.yaml.real", lock); err != nil {
		t.Skipf("this filesystem does not do symlinks: %v", err)
	}
	base := repo.commit("base")

	_, err := stackNotesAtBase(repo.dir, base)
	if err == nil || !strings.Contains(err.Error(), "origin base") || !strings.Contains(err.Error(), LockFileName) {
		t.Errorf("a symlinked lockfile at the base: %v", err)
	}
}

// Which Stacks apply, and what their notes say, is the origin base's to
// decide. A branch that points the manifest at another Stack and rewrites the
// one the base names changes neither.
func TestABranchEditToTheManifestDoesNotChangeWhichStacksApply(t *testing.T) {
	isolatedCache(t)
	repo := newNotesRepo(t)
	repo.write(ConfigFileName, "stacks:\n  - ./.agentic-toolkit/catalog/stacks/strict.yaml\n")
	repo.write(".agentic-toolkit/catalog/stacks/strict.yaml", "review-notes:\n  - strict\n")
	repo.write(".agentic-toolkit/catalog/review-notes/strict.md", "BASE STRICT\n")
	base := repo.commit("base")

	repo.write(ConfigFileName, "stacks:\n  - ./.agentic-toolkit/catalog/stacks/lax.yaml\n")
	repo.write(".agentic-toolkit/catalog/stacks/lax.yaml", "review-notes:\n  - lax\n")
	repo.write(".agentic-toolkit/catalog/review-notes/lax.md", "BRANCH LAX\n")
	repo.write(".agentic-toolkit/catalog/review-notes/strict.md", "BRANCH STRICT\n")
	repo.commit("loosen the rules")

	notes, err := stackNotesAtBase(repo.dir, base)
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 1 || notes[0].Name != "strict" || notes[0].Body != "BASE STRICT\n" {
		t.Errorf("notes = %+v, want the base's stack and its note as the base wrote it", notes)
	}
	if notes[0].Stack.URL != "" || notes[0].Stack.SHA != "" || notes[0].Stack.Path != ".agentic-toolkit/catalog/stacks/strict.yaml" {
		t.Errorf("stack = %+v, want the local stack by its path", notes[0].Stack)
	}
}

// A repo whose Stacks are all local pins nothing, so it needs no lockfile.
func TestLocalOnlyStacksNeedNoLockfile(t *testing.T) {
	isolatedCache(t)
	repo := newNotesRepo(t)
	repo.write(ConfigFileName, "stacks:\n  - ./.agentic-toolkit/catalog/stacks/team.yaml\n")
	repo.write(".agentic-toolkit/catalog/stacks/team.yaml", gitNoteStackDef)
	repo.write(stackNoteFile, stackNoteBody)
	repo.write(stackInstrFile, stackInstrBody)
	base := repo.commit("base")
	if _, err := os.Stat(filepath.Join(repo.dir, filepath.FromSlash(LockFileName))); !os.IsNotExist(err) {
		t.Fatalf("the fixture has a lockfile: %v", err)
	}

	notes, err := stackNotesAtBase(repo.dir, base)
	if err != nil {
		t.Fatalf("stackNotesAtBase: %v", err)
	}
	if len(notes) != 1 || len(notes[0].Includes) != 1 || notes[0].Includes[0].Body != "INCLUDED INSTRUCTION\n" {
		t.Errorf("notes = %+v", notes)
	}
}

// A local Stack's notes need no source its render alone needs: a skill it
// lists by URL is neither pinned nor cached, and the review still reads the
// notes.
func TestALocalStackListingAnUnpinnedRemoteSkillStillYieldsItsNotes(t *testing.T) {
	isolatedCache(t)
	repo := newNotesRepo(t)
	repo.write(ConfigFileName, "stacks:\n  - ./.agentic-toolkit/catalog/stacks/team.yaml\n")
	repo.write(".agentic-toolkit/catalog/stacks/team.yaml",
		"skills:\n  - https://github.com/acme/skills.git/skills/tidy@main\n"+gitNoteStackDef)
	repo.write(stackNoteFile, stackNoteBody)
	repo.write(stackInstrFile, stackInstrBody)
	base := repo.commit("base")

	notes, err := stackNotesAtBase(repo.dir, base)
	if err != nil {
		t.Fatalf("stackNotesAtBase: %v", err)
	}
	if len(notes) != 1 || len(notes[0].Includes) != 1 || notes[0].Includes[0].Body != "INCLUDED INSTRUCTION\n" {
		t.Errorf("notes = %+v", notes)
	}
}

// An instruction a note includes is read from the source its Stack lists it
// by, through the lockfile and the cache.
func TestANoteIncludingARemoteInstructionReadsItFromTheCache(t *testing.T) {
	url, sha, bare := publishedStack(t)
	cache := isolatedCache(t)
	if err := sourcestore.NewFrozenProvider(cache, pinLock(url, sha)).Hydrate(); err != nil {
		t.Fatalf("hydrate: %v", err)
	}
	if err := os.Rename(bare, bare+".gone"); err != nil {
		t.Fatal(err)
	}

	repo := newNotesRepo(t)
	repo.write(ConfigFileName, "stacks:\n  - ./.agentic-toolkit/catalog/stacks/team.yaml\n")
	repo.write(".agentic-toolkit/catalog/stacks/team.yaml",
		"instructions:\n  - "+url+"/"+stackInstrFile+"@main\nreview-notes:\n  - git\n")
	repo.write(stackNoteFile, stackNoteBody)
	writeLock(t, repo.dir, url, sha)
	base := repo.commit("base")

	notes, err := stackNotesAtBase(repo.dir, base)
	if err != nil {
		t.Fatalf("stackNotesAtBase: %v", err)
	}
	if len(notes) != 1 || len(notes[0].Includes) != 1 || notes[0].Includes[0].Body != "INCLUDED INSTRUCTION\n" {
		t.Errorf("notes = %+v, want the remote instruction included", notes)
	}
}

// A remote Stack whose review note is committed as a symbolic link to a file
// outside its checkout fails the review: the cached worktree is read through a
// guard that follows no link, so the file's bytes reach neither the dry run nor
// the reviewers.
func TestARemoteStacksSymlinkedReviewNoteFailsTheReview(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "credential")
	if err := os.WriteFile(secret, []byte("OUTSIDE THE CHECKOUT\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pub := newNotesRepo(t)
	pub.write(stackFile, gitNoteStackDef)
	pub.write(stackInstrFile, stackInstrBody)
	note := filepath.Join(pub.dir, filepath.FromSlash(stackNoteFile))
	if err := os.MkdirAll(filepath.Dir(note), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, note); err != nil {
		t.Skipf("this filesystem does not do symlinks: %v", err)
	}
	sha := pub.commit("publish")
	bare := filepath.Join(t.TempDir(), "stacks.git")
	gitIn(t, pub.dir, "clone", "--bare", "-q", ".", bare)
	url := "file://" + bare
	cache := isolatedCache(t)
	if err := sourcestore.NewFrozenProvider(cache, pinLock(url, sha)).Hydrate(); err != nil {
		t.Fatalf("hydrate: %v", err)
	}

	repo := newNotesRepo(t)
	repo.write(ConfigFileName, remoteManifest(url))
	repo.write("a.go", "package a\n")
	writeLock(t, repo.dir, url, sha)
	base := repo.commit("base")
	repo.write("a.go", "package a\n\nvar x = 1\n")
	repo.commit("change")

	if notes, err := stackNotesAtBase(repo.dir, base); err == nil {
		t.Fatalf("a symlinked review note resolved: %+v", notes)
	} else if strings.Contains(err.Error(), "OUTSIDE THE CHECKOUT") {
		t.Errorf("the error carries the link target's bytes: %v", err)
	}

	var out bytes.Buffer
	engine := &cannedEngine{review: reviewFor(true)}
	env := &Env{Stdin: strings.NewReader(""), Stdout: &out, Stderr: io.Discard, WorkDir: repo.dir}
	target := reviewTarget{base: base, head: "HEAD", context: "worktree"}
	if _, err := reviewChange(context.Background(), env, target, runFlags{dryRun: true, json: true}, clientSeam{}, engine.run); err == nil {
		t.Error("a dry run over a symlinked review note succeeded")
	}
	if strings.Contains(out.String(), "OUTSIDE THE CHECKOUT") {
		t.Errorf("the dry run printed the link target's bytes:\n%s", out.String())
	}
	if len(engine.calls) != 0 {
		t.Error("a review with a note it could not read ran its panel")
	}
}

// Two Stacks carrying a note of one name: the later-listed one's is the note.
func TestTheLaterListedStackWinsANoteNameCollision(t *testing.T) {
	isolatedCache(t)
	repo := newNotesRepo(t)
	repo.write(ConfigFileName, "stacks:\n  - ./.agentic-toolkit/catalog/stacks/first.yaml\n  - ./.agentic-toolkit/catalog/stacks/second.yaml\n")
	repo.write(".agentic-toolkit/catalog/stacks/first.yaml", "review-notes:\n  - ./first/git.md\n")
	repo.write(".agentic-toolkit/catalog/stacks/first/git.md", "FIRST\n")
	repo.write(".agentic-toolkit/catalog/stacks/second.yaml", "review-notes:\n  - ./second/git.md\n")
	repo.write(".agentic-toolkit/catalog/stacks/second/git.md", "SECOND\n")
	base := repo.commit("base")

	notes, err := stackNotesAtBase(repo.dir, base)
	if err != nil {
		t.Fatalf("stackNotesAtBase: %v", err)
	}
	if len(notes) != 1 || notes[0].Body != "SECOND\n" || notes[0].Stack.Path != ".agentic-toolkit/catalog/stacks/second.yaml" {
		t.Errorf("notes = %+v, want the second stack's", notes)
	}
}

// A symlink in a skill bundle at the base is left out of the copy the Stacks
// are read from, as it is left out of every review root, and the Stack still
// resolves.
func TestASymlinkInASkillBundleAtTheBaseIsSkipped(t *testing.T) {
	isolatedCache(t)
	repo := newNotesRepo(t)
	repo.write(ConfigFileName, "stacks:\n  - ./.agentic-toolkit/catalog/stacks/team.yaml\n")
	repo.write(".agentic-toolkit/catalog/stacks/team.yaml", "skills:\n  - foo\nreview-notes:\n  - git\n")
	repo.write(".agentic-toolkit/catalog/skills/foo/SKILL.md", "---\ndescription: Foo.\n---\nbody\n")
	repo.write(stackNoteFile, "NOTE\n")
	if err := os.Symlink("/etc/hosts", filepath.Join(repo.dir, ".agentic-toolkit/catalog/skills/foo/hosts")); err != nil {
		t.Fatal(err)
	}
	base := repo.commit("base")

	notes, err := stackNotesAtBase(repo.dir, base)
	if err != nil {
		t.Fatalf("a symlink in a skill bundle failed the review: %v", err)
	}
	if len(notes) != 1 || notes[0].Body != "NOTE\n" {
		t.Errorf("notes = %+v", notes)
	}
}

func TestABaseWithNoEntryManifestHasNoStackNotes(t *testing.T) {
	isolatedCache(t)
	repo := newNotesRepo(t)
	repo.write("a.go", "package a\n")
	base := repo.commit("base")
	// Only the branch composes a Stack, and the branch decides nothing.
	repo.write(ConfigFileName, "stacks:\n  - ./.agentic-toolkit/catalog/stacks/team.yaml\n")
	repo.write(".agentic-toolkit/catalog/stacks/team.yaml", "review-notes:\n  - git\n")
	repo.write(stackNoteFile, "BRANCH NOTE\n")
	repo.commit("compose a stack")

	notes, err := stackNotesAtBase(repo.dir, base)
	if err != nil || len(notes) != 0 {
		t.Errorf("stackNotesAtBase = %+v, %v; want nothing", notes, err)
	}
}

func TestAnUnparsableBaseManifestFailsTheReview(t *testing.T) {
	isolatedCache(t)
	repo := newNotesRepo(t)
	repo.write(ConfigFileName, "stacks: [unclosed\n")
	base := repo.commit("base")

	if _, err := stackNotesAtBase(repo.dir, base); err == nil || !strings.Contains(err.Error(), ConfigFileName) {
		t.Errorf("an unparsable manifest at the base: %v", err)
	}
}

// A note among the repo's own Definitions would be read from a tree a branch
// controls, so the review refuses it and names where notes belong.
func TestAReviewNoteAmongTheReposOwnDefinitionsFailsTheReview(t *testing.T) {
	isolatedCache(t)
	repo := newNotesRepo(t)
	repo.write(ConfigFileName, "stacks: []\n")
	repo.write(".agentic-toolkit/definitions/review-notes/git.md", "NOTE\n")
	base := repo.commit("base")

	_, err := stackNotesAtBase(repo.dir, base)
	if err == nil || !strings.Contains(err.Error(), review.NotesDir+"/") {
		t.Errorf("a note among the repo's own definitions: %v", err)
	}
}

// A remote entry left unread that could replace the include a note holds is a
// warning on stderr, and the review still proceeds: the entry is neither pinned
// nor cached, so reading it would have failed the run.
func TestAnUnreadEntryThatCouldReplaceANotesIncludeIsAWarning(t *testing.T) {
	isolatedCache(t)
	repo := newNotesRepo(t)
	repo.write(ConfigFileName, "stacks:\n  - ./.agentic-toolkit/catalog/stacks/team.yaml\n")
	repo.write(".agentic-toolkit/catalog/stacks/team.yaml",
		"instructions:\n  - git\n  - https://github.com/acme/prose.git/instructions/house.md@main\nreview-notes:\n  - git\n")
	repo.write(stackNoteFile, stackNoteBody)
	repo.write(stackInstrFile, stackInstrBody)
	base := repo.commit("base")
	repo.write("a.go", "package a\n")
	repo.commit("change")

	notes, warnings, err := stackNotesAndWarningsAtBase(repo.dir, base)
	if err != nil {
		t.Fatalf("stackNotesAndWarningsAtBase: %v", err)
	}
	if len(notes) != 1 || len(notes[0].Includes) != 1 || notes[0].Includes[0].Body != "INCLUDED INSTRUCTION\n" {
		t.Errorf("notes = %+v, want the local instruction included", notes)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "instructions[1]") {
		t.Fatalf("warnings = %q, want the unread entry named", warnings)
	}

	var stderr bytes.Buffer
	env := &Env{Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: &stderr, WorkDir: repo.dir}
	target := reviewTarget{base: base, head: "HEAD", context: "worktree"}
	if _, err := reviewChange(context.Background(), env, target, runFlags{dryRun: true}, clientSeam{}, failingEngine); err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if want := "warning: " + warnings[0] + "\n"; !strings.Contains(stderr.String(), want) {
		t.Errorf("stderr = %q, want %q", stderr.String(), want)
	}
}

// The Stack notes a local review resolves are what the panel is handed.
func TestALocalReviewHandsThePanelTheBasesStackNotes(t *testing.T) {
	isolatedCache(t)
	repo := newNotesRepo(t)
	repo.write(ConfigFileName, "stacks:\n  - ./.agentic-toolkit/catalog/stacks/team.yaml\n")
	repo.write(".agentic-toolkit/catalog/stacks/team.yaml", "review-notes:\n  - git\n")
	repo.write(stackNoteFile, "NOTE\n")
	base := repo.commit("base")
	repo.write("a.go", "package a\n")
	repo.commit("change")

	engine := &cannedEngine{review: reviewFor(true)}
	env := &Env{Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: io.Discard, WorkDir: repo.dir}
	if _, err := reviewChange(context.Background(), env, reviewTarget{base: base, head: "HEAD", context: "worktree"}, runFlags{}, clientSeam{}, engine.run); err != nil {
		t.Fatal(err)
	}
	if len(engine.calls) != 1 {
		t.Fatalf("the panel ran %d times", len(engine.calls))
	}
	got := engine.calls[0].StackNotes
	if len(got) != 1 || got[0].Name != "git" || got[0].Body != "NOTE\n" {
		t.Errorf("the panel was handed %+v", got)
	}
}

// A pull request is held to the Stacks its base composes, as the base wrote
// them, whatever its own head says about them.
func TestAPullRequestIsHeldToTheStackNotesOfItsBase(t *testing.T) {
	isolatedCache(t)
	origin := newNotesRepo(t)
	origin.write(ConfigFileName, "stacks:\n  - ./.agentic-toolkit/catalog/stacks/team.yaml\n")
	origin.write(".agentic-toolkit/catalog/stacks/team.yaml", "review-notes:\n  - git\n")
	origin.write(stackNoteFile, "BASE PR NOTE\n")
	origin.write("a.go", "package a\n")
	baseSHA := origin.commit("base")
	origin.write(stackNoteFile, "HEAD PR NOTE\n")
	origin.write("a.go", "package a\n\nvar x = 1\n")
	headSHA := origin.commit("head")
	gitIn(t, origin.dir, "update-ref", "refs/pull/7/head", headSHA)
	gitIn(t, origin.dir, "update-ref", "refs/heads/main", baseSHA)

	work := newNotesRepo(t)
	gitIn(t, work.dir, "remote", "add", "origin", origin.dir)
	gitIn(t, work.dir, "fetch", "--quiet", "origin", "main")
	gitIn(t, work.dir, "reset", "--hard", "origin/main")
	gitIn(t, work.dir, "config", "remote.origin.url", "git@github.com:acme/widgets.git")
	gitIn(t, work.dir, "config", "url."+origin.dir+".insteadOf", "git@github.com:acme/widgets.git")

	doer := stubDoer{
		"/repos/acme/widgets/installation":    `{"id": 99}`,
		"/app/installations/99/access_tokens": `{"token": "ghs_x", "expires_at": "2999-01-01T00:00:00Z"}`,
		"/repos/acme/widgets/pulls/7": fmt.Sprintf(
			`{"number": 7, "state": "open", "base": {"sha": %q, "ref": "main"}, "head": {"sha": %q, "ref": "feature/x"}}`,
			baseSHA, headSHA),
	}
	var out bytes.Buffer
	env := &Env{Stdin: strings.NewReader(""), Stdout: &out, Stderr: io.Discard, WorkDir: work.dir}
	if err := codeReviewPR(context.Background(), env, reviewTarget{pr: 7}, runFlags{dryRun: true, json: true},
		clientSeam{dir: registration(t), doer: doer}); err != nil {
		t.Fatalf("preview: %v", err)
	}
	var plan reviewPRPlanJSON
	if err := json.Unmarshal(out.Bytes(), &plan); err != nil {
		t.Fatalf("decode %q: %v", out.String(), err)
	}
	if len(plan.StackNotes) != 1 || plan.StackNotes[0].Name != "git" || plan.StackNotes[0].StackPath != ".agentic-toolkit/catalog/stacks/team.yaml" {
		t.Errorf("stack_notes = %+v", plan.StackNotes)
	}
	// The diff shows the branch's edit to the note; the notes section, which
	// is what the change is held to, must not.
	prompt := plan.Runs[0].Prompt
	section := prompt[strings.Index(prompt, "# Review notes"):strings.Index(prompt, "# The change")]
	if !strings.Contains(section, "BASE PR NOTE") || strings.Contains(section, "HEAD PR NOTE") {
		t.Errorf("the pull request's review was not held to its base's stack note:\n%s", section)
	}
}

// Resolving the base's Stack notes reads the base's tree from git and writes
// nothing to the system temporary directory, so a dry run that resolves them
// stays a preview: with that directory unwritable, the notes still resolve.
func TestResolvingTheBasesStackNotesWritesNothingToTheTemporaryDirectory(t *testing.T) {
	isolatedCache(t)
	repo := newNotesRepo(t)
	repo.write(ConfigFileName, "stacks:\n  - ./.agentic-toolkit/catalog/stacks/team.yaml\n")
	repo.write(".agentic-toolkit/catalog/stacks/team.yaml", gitNoteStackDef)
	repo.write(stackNoteFile, stackNoteBody)
	repo.write(stackInstrFile, stackInstrBody)
	base := repo.commit("base")

	tmp := t.TempDir()
	if err := os.Chmod(tmp, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(tmp, 0o700) })
	t.Setenv("TMPDIR", tmp)

	notes, err := stackNotesAtBase(repo.dir, base)
	if err != nil {
		t.Fatalf("stackNotesAtBase with an unwritable temporary directory: %v", err)
	}
	if len(notes) != 1 || len(notes[0].Includes) != 1 || notes[0].Includes[0].Body != "INCLUDED INSTRUCTION\n" {
		t.Errorf("notes = %+v", notes)
	}
	if entries, _ := os.ReadDir(tmp); len(entries) != 0 {
		t.Errorf("the temporary directory gained %d entries", len(entries))
	}
}

// A manifest at the base the review cannot read as a file fails the review
// rather than reading as no manifest.
func TestASymlinkedBaseManifestFailsTheReview(t *testing.T) {
	isolatedCache(t)
	repo := newNotesRepo(t)
	repo.write(".agentic-toolkit/real.yaml", "stacks: []\n")
	if err := os.Symlink("real.yaml", filepath.Join(repo.dir, filepath.FromSlash(ConfigFileName))); err != nil {
		t.Skipf("this filesystem does not do symlinks: %v", err)
	}
	base := repo.commit("base")

	if _, err := stackNotesAtBase(repo.dir, base); err == nil || !strings.Contains(err.Error(), ConfigFileName) {
		t.Errorf("a symlinked manifest at the base: %v", err)
	}
}

// A base that does not resolve fails the review, rather than reading as a base
// with no manifest and so with no Stack to hold the change to.
func TestAnUnresolvableBaseFailsTheReviewRatherThanReadingAsNoManifest(t *testing.T) {
	isolatedCache(t)
	repo := newNotesRepo(t)
	repo.write(ConfigFileName, "stacks: []\n")
	repo.commit("base")

	if _, err := stackNotesAtBase(repo.dir, "no-such-ref"); err == nil || !strings.Contains(err.Error(), "no-such-ref") {
		t.Errorf("an unresolvable base: %v", err)
	}
}

// A tree the base names but cannot list fails the review: the Stacks it
// composes cannot be read, so the rules they carry are unknown.
func TestABaseWhoseTreeCannotBeListedFailsTheReview(t *testing.T) {
	isolatedCache(t)
	repo := newNotesRepo(t)
	repo.write(ConfigFileName, "stacks: []\n")
	repo.write("docs/guide.md", "guide\n")
	base := repo.commit("base")
	cmd := exec.Command("git", "rev-parse", base+":docs")
	cmd.Dir = repo.dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	tree := strings.TrimSpace(string(out))
	if err := os.Remove(filepath.Join(repo.dir, ".git", "objects", tree[:2], tree[2:])); err != nil {
		t.Fatalf("remove the loose tree: %v", err)
	}

	_, err = stackNotesAtBase(repo.dir, base)
	if err == nil || !strings.Contains(err.Error(), "read the origin base for the stacks") {
		t.Errorf("a base whose tree cannot be listed: %v", err)
	}
}

// A lockfile path the base holds as something other than a file is the
// base's to repair, as an unparsable one is.
func TestALockfileAtTheBaseThatIsADirectoryFailsTheReview(t *testing.T) {
	isolatedCache(t)
	repo := newNotesRepo(t)
	repo.write(ConfigFileName, "stacks: []\n")
	repo.write(LockFileName+"/inside.yaml", "version: 1\n")
	base := repo.commit("base")

	_, err := stackNotesAtBase(repo.dir, base)
	if err == nil || !strings.Contains(err.Error(), "repaired at the base itself") || !strings.Contains(err.Error(), LockFileName) {
		t.Errorf("a lockfile at the base that is a directory: %v", err)
	}
}

// With no lockfile at the base, the machine's is read, and one that does not
// parse fails the review naming it rather than reading as no pins.
func TestAnUnparsableMachineLockfileFailsTheReview(t *testing.T) {
	isolatedCache(t)
	repo := newNotesRepo(t)
	repo.write(".gitignore", "/"+LockFileName+"\n")
	repo.write(ConfigFileName, "stacks: []\n")
	repo.write(LockFileName, "version: [unclosed\n")
	base := repo.commit("base")

	_, err := stackNotesAtBase(repo.dir, base)
	if err == nil || !strings.Contains(err.Error(), filepath.Join(repo.dir, filepath.FromSlash(LockFileName))) {
		t.Errorf("an unparsable machine lockfile: %v", err)
	}
}

func TestAMachineLockfileLinkedOutOfTheRepositoryIsNotRead(t *testing.T) {
	repo := t.TempDir()
	outside := filepath.Join(t.TempDir(), "lock.yaml")
	if err := os.WriteFile(outside, []byte("version: 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(repo, filepath.FromSlash(LockFileName))
	if err := os.MkdirAll(filepath.Dir(link), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	if lock, err := machineLockfile(repo); !errors.Is(err, fsops.ErrOutsideProject) {
		t.Errorf("machineLockfile = %v, %v; want ErrOutsideProject", lock, err)
	}
}

// The source cache is located before anything is resolved, so a machine with
// no home and no XDG cache directory fails the review saying so.
func TestAReviewWithNowhereToFindTheSourceCacheFails(t *testing.T) {
	repo := newNotesRepo(t)
	repo.write(ConfigFileName, "stacks: []\n")
	base := repo.commit("base")
	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("HOME", "")

	if _, err := stackNotesAtBase(repo.dir, base); err == nil || !strings.Contains(err.Error(), "cache") {
		t.Errorf("a review with no home for the source cache: %v", err)
	}
}

// Git that cannot be run is a failure to look, not an answer that the path is
// absent.
func TestLookingForAPathAtTheBaseWithoutGitIsAnError(t *testing.T) {
	repo := newNotesRepo(t)
	repo.write(ConfigFileName, "stacks: []\n")
	base := repo.commit("base")
	t.Setenv("PATH", t.TempDir())

	present, err := pathAtBase(repo.dir, base, "rules base", ConfigFileName)
	if err == nil || present || !strings.Contains(err.Error(), "look for "+ConfigFileName+" at the rules base") {
		t.Errorf("pathAtBase without git = %v, %v; want an error naming the path and the base", present, err)
	}
}

// Only review notes are taken from a plan, whatever else it carries.
func TestPlanNotesTakesOnlyTheReviewNotesOfAPlan(t *testing.T) {
	plan := &resolver.Plan{Definitions: []resolver.PlannedDefinition{
		{Category: definitions.CategoryInstruction, Name: "git", Definition: &definitions.Instruction{Body: "INSTRUCTION\n"}},
		{Category: definitions.CategoryReviewNote, Name: "odd", Definition: &definitions.Rule{Body: "NOT A NOTE\n"}},
		{Category: definitions.CategoryReviewNote, Name: "git", Definition: &definitions.ReviewNote{
			Body:     "NOTE\n",
			Includes: []definitions.ReviewNoteInclude{{Ref: "instructions/git", Body: "INSTRUCTION\n"}},
		}},
	}}

	notes := planNotes(plan)
	if len(notes) != 1 || notes[0].Name != "git" || notes[0].Body != "NOTE\n" {
		t.Fatalf("planNotes = %+v, want the one review note", notes)
	}
	if len(notes[0].Includes) != 1 || notes[0].Includes[0].Path != "instructions/git" {
		t.Errorf("the note's includes = %+v", notes[0].Includes)
	}
}

// A pull request whose base composes Stacks that cannot be resolved is not
// reviewed against none of them.
func TestAPullRequestWhoseBaseManifestDoesNotParseFailsItsReview(t *testing.T) {
	isolatedCache(t)
	origin := newNotesRepo(t)
	origin.write(ConfigFileName, "stacks: [unclosed\n")
	origin.write("a.go", "package a\n")
	baseSHA := origin.commit("base")
	origin.write("a.go", "package a\n\nvar x = 1\n")
	headSHA := origin.commit("head")
	gitIn(t, origin.dir, "update-ref", "refs/pull/7/head", headSHA)
	gitIn(t, origin.dir, "update-ref", "refs/heads/main", baseSHA)

	work := newNotesRepo(t)
	gitIn(t, work.dir, "remote", "add", "origin", origin.dir)
	gitIn(t, work.dir, "fetch", "--quiet", "origin", "main")
	gitIn(t, work.dir, "reset", "--hard", "origin/main")
	gitIn(t, work.dir, "config", "remote.origin.url", "git@github.com:acme/widgets.git")
	gitIn(t, work.dir, "config", "url."+origin.dir+".insteadOf", "git@github.com:acme/widgets.git")

	doer := stubDoer{
		"/repos/acme/widgets/installation":    `{"id": 99}`,
		"/app/installations/99/access_tokens": `{"token": "ghs_x", "expires_at": "2999-01-01T00:00:00Z"}`,
		"/repos/acme/widgets/pulls/7": fmt.Sprintf(
			`{"number": 7, "state": "open", "base": {"sha": %q, "ref": "main"}, "head": {"sha": %q, "ref": "feature/x"}}`,
			baseSHA, headSHA),
	}
	env := &Env{Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: io.Discard, WorkDir: work.dir}
	err := codeReviewPR(context.Background(), env, reviewTarget{pr: 7}, runFlags{dryRun: true, json: true},
		clientSeam{dir: registration(t), doer: doer})
	if err == nil || !strings.Contains(err.Error(), "entry manifest") {
		t.Errorf("a pull request whose base manifest does not parse: %v", err)
	}
}
