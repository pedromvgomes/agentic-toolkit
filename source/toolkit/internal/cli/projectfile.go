package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/pedromvgomes/agentic-toolkit/internal/adapters/fsops"
)

// checkProjectFile refuses path when its links lead outside project or into a
// .git directory: a repository can commit a link, and writing through one
// overwrites or creates a file no branch can commit.
func checkProjectFile(project, path string) error {
	if (fsops.Ops{}).Preflight(fsops.Paths{Project: project, Followed: []string{path}}) != nil {
		return fmt.Errorf("%s %w; remove the symbolic link on that path", path, fsops.ErrOutsideProject)
	}
	return nil
}

// writeProjectFile writes a committed file of project, creating its directory
// first, once checkProjectFile accepts path.
func writeProjectFile(project, path string, data []byte) error {
	if err := checkProjectFile(project, path); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { // #nosec G301 -- 0755: a directory of the user's repo
		return fmt.Errorf("mkdir %s: %w", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil { // #nosec G306 -- 0644: a file in the user's repo, meant to be committed
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
