package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

// legacyLayoutGitTimeout bounds the `git ls-files` that decides whether a
// file at a legacy path is tracked. Past it the file is treated as untracked,
// which only changes the command the refusal suggests.
const legacyLayoutGitTimeout = 5 * time.Second

// refuseLegacyLayout returns a *stack.ParseError of kind ErrLegacyLayout when
// workDir holds the entry manifest or its lockfile at the repository root
// (LegacyConfigFileName, LegacyLockFileName), and nil otherwise.
//
// Only the default invocation checks: --config names its manifest itself,
// even one called .agentic-toolkit.yaml, and --source reads a tree the
// command does not own. The refusal is one line, naming the commands that
// move each file into the Toolkit namespace — `git mv` for a tracked file,
// `mv` for an untracked one — or remove it when its replacement is already
// there, so that a working tree holding both layouts is refused too rather
// than read from whichever one agtk looks at.
func refuseLegacyLayout(workDir string) error {
	moves, found := legacyLayoutMoves(workDir)
	if found == "" {
		return nil
	}
	return &stack.ParseError{
		Path: found,
		Kind: stack.ErrLegacyLayout,
		Message: fmt.Sprintf(
			"agtk reads the entry manifest from %s and its lockfile from %s, not from the repository root; from %s, run `%s`",
			ConfigFileName, LockFileName, workDir, strings.Join(moves, " && ")),
	}
}

// legacyLayoutMoves returns the commands that bring workDir to the Toolkit
// namespace layout, and the path of the first legacy file found ("" when
// there is none).
func legacyLayoutMoves(workDir string) (moves []string, found string) {
	pairs := []struct{ legacy, current string }{
		{LegacyConfigFileName, ConfigFileName},
		{LegacyLockFileName, LockFileName},
	}
	mkdir := false
	for _, p := range pairs {
		legacy := filepath.Join(workDir, p.legacy)
		if !exists(legacy) {
			continue
		}
		if found == "" {
			found = legacy
		}
		tracked := gitTracks(workDir, p.legacy)
		if exists(filepath.Join(workDir, filepath.FromSlash(p.current))) {
			// Both layouts: the namespace copy is the one agtk reads, so the
			// root copy is the one to remove once its content is merged.
			if tracked {
				moves = append(moves, "git rm "+p.legacy)
			} else {
				moves = append(moves, "rm "+p.legacy)
			}
			continue
		}
		mkdir = true
		if tracked {
			moves = append(moves, "git mv "+p.legacy+" "+p.current)
		} else {
			moves = append(moves, "mv "+p.legacy+" "+p.current)
		}
	}
	if mkdir {
		moves = append([]string{"mkdir -p " + NamespaceDir}, moves...)
	}
	return moves, found
}

// exists reports whether p names anything on disk. A path that cannot be
// stat'ed for a reason other than its absence counts as present, so a
// permission problem is reported rather than read as an unmanaged repo.
func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil || !errors.Is(err, fs.ErrNotExist)
}

// gitTracks reports whether git tracks name in the work tree at dir. Not a
// work tree, no git, or any other failure reads as untracked.
func gitTracks(dir, name string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), legacyLayoutGitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "ls-files", "--error-unmatch", "--", name) // #nosec G204 -- fixed argv; name is one of two constants
	cmd.Dir = dir
	return cmd.Run() == nil
}
