package cli

import (
	"bufio"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	vcli "go.vipengele.org/cli/core"
	"go.vipengele.org/cli/spec"
	"go.vipengele.org/cli/spec/completioninstall"
	"go.vipengele.org/cli/spec/paths"

	"github.com/pedromvgomes/agentic-toolkit/internal/identity"
)

// completionCleanupMarker is the file in agtk's state directory whose presence
// records that the earlier completion file has been dealt with, so a command
// costs one stat once it exists.
const completionCleanupMarker = "completion-cleanup-done"

// completionCleanupWaiting is the file in agtk's state directory whose
// modification time records the last run that ended waiting, for the target or
// for a brew prefix, without writing the marker.
const completionCleanupWaiting = "completion-cleanup-waiting"

// completionCleanupRetryInterval is how long after a waiting run every run
// returns at once, so waiting costs one stat per command rather than a brew
// fork and directory probes.
const completionCleanupRetryInterval = 24 * time.Hour

// completionHeaderLimit bounds how much of a candidate file is read for its
// first line.
const completionHeaderLimit = 512

// removeEarlierCompletion is the pre-run hook running cleanUpEarlierCompletion
// against the execution's environment and agtk's state directory. It returns
// nil whatever happens: a pre-run hook's error stops the command, and on
// `guard footers` that would let a commit through unchecked. A file it finds
// to be agtk's and cannot remove is a warning.
func removeEarlierCompletion(ctx context.Context, inv *spec.Invocation, _ spec.CommandInfo) (context.Context, error) {
	dirs, err := paths.Resolve(identity.Agtk(), paths.Options{
		Layout:      vcli.PathsLayoutFrom(ctx),
		LookupEnv:   inv.Env.LookupEnv,
		UserHomeDir: homeOf(inv.Env),
	}, paths.State)
	if err != nil {
		return ctx, nil
	}
	if err := cleanUpEarlierCompletion(inv.Env.LookupEnv, dirs.State(), brewPrefix); err != nil {
		inv.Warning("%v", err)
	}
	return ctx, nil
}

// cleanUpEarlierCompletion removes the completion script agtk wrote, for the
// shell $SHELL names, at the location agtk's own installer chose rather than
// the one completioninstall.Target chooses, and then writes the marker into
// stateDir.
//
// The earlier location is:
//
//   - zsh: $(brew --prefix)/share/zsh/site-functions/_agtk when that directory
//     is writable, else $HOME/.zsh/completions/_agtk;
//   - bash: $HOME/.local/share/bash-completion/completions/agtk;
//   - fish: $HOME/.config/fish/completions/agtk.fish.
//
// The file is removed only once the file completioninstall.Target chooses for
// the shell exists as a regular file, and only when the earlier file is a
// regular file, is not that target, and its first line is the header agtk's
// completion script for that shell starts with. Anything else — a symlink, a
// directory, a foreign file, the target itself — is left alone. Nothing
// happens, and no marker is written, while the marker exists, the shell is not
// bash, zsh or fish, HOME is unset or the completion opt-out variable is "1".
// While the target is absent and the earlier file is agtk's, no marker is
// written either, so a later run retries once something has written the
// target; when the earlier file is not agtk's, the marker is written at once.
// For zsh no marker is written while `brew --prefix` gives nothing and the
// site-functions directory of $HOMEBREW_PREFIX or of one of zshBrewPrefixes
// holds a file isOwnedCompletion accepts: that file is the earlier one of a brew
// not on PATH, so a later run with brew on PATH decides with the real location.
// A run that ends waiting in either way touches the waiting file in stateDir,
// and for completionCleanupRetryInterval after its modification time every run
// returns before brew is run or any directory is probed. Writing the marker
// removes the waiting file.
// The error is a removal, a marker write or a waiting-file write that failed.
func cleanUpEarlierCompletion(lookupEnv func(string) (string, bool), stateDir string, brew func() string) error {
	marker := filepath.Join(stateDir, completionCleanupMarker)
	if _, err := os.Lstat(marker); err == nil {
		return nil
	}
	waiting := filepath.Join(stateDir, completionCleanupWaiting)
	if info, err := os.Lstat(waiting); err == nil && info.Mode().IsRegular() {
		if age := time.Since(info.ModTime()); age >= 0 && age < completionCleanupRetryInterval {
			return nil
		}
	}
	env := func(key string) string {
		v, _ := lookupEnv(key)
		return v
	}
	id := identity.Agtk()
	if optOut, _ := id.EnvVar(completioninstall.NoCompletionEnvSuffix); env(optOut) == "1" {
		return nil
	}
	shell, ok := completioninstall.ParseShell(env("SHELL"))
	if !ok {
		return nil
	}
	header, ok := completionHeaders[shell]
	if !ok {
		return nil
	}
	home := env("HOME")
	if home == "" {
		return nil
	}

	targetEnv := completioninstall.Env{
		GOOS:          runtime.GOOS,
		Home:          filepath.ToSlash(home),
		XDGDataHome:   filepath.ToSlash(env("XDG_DATA_HOME")),
		XDGConfigHome: filepath.ToSlash(env("XDG_CONFIG_HOME")),
	}
	var earlier, brewOut string
	switch shell {
	case completioninstall.Zsh:
		// The earlier location reads only `brew --prefix`; the target prefers
		// HOMEBREW_PREFIX and falls back to the same lookup.
		brewOut = brew()
		earlier = filepath.Join(home, ".zsh", "completions", "_"+id.Name)
		if brewOut != "" {
			site := filepath.FromSlash(completioninstall.ZshBrewDir(filepath.ToSlash(brewOut)))
			if completionDirWritable(site) {
				earlier = filepath.Join(site, "_"+id.Name)
			}
		}
		prefix := env("HOMEBREW_PREFIX")
		if prefix == "" {
			prefix = brewOut
		}
		if prefix != "" {
			targetEnv.BrewPrefix = filepath.ToSlash(prefix)
			targetEnv.BrewDirUsable = completionDirWritable(filepath.FromSlash(completioninstall.ZshBrewDir(targetEnv.BrewPrefix)))
		}
	case completioninstall.Bash:
		earlier = filepath.Join(home, ".local", "share", "bash-completion", "completions", id.Name)
	case completioninstall.Fish:
		earlier = filepath.Join(home, ".config", "fish", "completions", id.Name+".fish")
	}
	// On windows Target has no bash, zsh or fish location and update installs
	// none there, so the earlier file is the only one and stays.
	loc, _, ok := completioninstall.Target(shell, id.Name, targetEnv)
	if !ok {
		return nil
	}

	// An earlier file of agtk's may be the only completion the user has until
	// something writes the target, so while the target is absent it stays and the
	// marker is not written. With no such file there is nothing to wait for.
	target := filepath.FromSlash(loc.Path)
	resolved := true
	if shell == completioninstall.Zsh && brewOut == "" {
		resolved = !brewDirHoldsCompletion(append([]string{env("HOMEBREW_PREFIX")}, zshBrewPrefixes...), "_"+id.Name, target, header)
	}
	if info, err := os.Stat(target); err != nil || !info.Mode().IsRegular() {
		if isOwnedCompletion(earlier, target, header) || !resolved {
			return touchCompletionCleanupWaiting(stateDir, waiting)
		}
		return writeCompletionCleanupMarker(stateDir, marker)
	}

	removeErr := removeOwnedCompletion(earlier, target, header)
	if !resolved {
		return errors.Join(removeErr, touchCompletionCleanupWaiting(stateDir, waiting))
	}
	return errors.Join(removeErr, writeCompletionCleanupMarker(stateDir, marker))
}

// zshBrewPrefixes are the Homebrew prefixes whose site-functions directory may
// hold agtk's earlier zsh file while `brew --prefix` gives nothing.
var zshBrewPrefixes = []string{"/opt/homebrew", "/usr/local", "/home/linuxbrew/.linuxbrew"}

// brewDirHoldsCompletion reports that the zsh site-functions directory of one
// of prefixes holds a file named file that isOwnedCompletion accepts. Empty
// prefixes are skipped.
func brewDirHoldsCompletion(prefixes []string, file, target, header string) bool {
	for _, prefix := range prefixes {
		if prefix == "" {
			continue
		}
		site := filepath.FromSlash(completioninstall.ZshBrewDir(filepath.ToSlash(prefix)))
		if isOwnedCompletion(filepath.Join(site, file), target, header) {
			return true
		}
	}
	return false
}

// completionHeaders is the first line of agtk's completion script per shell,
// up to the text that follows it on the same line.
var completionHeaders = map[completioninstall.Shell]string{
	completioninstall.Bash: "# bash completion V2 for agtk",
	completioninstall.Zsh:  "#compdef agtk",
	completioninstall.Fish: "# fish completion for agtk",
}

// removeOwnedCompletion removes earlier when isOwnedCompletion reports it is
// agtk's. A missing or unreadable file is not an error; a removal that fails is.
func removeOwnedCompletion(earlier, target, header string) error {
	if !isOwnedCompletion(earlier, target, header) {
		return nil
	}
	if err := os.Remove(earlier); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// isOwnedCompletion reports that earlier is a regular file other than target
// whose first line is header, alone or followed by a space.
func isOwnedCompletion(earlier, target, header string) bool {
	if filepath.Clean(earlier) == filepath.Clean(target) {
		return false
	}
	info, err := os.Lstat(earlier)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	// A directory symlink on either path can make two different strings name
	// one file; the target is never removed.
	if tinfo, err := os.Stat(target); err == nil && os.SameFile(info, tinfo) {
		return false
	}
	return hasCompletionHeader(earlier, info, header)
}

// hasCompletionHeader reports that the file at path, still the file info
// describes, starts with header followed by a space or the end of the line.
func hasCompletionHeader(path string, info fs.FileInfo, header string) bool {
	f, err := os.Open(path) // #nosec G304 -- path is agtk's own earlier completion location, built from HOME and a fixed suffix
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return false
	}
	line, err := bufio.NewReader(io.LimitReader(f, completionHeaderLimit)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false
	}
	line = strings.TrimRight(line, "\r\n")
	return line == header || strings.HasPrefix(line, header+" ")
}

// writeCompletionCleanupMarker creates the marker, and stateDir if missing,
// owner-only, and removes the waiting file.
func writeCompletionCleanupMarker(stateDir, marker string) error {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		return err
	}
	// A waiting file left behind is never read once the marker exists.
	_ = os.Remove(filepath.Join(stateDir, completionCleanupWaiting))
	return nil
}

// touchCompletionCleanupWaiting creates the waiting file, and stateDir if
// missing, owner-only, and sets its modification time to now. Truncating an
// empty file need not change its modification time, so it is set explicitly.
func touchCompletionCleanupWaiting(stateDir, waiting string) error {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(waiting, nil, 0o600); err != nil {
		return err
	}
	now := time.Now()
	return os.Chtimes(waiting, now, now)
}

// completionDirWritable reports that dir is a directory a file can be created
// in, by creating one there and removing it.
func completionDirWritable(dir string) bool {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return false
	}
	probe, err := os.CreateTemp(dir, ".agtk-write-probe-")
	if err != nil {
		return false
	}
	_ = probe.Close()
	_ = os.Remove(probe.Name())
	return true
}

// brewPrefix is what `brew --prefix` prints, trimmed, and "" when brew is
// missing or fails.
func brewPrefix() string {
	out, err := exec.Command("brew", "--prefix").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
