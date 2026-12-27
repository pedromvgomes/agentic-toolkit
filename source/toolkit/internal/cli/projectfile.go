package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/pedromvgomes/agentic-toolkit/internal/adapters/fsops"
)

// checkProjectFile refuses path when its links lead outside project or into a
// .git directory: a repository can commit a link, and following one reads or
// overwrites a file no branch can commit.
func checkProjectFile(project, path string) error {
	if (fsops.Ops{}).Preflight(fsops.Paths{Project: project, Followed: []string{path}}) != nil {
		return fmt.Errorf("%s %w; remove the symbolic link on that path", path, fsops.ErrOutsideProject)
	}
	return nil
}

// checkProjectPaths refuses an invocation whose entry manifest or lockfile is
// a link that leads out of the project. Env runs it for every command that
// takes the manifest flags, so none of them reads or writes either file first.
func checkProjectPaths(env *Env) error {
	apply, project := env.WorkDir, projectRoot(env)
	if env.SourceDir == "" {
		apply = project
	}
	return errors.Join(
		checkProjectFile(project, configFilePath(env)),
		checkProjectFile(apply, lockfilePath(env)),
	)
}

// projectRoot returns the directory the entry manifest has to stay inside. A
// --config path below the working directory is held to the working directory:
// its own directory may be a committed link, and would vouch for itself.
func projectRoot(env *Env) string {
	if env.SourceDir != "" || env.ConfigPath == "" {
		return stackDir(env)
	}
	work, err := filepath.Abs(env.WorkDir)
	if err != nil {
		return stackDir(env)
	}
	if rel, err := filepath.Rel(work, env.ConfigPath); err != nil || !filepath.IsLocal(rel) {
		return stackDir(env)
	}
	return work
}

// writeProjectFile writes a committed file, creating its directory first. The
// caller has checked path with checkProjectFile.
func writeProjectFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { // #nosec G301 -- 0755: a directory of the user's repo
		return fmt.Errorf("mkdir %s: %w", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil { // #nosec G306 -- 0644: a file in the user's repo, meant to be committed
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
