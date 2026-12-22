package usagetoken

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

// EnvVar is the environment variable holding an ingest token. When set and
// non-empty it wins over the token file, which is how a cloud environment
// without a writable state directory supplies one.
const EnvVar = "AGTK_USAGE_TOKEN"

// Withhold removes AGTK_USAGE_TOKEN from this process's environment, so the
// model CLIs agtk spawns and the git the collector runs do not inherit it. It
// protects the environment variable only: the token file under
// usagestate.Dir() is a 0600 file the user's own account can read, and a model
// run with file-read access can open it. A command that hands work to a model calls Withhold before the first
// spawn and never pushes usage itself. The collector calls it once it has
// resolved the token.
func Withhold() {
	_ = os.Unsetenv(EnvVar)
}

// DenyTools returns the deny-list entries that keep a model run's file tools
// out of the usage state directory, which holds the token file. Withhold
// covers the environment variable only; these cover the file. The paths are
// absolute in the CLI's `//` spelling, so they hold whatever the run's working
// directory is. A provider that cannot deny individual tools, such as codex,
// cannot apply them: it is confined only by its sandbox mode, which blocks
// writes and allows reads anywhere, so the token file is readable to such a
// run. Reading it takes a model run steered by the text it reviews, and the
// Ingest token is write-only and revocable.
func DenyTools() ([]string, error) {
	dir, err := usagestate.Dir()
	if err != nil {
		return nil, err
	}
	pattern := "/" + filepath.ToSlash(dir) + "/**"
	return []string{"Read(" + pattern + ")", "Grep(" + pattern + ")", "Glob(" + pattern + ")"}, nil
}

// fileName is the token file's name inside usagestate.Dir().
const fileName = "token"

const (
	dirMode  os.FileMode = 0o700
	fileMode os.FileMode = 0o600

	// sharedWriteBits are the mode bits that let an account other than the
	// owner create, rename or replace entries in a directory.
	sharedWriteBits os.FileMode = 0o022
)

// maxFileSize bounds how much of the token file is read. A v1 token is a few
// hundred bytes; a file far larger is not one.
const maxFileSize = 64 << 10

// Source says where Resolve found the token.
type Source string

const (
	// SourceEnv is the AGTK_USAGE_TOKEN environment variable.
	SourceEnv Source = "env"
	// SourceFile is the token file in the usage state directory.
	SourceFile Source = "file"
)

var (
	// ErrNoToken is returned by Resolve when neither AGTK_USAGE_TOKEN nor the
	// token file holds a token.
	ErrNoToken = errors.New("usagetoken: no ingest token: AGTK_USAGE_TOKEN is unset and no token file exists")

	// ErrInsecureFile is returned by Resolve for a token file another user
	// could read or write, or one that is not a regular file. The token is a
	// credential, so a file wider than 0600 is refused rather than read.
	ErrInsecureFile = errors.New("usagetoken: the token file is not a regular file of mode 0600 or narrower")
)

// File returns the token file's path: usagestate.Dir()/token. It does not
// say whether the file exists.
func File() (string, error) {
	dir, err := usagestate.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, fileName), nil
}

// Resolve returns the ingest token and where it came from. AGTK_USAGE_TOKEN
// is read first, and when it is unset or empty the token file is. Whitespace
// around either is trimmed. A token that fails Parse is refused with the
// *ParseError wrapped, never with its text, and a file wider than 0600 is
// refused with ErrInsecureFile before it is read. A token whose endpoint is
// plain http to a host other than loopback fails Parse, so it is refused
// from either source.
func Resolve() (Token, Source, error) {
	if s := strings.TrimSpace(os.Getenv(EnvVar)); s != "" {
		tok, err := Parse(s)
		if err != nil {
			return Token{}, SourceEnv, fmt.Errorf("usagetoken: %s: %w", EnvVar, err)
		}
		return tok, SourceEnv, nil
	}
	path, err := File()
	if err != nil {
		return Token{}, SourceFile, err
	}
	raw, err := readFile(path)
	if err != nil {
		return Token{}, SourceFile, err
	}
	tok, err := Parse(strings.TrimSpace(string(raw)))
	if err != nil {
		return Token{}, SourceFile, fmt.Errorf("usagetoken: %s: %w", path, err)
	}
	return tok, SourceFile, nil
}

// readFile reads the token file after checking, on the open descriptor, that
// it is a regular file no wider than 0600, so the file checked is the file
// read. The file is opened relative to its directory, so a symlink cannot lead
// the open out of it, and without blocking, so a FIFO at the path is refused
// rather than waited on.
func readFile(path string) ([]byte, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNoToken
	}
	if err != nil {
		return nil, fmt.Errorf("usagetoken: read %s: %w", path, err)
	}
	defer func() { _ = root.Close() }()
	f, err := root.OpenFile(filepath.Base(path), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNoToken
	}
	if err != nil {
		return nil, fmt.Errorf("usagetoken: read %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("usagetoken: read %s: %w", path, err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&^fileMode != 0 {
		return nil, fmt.Errorf("%w: %s is %s", ErrInsecureFile, path, info.Mode())
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxFileSize))
	if err != nil {
		return nil, fmt.Errorf("usagetoken: read %s: %w", path, err)
	}
	return raw, nil
}

// Save writes t to the token file, creating the state directory at 0700 when
// absent, and returns the file's path. The state directory must pass
// checkStateDir, as it must for Remove, and is opened after the check and
// compared with the directory checked, so a state directory swapped for a
// symlink between the check and the open is refused rather than written
// through. The file is written at 0600 relative to the opened directory,
// through a temporary file renamed over it, so a reader sees the old token or
// the new one, never part of either. The zero Token is refused, and so is a
// token longer than readFile reads back, before anything is written: saving it
// would replace the stored token with one Resolve reads truncated.
func Save(t Token) (string, error) {
	if t.IsZero() {
		return "", errors.New("usagetoken: save: no token")
	}
	if len(t.String())+1 > maxFileSize {
		return "", fmt.Errorf("usagetoken: save: the token is %d bytes, more than the %d a token file holds", len(t.String()), maxFileSize-1)
	}
	path, err := File()
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return "", fmt.Errorf("usagetoken: save: %w", err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", fmt.Errorf("usagetoken: save %s: %w", path, err)
	}
	if err := checkStateDir("save", path, dir, info); err != nil {
		return "", err
	}
	beforeOpenStateDir(dir)
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", fmt.Errorf("usagetoken: save %s: %w", path, err)
	}
	defer func() { _ = root.Close() }()
	opened, err := root.Stat(".")
	if err != nil {
		return "", fmt.Errorf("usagetoken: save %s: %w", path, err)
	}
	if !os.SameFile(info, opened) {
		return "", fmt.Errorf("usagetoken: save %s: the state directory %s changed while it was opened", path, dir)
	}
	if err := writeFileAtomic(root, path, []byte(t.String()+"\n")); err != nil {
		return "", err
	}
	return path, nil
}

// CheckDestination reports whether Save could store a token in the state
// directory as it is now. It creates the state directory at 0700 when absent,
// as Save does, so a state root that cannot be written fails here rather than
// in Save. The state directory must pass checkStateDir and is opened and
// compared with the directory checked, as in Save, and the token path must be
// absent or something other than a directory: Save's rename cannot replace a
// directory. A login calls it before it obtains a token, so a destination Save
// refuses fails the login before a token exists that nothing could store.
func CheckDestination() error {
	path, err := File()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return fmt.Errorf("usagetoken: save: %w", err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("usagetoken: save %s: %w", path, err)
	}
	if err := checkStateDir("save", path, dir, info); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("usagetoken: save %s: %w", path, err)
	}
	defer func() { _ = root.Close() }()
	opened, err := root.Stat(".")
	if err != nil {
		return fmt.Errorf("usagetoken: save %s: %w", path, err)
	}
	if !os.SameFile(info, opened) {
		return fmt.Errorf("usagetoken: save %s: the state directory %s changed while it was opened", path, dir)
	}
	entry, err := root.Lstat(fileName)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("usagetoken: save %s: %w", path, err)
	}
	if entry.IsDir() {
		return fmt.Errorf("usagetoken: save %s: it is a directory", path)
	}
	return nil
}

// checkStateDir refuses a state directory that is a symlink, not a directory,
// owned by another user or writable by accounts other than its owner, so Save
// and Remove act on the same layout: a token Save stores is one Remove can
// delete. An account that can write to the directory can replace the token
// file or plant a symlink in it. info is the directory's Lstat.
func checkStateDir(op, path, dir string, info fs.FileInfo) error {
	if info.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("usagetoken: %s %s: the state directory %s is a symlink, not a directory", op, path, dir)
	}
	if !info.IsDir() {
		return fmt.Errorf("usagetoken: %s %s: the state directory %s is not a directory", op, path, dir)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("usagetoken: %s %s: cannot read the owner of the state directory %s", op, path, dir)
	}
	if uid := os.Getuid(); int64(st.Uid) != int64(uid) {
		return fmt.Errorf("usagetoken: %s %s: the state directory %s is owned by uid %d, not the current user (uid %d)", op, path, dir, st.Uid, uid)
	}
	if perm := info.Mode().Perm(); perm&sharedWriteBits != 0 {
		return fmt.Errorf("usagetoken: %s %s: the state directory %s has mode %#o, writable by accounts other than its owner; remove group and other write permission (chmod go-w)", op, path, dir, perm)
	}
	return nil
}

// Remove deletes the token file and reports whether there was one to delete.
// A token file, or a state directory, that does not exist is (false, nil).
// The state directory must be a directory rather than a symlink to one, so
// the unlink cannot be led into another directory, and the file is removed
// relative to it, so a symlink at the token's path is itself removed rather
// than followed. The directory opened is compared with the one checked, so a
// state directory swapped for a symlink between the check and the open is
// refused rather than unlinked in. A directory at the token's path is refused
// rather than removed: it is not a token file, and removing an empty one would
// hide that.
func Remove() (removed bool, err error) {
	path, err := File()
	if err != nil {
		return false, err
	}
	dir := filepath.Dir(path)
	info, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("usagetoken: remove %s: %w", path, err)
	}
	if err := checkStateDir("remove", path, dir, info); err != nil {
		return false, err
	}
	beforeOpenStateDir(dir)
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("usagetoken: remove %s: %w", path, err)
	}
	defer func() { _ = root.Close() }()
	opened, err := root.Stat(".")
	if err != nil {
		return false, fmt.Errorf("usagetoken: remove %s: %w", path, err)
	}
	if !os.SameFile(info, opened) {
		return false, fmt.Errorf("usagetoken: remove %s: the state directory %s changed while it was opened", path, dir)
	}
	info, err = root.Lstat(fileName)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("usagetoken: remove %s: %w", path, err)
	}
	if info.IsDir() {
		return false, fmt.Errorf("usagetoken: remove %s: it is a directory", path)
	}
	err = root.Remove(fileName)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("usagetoken: remove %s: %w", path, err)
	}
	return true, nil
}

// beforeOpenStateDir runs between Save's or Remove's check of the state
// directory and its open of it. It does nothing outside tests, which use it to
// change the directory inside that window.
var beforeOpenStateDir = func(dir string) {}

// writeFileAtomic writes data to a temporary file in root, the opened state
// directory, sets it to 0600 before any data is written, syncs it and renames
// it over the token file. Every step is relative to root, so the directory
// written is the directory checked whatever its path names meanwhile. The
// temporary file is created exclusively, so an entry already at its name, a
// symlink included, fails the create rather than being written through, and it
// is removed on every failure. path is the token file's path, for errors.
func writeFileAtomic(root *os.Root, path string, data []byte) error {
	f, tmp, err := createTemp(root)
	if err != nil {
		return fmt.Errorf("usagetoken: save %s: %w", path, err)
	}
	fail := func(err error) error {
		_ = f.Close()
		_ = root.Remove(tmp)
		return fmt.Errorf("usagetoken: save %s: %w", path, err)
	}
	if err := f.Chmod(fileMode); err != nil {
		return fail(err)
	}
	if _, err := f.Write(data); err != nil {
		return fail(err)
	}
	if err := f.Sync(); err != nil {
		return fail(err)
	}
	if err := f.Close(); err != nil {
		_ = root.Remove(tmp)
		return fmt.Errorf("usagetoken: save %s: %w", path, err)
	}
	if err := root.Rename(tmp, fileName); err != nil {
		_ = root.Remove(tmp)
		return fmt.Errorf("usagetoken: save %s: %w", path, err)
	}
	return nil
}

// createTemp creates a new file in root under a random name beside the token
// file and returns it with that name. A name already taken is retried under
// another.
func createTemp(root *os.Root) (*os.File, string, error) {
	for range 100 {
		var b [8]byte
		if _, err := rand.Read(b[:]); err != nil {
			return nil, "", err
		}
		name := "." + fileName + "." + hex.EncodeToString(b[:]) + ".tmp"
		f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fileMode)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return nil, "", err
		}
		return f, name, nil
	}
	return nil, "", errors.New("no unused temporary file name")
}
