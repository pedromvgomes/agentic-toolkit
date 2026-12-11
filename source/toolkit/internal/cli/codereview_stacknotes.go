package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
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
// Everything is read from base, never from the branch: the manifest and every
// local Stack it reaches are read from a copy of base's tree written by
// reviewrun.BuildRoot, so a branch that edits the manifest or a local Stack
// changes neither which Stacks apply nor what their notes say. The copy is
// written from the top-level directory because BuildRoot lists the tree
// relative to the directory it runs in.
//
// Only the notes, the Stacks carrying them and the instructions and rules the
// notes include are resolved, so a Definition a Stack lists for a render alone
// is never read. A remote source one of them lives in is read from this
// machine's lockfile and source cache and nothing else: the provider cannot
// fetch, so a review makes no network call and resolves no ref live. Any
// failure fails the review, naming `agtk sync` where the lockfile or the cache
// is what lacks the source. A review that
// dropped a Stack's notes would hold the change to fewer rules without saying
// so.
//
// A base with no Entry manifest composes no Stack, so it has no Stack notes and
// nothing is written.
func stackNotesAtBase(repo, base string) ([]reviewrun.StackNote, error) {
	present, err := entryManifestAt(repo, base)
	if err != nil || !present {
		return nil, err
	}

	root, err := reviewrun.BuildRoot(repo, base)
	if err != nil {
		return nil, fmt.Errorf("write the origin base to read the stacks %s names: %w", ConfigFileName, err)
	}
	// Removed on every path, a dry run's included: the copy is a whole tree
	// written into the system temporary directory, and only the notes read
	// from it outlive this call.
	defer func() { _ = root.Close() }()

	raw, err := os.ReadFile(filepath.Join(root.Code, filepath.FromSlash(ConfigFileName))) // #nosec G304 -- a fixed path under the review root this call wrote
	if err != nil {
		return nil, fmt.Errorf("read %s at the origin base: %w", ConfigFileName, err)
	}
	manifest, err := stack.ParseEntryManifestBytes(ConfigFileName, raw)
	if err != nil {
		return nil, fmt.Errorf("the origin base's entry manifest: %w", err)
	}

	lock, err := machineLockfile(repo)
	if err != nil {
		return nil, err
	}
	cache, err := sourcestore.DefaultCache()
	if err != nil {
		return nil, err
	}
	plan, err := resolver.ResolveReviewNotes(manifest, os.DirFS(root.Code), sourcestore.NewCacheOnlyProvider(cache, lock))
	if err != nil {
		return nil, fmt.Errorf("resolve the stacks %s names at the origin base, for their review notes: %w", ConfigFileName, err)
	}
	return planNotes(plan), nil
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
func entryManifestAt(repo, base string) (bool, error) {
	if _, err := commitOf(repo, base); err != nil {
		return false, err
	}
	cmd := exec.Command("git", "cat-file", "-e", base+":"+ConfigFileName) // #nosec G204 -- fixed argv; commitOf refuses a base that could be read as an option
	cmd.Dir = repo
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return false, nil
		}
		return false, fmt.Errorf("look for %s at the origin base: %w", ConfigFileName, err)
	}
	return true, nil
}

// machineLockfile reads the lockfile in repo's working tree: the one this
// machine last synced, whether or not the repository commits it.
//
// A missing lockfile is an empty one. A repo whose Stacks are all local pins
// nothing and needs none, and a repo with a remote Stack is told by the
// provider which pin it lacks and to run `agtk sync`.
func machineLockfile(repo string) (*lockfile.Lockfile, error) {
	path := filepath.Join(repo, filepath.FromSlash(LockFileName))
	lock, err := lockfile.ParseFile(path)
	switch {
	case err == nil:
		return lock, nil
	case errors.Is(err, fs.ErrNotExist):
		return &lockfile.Lockfile{Version: lockfile.Version}, nil
	}
	return nil, fmt.Errorf("read %s: %w", path, err)
}
