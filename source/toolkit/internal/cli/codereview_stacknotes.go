package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"path/filepath"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewrun"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

// stackNotesAtBase resolves the Review notes carried by the Stacks the Entry
// manifest names at base, the origin base of the review, for the review of a
// change in the repository whose top-level directory is repo.
//
// Everything is read from base, never from the branch: the manifest, every
// local Stack it reaches and the lockfile are read through reviewrun.NewBaseFS,
// a view of base's tree that reads each blob from git as it is opened, so a
// branch that edits the manifest, a local Stack or the committed lockfile
// changes neither which Stacks apply, nor which commit of a remote Stack is
// read, nor what their notes say. Nothing is written to disk, so a dry run
// stays a preview: the view holds what a review root of base would hold and
// reads only the files the resolution opens.
//
// Only the notes, the Stacks carrying them and the instructions and rules the
// notes include are resolved, so a Definition a Stack lists for a render alone
// is never read. A remote source one of them lives in is read at the pin the
// lockfile at base holds — this machine's lockfile only when base commits none
// — from this machine's source cache and nothing else: the provider cannot
// fetch, so a review makes no network call and resolves no ref live. Any
// failure fails the review, naming the remedy that reaches the lockfile the
// review reads: a pin missing from base's lockfile is added at base, and a base
// pin the cache lacks is cached from a checkout of base, since syncing the
// branch pins and caches the branch's sources, not base's. Only with the
// machine's lockfile does `agtk sync` on the branch supply what is missing. A
// review that dropped a Stack's notes would hold the change to fewer rules
// without saying so.
//
// A base with no Entry manifest composes no Stack, so it has no Stack notes and
// its tree is not listed.
func stackNotesAtBase(repo, base string) ([]reviewrun.StackNote, error) {
	notes, _, err := stackNotesAndWarningsAtBase(repo, base)
	return notes, err
}

// stackNotesAndWarningsAtBase is stackNotesAtBase with the warnings of the
// resolution beside the notes: one per remote entry left unread that could
// replace an include a note holds (resolver.DiagUnreadInclude), which a review
// prints before it runs. Every other diagnostic of the resolution concerns a
// render, not the notes, and is not returned.
func stackNotesAndWarningsAtBase(repo, base string) ([]reviewrun.StackNote, []string, error) {
	return stackNotesAndWarningsAt(repo, base, reviewrun.RulesAt(""))
}

// stackNotesAndWarningsAt is stackNotesAndWarningsAtBase with what a message
// calls base, as reviewrun.RulesAt names it.
func stackNotesAndWarningsAt(repo, base, at string) ([]reviewrun.StackNote, []string, error) {
	present, err := entryManifestAt(repo, base, at)
	if err != nil || !present {
		return nil, nil, err
	}

	baseFS, err := reviewrun.NewNamedBaseFS(repo, base, at)
	if err != nil {
		return nil, nil, fmt.Errorf("read the %s for the stacks %s names: %w", at, ConfigFileName, err)
	}

	// A manifest the view withholds — a symlink at the base, say — fails the
	// review rather than reading as no manifest: entryManifestAt found one.
	raw, err := fs.ReadFile(baseFS, ConfigFileName)
	if err != nil {
		return nil, nil, fmt.Errorf("read %s at the %s: %w", ConfigFileName, at, err)
	}
	manifest, err := stack.ParseEntryManifestBytes(ConfigFileName, raw)
	if err != nil {
		return nil, nil, fmt.Errorf("the %s's entry manifest: %w", at, err)
	}

	lock, fromBase, err := lockfileAtBase(repo, base, at, baseFS)
	if err != nil {
		return nil, nil, err
	}
	cache, err := sourcestore.DefaultCache()
	if err != nil {
		return nil, nil, err
	}
	plan, err := resolver.ResolveReviewNotes(manifest, baseFS, sourcestore.NewCacheOnlyProvider(cache, lock))
	if err != nil {
		err = fmt.Errorf("resolve the stacks %s names at the %s, for their review notes: %w", ConfigFileName, at, err)
		if fromBase {
			err = baseLockfileRemedy(err, at)
		}
		return nil, nil, err
	}
	var warnings []string
	for _, d := range plan.Diagnostics {
		if d.Kind == resolver.DiagUnreadInclude {
			warnings = append(warnings, d.Message)
		}
	}
	return planNotes(plan), warnings, nil
}

// lockfileRepair is what a message calls the commit a lockfile committed at the
// commit named at is repaired at, and the branch it lands on there.
func lockfileRepair(at string) (commit, branch string) {
	if at == reviewrun.RulesAt("") {
		return "base", "base branch"
	}
	return at, "branch the " + at + " is taken from"
}

// baseLockfileRemedy names, ahead of err, where a source the origin base's
// committed lockfile cannot supply is repaired. The provider's own advice is to
// run `agtk sync`, which on the branch pins and caches the branch's sources:
// the review reads neither the branch's lockfile nor its pins, so that advice
// alone leaves the review failing.
func baseLockfileRemedy(err error, at string) error {
	commit, branch := lockfileRepair(at)
	if errors.Is(err, sourcestore.ErrPinNotFound) || errors.Is(err, lockfile.ErrSeveralRefs) {
		err = fmt.Errorf("the %s committed at the %s lacks a pin a remote stack needs, or the mark that says which pin answers it, and that has to be added at the %s itself, for example by landing a re-locked %s on the %s; `agtk sync` or `agtk lock` on this branch cannot add it, because the review never reads the branch's lockfile: %w", LockFileName, at, commit, LockFileName, branch, err)
	}
	if errors.Is(err, sourcestore.ErrSourceNotCached) {
		err = fmt.Errorf("the pinned commit is the %s's and this machine's source cache lacks it; cache it by running `agtk fetch` (or `agtk sync`) on a checkout of the %s, since syncing this branch caches the branch's pins instead: %w", at, at, err)
	}
	return err
}

// printStackNoteWarnings writes each warning stackNotesAndWarningsAtBase
// returned to stderr, so a review that may hold a change to an include a render
// would replace says so before it runs.
func printStackNoteWarnings(env *Env, warnings []string) {
	for _, w := range warnings {
		fmt.Fprintf(env.Stderr, "warning: %s\n", w)
	}
}

// planNotes takes the Review notes out of a resolved plan.
//
// The plan holds one winner per name, so of two Stacks that carry a note of
// one name the later-listed one's is the note, as for every other Definition.
func planNotes(plan *resolver.Plan) []reviewrun.StackNote {
	var notes []reviewrun.StackNote
	for _, d := range plan.Definitions {
		if d.Category != definitions.CategoryReviewNote {
			continue
		}
		n, ok := d.Definition.(*definitions.ReviewNote)
		if !ok {
			continue
		}
		note := reviewrun.StackNote{
			Name:  d.Name,
			Paths: n.Paths,
			Body:  n.Body,
			Stack: reviewrun.NoteStack{URL: n.StackURL, Path: n.StackPath, SHA: n.StackSHA},
		}
		for _, inc := range n.Includes {
			note.Includes = append(note.Includes, reviewrun.NoteInclude{Path: inc.Ref, Body: inc.Body})
		}
		notes = append(notes, note)
	}
	return notes
}

// entryManifestAt reports whether base's tree holds the Entry manifest.
//
// `git cat-file -e` answers a missing path and an unreadable ref with the same
// status, so base is resolved first: an unresolvable base read as "no
// manifest" would review a change against none of its Stacks' rules without
// saying so.
func entryManifestAt(repo, base, at string) (bool, error) {
	if _, err := commitOf(repo, base); err != nil {
		return false, err
	}
	return pathAtBase(repo, base, at, ConfigFileName)
}

// pathAtBase reports whether base's tree holds name, whatever kind of entry it
// is. base must already be known to resolve.
func pathAtBase(repo, base, at, name string) (bool, error) {
	cmd := exec.Command("git", "cat-file", "-e", base+":"+name) // #nosec G204 -- fixed argv; callers resolve base with commitOf, which refuses a base that could be read as an option
	cmd.Dir = repo
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return false, nil
		}
		return false, fmt.Errorf("look for %s at the %s: %w", name, at, err)
	}
	return true, nil
}

// lockfileAtBase is the lockfile whose pins the review reads remote Stacks
// at: the one base commits, read through baseFS, so a branch that edits the
// committed lockfile cannot choose which commit of a remote Stack its own
// review's notes come from.
//
// fromBase reports whether the lockfile is base's: only a base that commits no
// lockfile falls back to this machine's, through machineLockfile. A lockfile
// base commits that the view withholds — a symlink, say — or that does not
// parse or has an unsupported version fails the review rather than falling
// back, since the fallback is a file the branch's checkout controls. Its repair
// lands at base: the review of a branch that repairs it still reads base's.
func lockfileAtBase(repo, base, at string, baseFS fs.FS) (lock *lockfile.Lockfile, fromBase bool, err error) {
	raw, err := fs.ReadFile(baseFS, LockFileName)
	if err == nil {
		lock, err = lockfile.ParseBytes(LockFileName, raw)
		if err != nil {
			return nil, false, unusableBaseLockfile(err, at)
		}
		return lock, true, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, false, unusableBaseLockfile(fmt.Errorf("read %s at the %s: %w", LockFileName, at, err), at)
	}
	present, perr := pathAtBase(repo, base, at, LockFileName)
	if perr != nil {
		return nil, false, perr
	}
	if present {
		return nil, false, unusableBaseLockfile(fmt.Errorf("read %s at the %s: %w", LockFileName, at, err), at)
	}
	lock, err = machineLockfile(repo)
	return lock, false, err
}

// unusableBaseLockfile says, ahead of err, that the lockfile the commit named
// at commits cannot be read and where it is repaired.
func unusableBaseLockfile(err error, at string) error {
	commit, branch := lockfileRepair(at)
	return fmt.Errorf("the %s committed at the %s is unusable and has to be repaired at the %s itself, for example by landing a re-locked %s on the %s; `agtk sync` or `agtk lock` on this branch cannot fix it, because the review never reads the branch's lockfile: %w", LockFileName, at, commit, LockFileName, branch, err)
}

// machineLockfile reads the lockfile in repo's working tree: the one this
// machine last synced. It is read only for a base that commits no lockfile,
// so a repository that keeps its lockfile out of git still resolves its
// remote Stacks.
//
// A missing lockfile is an empty one. A repo whose Stacks are all local pins
// nothing and needs none, and a repo with a remote Stack is told by the
// provider which pin it lacks and to run `agtk sync`, which writes this very
// file.
func machineLockfile(repo string) (*lockfile.Lockfile, error) {
	path := filepath.Join(repo, filepath.FromSlash(LockFileName))
	if err := checkProjectFile(repo, path); err != nil {
		return nil, err
	}
	lock, err := lockfile.ParseFile(path)
	switch {
	case err == nil:
		return lock, nil
	case errors.Is(err, fs.ErrNotExist):
		return &lockfile.Lockfile{Version: lockfile.Version}, nil
	}
	return nil, fmt.Errorf("read %s: %w", path, err)
}
