//go:build unix

package usagestate

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

const (
	// stateDirName is the agtk-owned directory under the XDG state root.
	stateDirName = "agentic-toolkit"

	// usageDirName holds the Collector's state inside stateDirName.
	usageDirName = "usage"

	dirMode  os.FileMode = 0o700
	fileMode os.FileMode = 0o600

	// sharedWriteBits are the mode bits that let an account other than the
	// owner create, rename or replace entries in a directory.
	sharedWriteBits os.FileMode = 0o022
)

// Dir returns the directory holding the Collector's state:
// ${XDG_STATE_HOME:-~/.local/state}/agentic-toolkit/usage. It does not create it.
func Dir() (string, error) {
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("usagestate: locate home: %w", err)
		}
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, stateDirName, usageDirName), nil
}

// ensureDir creates dir and any missing parents, owner-only. The state is
// agtk's own and nothing else needs to read it. dir itself, created or found,
// must be a directory rather than a symlink to one, owned by the current user
// and writable by no one else: an account that can write to it can plant a
// symlink in place of a log or a batch and redirect what agtk writes there.
func ensureDir(dir string) error {
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return fmt.Errorf("usagestate: mkdir %s: %w", dir, err)
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("usagestate: stat %s: %w", dir, err)
	}
	return checkDir(dir, fi)
}

// checkDir is ensureDir's check of a directory that already exists: fi, dir's
// own Lstat, must be a directory owned by the current user and writable by no
// one else.
func checkDir(dir string, fi os.FileInfo) error {
	if !fi.IsDir() {
		return fmt.Errorf("usagestate: %s is not a directory", dir)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("usagestate: %s: cannot read the directory's owner", dir)
	}
	if uid := os.Getuid(); int64(st.Uid) != int64(uid) {
		return fmt.Errorf("usagestate: %s is owned by uid %d, not the current user (uid %d)", dir, st.Uid, uid)
	}
	if perm := fi.Mode().Perm(); perm&sharedWriteBits != 0 {
		return fmt.Errorf("usagestate: %s has mode %#o, writable by accounts other than its owner; remove group and other write permission (chmod go-w)", dir, perm)
	}
	return nil
}
