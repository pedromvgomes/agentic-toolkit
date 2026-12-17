package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// completionCleanupEnv is a hermetic environment for cleanUpEarlierCompletion:
// a home and a state directory under t.TempDir, a brew that is not run, and no
// fixed Homebrew prefixes.
type completionCleanupEnv struct {
	vars         map[string]string
	stateDir     string
	brew         string
	brewTimedOut bool
	brewRuns     int
}

func newCompletionCleanupEnv(t *testing.T, shell string) *completionCleanupEnv {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("bash, zsh and fish have no completion target on windows")
	}
	root := t.TempDir()
	home := filepath.Join(root, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	prefixes := zshBrewPrefixes
	zshBrewPrefixes = nil
	t.Cleanup(func() { zshBrewPrefixes = prefixes })
	return &completionCleanupEnv{
		vars:     map[string]string{"HOME": home, "SHELL": "/bin/" + shell},
		stateDir: filepath.Join(root, "state", "agentic-toolkit"),
	}
}

func (e *completionCleanupEnv) home() string { return e.vars["HOME"] }

func (e *completionCleanupEnv) run(t *testing.T) {
	t.Helper()
	if err := e.runErr(); err != nil {
		t.Fatalf("cleanUpEarlierCompletion: %v", err)
	}
}

func (e *completionCleanupEnv) runErr() error {
	lookup := func(k string) (string, bool) {
		v, ok := e.vars[k]
		return v, ok
	}
	brew := func() (string, bool) {
		e.brewRuns++
		if e.brewTimedOut {
			return "", false
		}
		return e.brew, true
	}
	return cleanUpEarlierCompletion(lookup, e.stateDir, brew)
}

// stateFile is the per-shell state file named base for the shell $SHELL names.
func (e *completionCleanupEnv) stateFile(base string) string {
	return filepath.Join(e.stateDir, base+"-"+filepath.Base(e.vars["SHELL"]))
}

func writeCompletionFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func assertGone(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("%s is still there (err %v)", path, err)
	}
}

func assertPresent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); err != nil {
		t.Errorf("%s was removed: %v", path, err)
	}
}

func assertMarker(t *testing.T, e *completionCleanupEnv, want bool) {
	t.Helper()
	_, err := os.Stat(e.stateFile(completionCleanupMarker))
	if got := err == nil; got != want {
		t.Errorf("marker present = %v, want %v (err %v)", got, want, err)
	}
}

const fishScript = "# fish completion for agtk                                 -*- shell-script -*-\n"

const bashScript = "# bash completion V2 for agtk                                 -*- shell-script -*-\n__agtk_debug() { :; }\n"

func TestCompletionCleanupRemovesTheBashFileOutsideXDGDataHome(t *testing.T) {
	e := newCompletionCleanupEnv(t, "bash")
	e.vars["XDG_DATA_HOME"] = filepath.Join(e.home(), "data")
	earlier := filepath.Join(e.home(), ".local", "share", "bash-completion", "completions", "agtk")
	target := filepath.Join(e.home(), "data", "bash-completion", "completions", "agtk")
	writeCompletionFile(t, earlier, bashScript)
	writeCompletionFile(t, target, bashScript)

	e.run(t)

	assertGone(t, earlier)
	assertPresent(t, target)
	assertMarker(t, e, true)
	if e.brewRuns != 0 {
		t.Errorf("brew ran %d times for bash", e.brewRuns)
	}
}

func TestCompletionCleanupRemovesTheZshFileUnderTheOtherBrewPrefix(t *testing.T) {
	e := newCompletionCleanupEnv(t, "zsh")
	root := filepath.Dir(e.home())
	e.brew = filepath.Join(root, "brew-a")
	e.vars["HOMEBREW_PREFIX"] = filepath.Join(root, "brew-b")
	earlier := filepath.Join(e.brew, "share", "zsh", "site-functions", "_agtk")
	target := filepath.Join(root, "brew-b", "share", "zsh", "site-functions", "_agtk")
	writeCompletionFile(t, earlier, "#compdef agtk\ncompdef _agtk agtk\n")
	writeCompletionFile(t, target, "#compdef agtk\ncompdef _agtk agtk\n")

	e.run(t)

	assertGone(t, earlier)
	assertPresent(t, target)
	assertMarker(t, e, true)
}

const zshScript = "#compdef agtk\ncompdef _agtk agtk\n"

// readOnlyBrewDir creates prefix's zsh site-functions directory holding agtk's
// file and makes it unwritable, so the target falls back to ~/.zsh/completions.
func readOnlyBrewDir(t *testing.T, prefix string) string {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root can write to a read-only directory")
	}
	file := filepath.Join(prefix, "share", "zsh", "site-functions", "_agtk")
	writeCompletionFile(t, file, zshScript)
	dir := filepath.Dir(file)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	return file
}

func TestCompletionCleanupWritesNoZshMarkerWithoutABrewPrefix(t *testing.T) {
	for name, place := range map[string]func(*completionCleanupEnv, string){
		"HOMEBREW_PREFIX": func(e *completionCleanupEnv, prefix string) { e.vars["HOMEBREW_PREFIX"] = prefix },
		"fixed prefix":    func(_ *completionCleanupEnv, prefix string) { zshBrewPrefixes = []string{prefix} },
	} {
		for _, targetExists := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/target exists %v", name, targetExists), func(t *testing.T) {
				e := newCompletionCleanupEnv(t, "zsh")
				prefix := filepath.Join(filepath.Dir(e.home()), "brew")
				brewFile := readOnlyBrewDir(t, prefix)
				place(e, prefix)
				target := filepath.Join(e.home(), ".zsh", "completions", "_agtk")
				if targetExists {
					writeCompletionFile(t, target, zshScript)
				}

				e.run(t)

				assertMarker(t, e, false)
				assertPresent(t, brewFile)
				if targetExists {
					assertPresent(t, target)
				}
			})
		}
	}
}

func TestCompletionCleanupWritesTheZshMarkerWhenNoBrewDirectoryHoldsAgtksFile(t *testing.T) {
	for name, setup := range map[string]func(*testing.T, *completionCleanupEnv, string){
		"no file": func(t *testing.T, _ *completionCleanupEnv, prefix string) {
			if err := os.MkdirAll(filepath.Join(prefix, "share", "zsh", "site-functions"), 0o755); err != nil {
				t.Fatal(err)
			}
		},
		"foreign file": func(t *testing.T, _ *completionCleanupEnv, prefix string) {
			writeCompletionFile(t, filepath.Join(prefix, "share", "zsh", "site-functions", "_agtk"), "#compdef agtkx\n")
		},
		"the target itself": func(t *testing.T, e *completionCleanupEnv, prefix string) {
			e.vars["HOMEBREW_PREFIX"] = prefix
			writeCompletionFile(t, filepath.Join(prefix, "share", "zsh", "site-functions", "_agtk"), zshScript)
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newCompletionCleanupEnv(t, "zsh")
			prefix := filepath.Join(filepath.Dir(e.home()), "brew")
			zshBrewPrefixes = []string{prefix}
			setup(t, e, prefix)
			earlier := filepath.Join(e.home(), ".zsh", "completions", "_agtk")
			writeCompletionFile(t, earlier, zshScript)
			entries, err := os.ReadDir(filepath.Join(prefix, "share", "zsh", "site-functions"))
			if err != nil {
				t.Fatal(err)
			}

			e.run(t)

			assertMarker(t, e, true)
			after, err := os.ReadDir(filepath.Join(prefix, "share", "zsh", "site-functions"))
			if err != nil {
				t.Fatal(err)
			}
			if len(after) != len(entries) {
				t.Errorf("the brew directory changed: %v, want %v", after, entries)
			}
		})
	}
}

func TestCompletionCleanupRemovesTheFishFileOutsideXDGConfigHome(t *testing.T) {
	e := newCompletionCleanupEnv(t, "fish")
	e.vars["XDG_CONFIG_HOME"] = filepath.Join(e.home(), "cfg")
	earlier := filepath.Join(e.home(), ".config", "fish", "completions", "agtk.fish")
	target := filepath.Join(e.home(), "cfg", "fish", "completions", "agtk.fish")
	writeCompletionFile(t, earlier, fishScript)
	writeCompletionFile(t, target, fishScript)

	e.run(t)

	assertGone(t, earlier)
	assertPresent(t, target)
	assertMarker(t, e, true)
}

func TestCompletionCleanupLeavesAForeignFile(t *testing.T) {
	for name, content := range map[string]string{
		"another tool":      "# bash completion V2 for agtkx\n",
		"header not first":  "#!/bin/bash\n# bash completion V2 for agtk\n",
		"hand-written file": "complete -F _agtk agtk\n",
	} {
		t.Run(name, func(t *testing.T) {
			e := newCompletionCleanupEnv(t, "bash")
			e.vars["XDG_DATA_HOME"] = filepath.Join(e.home(), "data")
			earlier := filepath.Join(e.home(), ".local", "share", "bash-completion", "completions", "agtk")
			writeCompletionFile(t, earlier, content)
			writeCompletionFile(t, filepath.Join(e.home(), "data", "bash-completion", "completions", "agtk"), bashScript)

			e.run(t)

			assertPresent(t, earlier)
			assertMarker(t, e, true)
		})
	}
}

func TestCompletionCleanupRunsOnceTheMarkerExists(t *testing.T) {
	e := newCompletionCleanupEnv(t, "zsh")
	e.vars["HOMEBREW_PREFIX"] = filepath.Join(filepath.Dir(e.home()), "brew")
	e.brew = filepath.Join(filepath.Dir(e.home()), "no-brew")
	if err := os.MkdirAll(filepath.Join(e.vars["HOMEBREW_PREFIX"], "share", "zsh", "site-functions"), 0o755); err != nil {
		t.Fatal(err)
	}
	earlier := filepath.Join(e.home(), ".zsh", "completions", "_agtk")
	writeCompletionFile(t, earlier, "#compdef agtk\n")
	writeCompletionFile(t, filepath.Join(e.vars["HOMEBREW_PREFIX"], "share", "zsh", "site-functions", "_agtk"), "#compdef agtk\n")

	e.run(t)
	assertGone(t, earlier)
	assertMarker(t, e, true)
	runs := e.brewRuns

	writeCompletionFile(t, earlier, "#compdef agtk\n")
	e.run(t)
	assertPresent(t, earlier)
	if e.brewRuns != runs {
		t.Errorf("brew ran again once the marker existed")
	}
}

func TestCompletionCleanupLeavesTheFileWhenItIsTheTarget(t *testing.T) {
	e := newCompletionCleanupEnv(t, "bash")
	earlier := filepath.Join(e.home(), ".local", "share", "bash-completion", "completions", "agtk")
	writeCompletionFile(t, earlier, bashScript)

	e.run(t)

	assertPresent(t, earlier)
	assertMarker(t, e, true)
}

func TestCompletionCleanupLeavesTheTargetReachedThroughASymlinkedDirectory(t *testing.T) {
	e := newCompletionCleanupEnv(t, "bash")
	real := filepath.Join(e.home(), ".local", "share")
	writeCompletionFile(t, filepath.Join(real, "bash-completion", "completions", "agtk"), bashScript)
	e.vars["XDG_DATA_HOME"] = filepath.Join(e.home(), "data")
	if err := os.Symlink(real, e.vars["XDG_DATA_HOME"]); err != nil {
		t.Fatal(err)
	}

	e.run(t)

	assertPresent(t, filepath.Join(real, "bash-completion", "completions", "agtk"))
}

func TestCompletionCleanupDoesNothingWithoutHome(t *testing.T) {
	e := newCompletionCleanupEnv(t, "bash")
	home := e.home()
	delete(e.vars, "HOME")
	e.vars["XDG_DATA_HOME"] = filepath.Join(home, "data")
	earlier := filepath.Join(home, ".local", "share", "bash-completion", "completions", "agtk")
	writeCompletionFile(t, earlier, bashScript)

	e.run(t)

	assertPresent(t, earlier)
	assertMarker(t, e, false)
}

func TestCompletionCleanupToleratesAMissingFile(t *testing.T) {
	e := newCompletionCleanupEnv(t, "fish")
	e.vars["XDG_CONFIG_HOME"] = filepath.Join(e.home(), "cfg")
	writeCompletionFile(t, filepath.Join(e.home(), "cfg", "fish", "completions", "agtk.fish"), fishScript)

	e.run(t)

	assertMarker(t, e, true)
}

func TestCompletionCleanupWaitsForTheTargetToExist(t *testing.T) {
	e := newCompletionCleanupEnv(t, "bash")
	e.vars["XDG_DATA_HOME"] = filepath.Join(e.home(), "data")
	earlier := filepath.Join(e.home(), ".local", "share", "bash-completion", "completions", "agtk")
	target := filepath.Join(e.home(), "data", "bash-completion", "completions", "agtk")
	writeCompletionFile(t, earlier, bashScript)

	e.run(t)

	assertPresent(t, earlier)
	assertMarker(t, e, false)

	writeCompletionFile(t, target, bashScript)
	backDateWaiting(t, e)
	e.run(t)

	assertGone(t, earlier)
	assertPresent(t, target)
	assertMarker(t, e, true)
}

// backDateWaiting sets the waiting file's modification time one retry interval
// and a minute into the past, failing when there is no waiting file.
func backDateWaiting(t *testing.T, e *completionCleanupEnv) {
	t.Helper()
	then := time.Now().Add(-completionCleanupRetryInterval - time.Minute)
	if err := os.Chtimes(e.stateFile(completionCleanupWaiting), then, then); err != nil {
		t.Fatal(err)
	}
}

func assertWaiting(t *testing.T, e *completionCleanupEnv, want bool) {
	t.Helper()
	info, err := os.Lstat(e.stateFile(completionCleanupWaiting))
	if got := err == nil; got != want {
		t.Fatalf("waiting file present = %v, want %v (err %v)", got, want, err)
	}
	if want && !info.Mode().IsRegular() {
		t.Errorf("waiting file mode = %v, want a regular file", info.Mode())
	}
	if want && info.Mode().Perm() != 0o600 {
		t.Errorf("waiting file mode = %v, want 0600", info.Mode().Perm())
	}
}

func TestCompletionCleanupWaitingForTheTargetRetriesOnlyAfterTheInterval(t *testing.T) {
	for _, tc := range []struct {
		shell             string
		setup             func(*testing.T, *completionCleanupEnv) (earlier, target, content string)
		wantFirstBrewRuns int
	}{
		{"bash", func(_ *testing.T, e *completionCleanupEnv) (string, string, string) {
			e.vars["XDG_DATA_HOME"] = filepath.Join(e.home(), "data")
			return filepath.Join(e.home(), ".local", "share", "bash-completion", "completions", "agtk"),
				filepath.Join(e.home(), "data", "bash-completion", "completions", "agtk"), bashScript
		}, 0},
		{"fish", func(_ *testing.T, e *completionCleanupEnv) (string, string, string) {
			e.vars["XDG_CONFIG_HOME"] = filepath.Join(e.home(), "cfg")
			return filepath.Join(e.home(), ".config", "fish", "completions", "agtk.fish"),
				filepath.Join(e.home(), "cfg", "fish", "completions", "agtk.fish"), fishScript
		}, 0},
		{"zsh", func(t *testing.T, e *completionCleanupEnv) (string, string, string) {
			prefix := filepath.Join(filepath.Dir(e.home()), "brew")
			e.vars["HOMEBREW_PREFIX"] = prefix
			site := filepath.Join(prefix, "share", "zsh", "site-functions")
			if err := os.MkdirAll(site, 0o755); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(e.home(), ".zsh", "completions", "_agtk"), filepath.Join(site, "_agtk"), zshScript
		}, 1},
	} {
		t.Run(tc.shell, func(t *testing.T) {
			e := newCompletionCleanupEnv(t, tc.shell)
			earlier, target, content := tc.setup(t, e)
			writeCompletionFile(t, earlier, content)

			e.run(t)
			assertMarker(t, e, false)
			assertWaiting(t, e, true)
			if e.brewRuns != tc.wantFirstBrewRuns {
				t.Fatalf("brew ran %d times, want %d", e.brewRuns, tc.wantFirstBrewRuns)
			}

			writeCompletionFile(t, target, content)
			e.run(t)
			assertPresent(t, earlier)
			assertMarker(t, e, false)
			if e.brewRuns != tc.wantFirstBrewRuns {
				t.Errorf("brew ran again within the retry interval")
			}

			backDateWaiting(t, e)
			e.run(t)
			assertGone(t, earlier)
			assertPresent(t, target)
			assertMarker(t, e, true)
			assertWaiting(t, e, false)
		})
	}
}

func TestCompletionCleanupWaitingForABrewPrefixRetriesOnlyAfterTheInterval(t *testing.T) {
	e := newCompletionCleanupEnv(t, "zsh")
	prefix := filepath.Join(filepath.Dir(e.home()), "brew")
	brewFile := filepath.Join(prefix, "share", "zsh", "site-functions", "_agtk")
	writeCompletionFile(t, brewFile, zshScript)
	zshBrewPrefixes = []string{prefix}

	e.run(t)
	assertMarker(t, e, false)
	assertWaiting(t, e, true)
	if e.brewRuns != 1 {
		t.Fatalf("brew ran %d times, want 1", e.brewRuns)
	}

	e.run(t)
	assertMarker(t, e, false)
	if e.brewRuns != 1 {
		t.Errorf("brew ran again within the retry interval")
	}

	// With brew on PATH the brew file is both the earlier file and the target,
	// so it stays and the cleanup finishes.
	e.brew = prefix
	backDateWaiting(t, e)
	e.run(t)
	if e.brewRuns != 2 {
		t.Errorf("brew ran %d times after the interval, want 2", e.brewRuns)
	}
	assertPresent(t, brewFile)
	assertMarker(t, e, true)
	assertWaiting(t, e, false)
}

func TestCompletionCleanupWritesTheMarkerWithNoEarlierFileAndNoTarget(t *testing.T) {
	e := newCompletionCleanupEnv(t, "bash")
	e.vars["XDG_DATA_HOME"] = filepath.Join(e.home(), "data")

	e.run(t)

	assertMarker(t, e, true)
}

func TestCompletionCleanupWritesTheMarkerForAForeignFileWithNoTarget(t *testing.T) {
	e := newCompletionCleanupEnv(t, "bash")
	e.vars["XDG_DATA_HOME"] = filepath.Join(e.home(), "data")
	earlier := filepath.Join(e.home(), ".local", "share", "bash-completion", "completions", "agtk")
	writeCompletionFile(t, earlier, "complete -F _agtk agtk\n")

	e.run(t)

	assertPresent(t, earlier)
	assertMarker(t, e, true)
}

func TestCompletionCleanupLeavesASymlink(t *testing.T) {
	e := newCompletionCleanupEnv(t, "bash")
	e.vars["XDG_DATA_HOME"] = filepath.Join(e.home(), "data")
	elsewhere := filepath.Join(e.home(), "elsewhere")
	writeCompletionFile(t, elsewhere, bashScript)
	earlier := filepath.Join(e.home(), ".local", "share", "bash-completion", "completions", "agtk")
	if err := os.MkdirAll(filepath.Dir(earlier), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, earlier); err != nil {
		t.Fatal(err)
	}

	e.run(t)

	assertPresent(t, earlier)
	assertPresent(t, elsewhere)
}

func TestCompletionCleanupLeavesADirectory(t *testing.T) {
	e := newCompletionCleanupEnv(t, "fish")
	e.vars["XDG_CONFIG_HOME"] = filepath.Join(e.home(), "cfg")
	earlier := filepath.Join(e.home(), ".config", "fish", "completions", "agtk.fish")
	if err := os.MkdirAll(earlier, 0o755); err != nil {
		t.Fatal(err)
	}

	e.run(t)

	assertPresent(t, earlier)
}

func TestCompletionCleanupSkipsAnUnsupportedShellAndTheOptOut(t *testing.T) {
	for name, set := range map[string]func(*completionCleanupEnv){
		"unsupported shell": func(e *completionCleanupEnv) { e.vars["SHELL"] = "/bin/tcsh" },
		"opt-out":           func(e *completionCleanupEnv) { e.vars["AGTK_NO_COMPLETION"] = "1" },
	} {
		t.Run(name, func(t *testing.T) {
			e := newCompletionCleanupEnv(t, "bash")
			e.vars["XDG_DATA_HOME"] = filepath.Join(e.home(), "data")
			earlier := filepath.Join(e.home(), ".local", "share", "bash-completion", "completions", "agtk")
			writeCompletionFile(t, earlier, bashScript)
			set(e)

			e.run(t)

			assertPresent(t, earlier)
			assertMarker(t, e, false)
		})
	}
}

func TestCompletionCleanupMarkerForOneShellLeavesAnotherShellToRun(t *testing.T) {
	e := newCompletionCleanupEnv(t, "bash")
	e.vars["XDG_DATA_HOME"] = filepath.Join(e.home(), "data")
	e.run(t)
	assertMarker(t, e, true)

	e.vars["SHELL"] = "/bin/fish"
	e.vars["XDG_CONFIG_HOME"] = filepath.Join(e.home(), "cfg")
	earlier := filepath.Join(e.home(), ".config", "fish", "completions", "agtk.fish")
	writeCompletionFile(t, earlier, fishScript)
	writeCompletionFile(t, filepath.Join(e.home(), "cfg", "fish", "completions", "agtk.fish"), fishScript)

	e.run(t)

	assertGone(t, earlier)
	assertMarker(t, e, true)
}

func TestCompletionCleanupWaitsWhileTheTargetIsEmpty(t *testing.T) {
	e := newCompletionCleanupEnv(t, "bash")
	e.vars["XDG_DATA_HOME"] = filepath.Join(e.home(), "data")
	earlier := filepath.Join(e.home(), ".local", "share", "bash-completion", "completions", "agtk")
	writeCompletionFile(t, earlier, bashScript)
	writeCompletionFile(t, filepath.Join(e.home(), "data", "bash-completion", "completions", "agtk"), "")

	e.run(t)

	assertPresent(t, earlier)
	assertMarker(t, e, false)
	assertWaiting(t, e, true)
}

func TestCompletionCleanupWaitsWhileTheTargetIsNotAgtks(t *testing.T) {
	e := newCompletionCleanupEnv(t, "bash")
	e.vars["XDG_DATA_HOME"] = filepath.Join(e.home(), "data")
	earlier := filepath.Join(e.home(), ".local", "share", "bash-completion", "completions", "agtk")
	writeCompletionFile(t, earlier, bashScript)
	writeCompletionFile(t, filepath.Join(e.home(), "data", "bash-completion", "completions", "agtk"), "complete -F _agtk agtk\n")

	e.run(t)

	assertPresent(t, earlier)
	assertMarker(t, e, false)
	assertWaiting(t, e, true)
}

func TestCompletionCleanupMarkerReplacesNothingThroughASymlink(t *testing.T) {
	e := newCompletionCleanupEnv(t, "bash")
	e.vars["XDG_DATA_HOME"] = filepath.Join(e.home(), "data")
	victim := filepath.Join(e.home(), "victim")
	writeCompletionFile(t, victim, "keep me\n")
	if err := os.MkdirAll(e.stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, e.stateFile(completionCleanupMarker)); err != nil {
		t.Fatal(err)
	}
	// The marker check stops at anything at the marker path, so the write is
	// exercised directly.
	if err := writeCompletionCleanupMarker(e.stateDir, e.stateFile(completionCleanupMarker), e.stateFile(completionCleanupWaiting)); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(victim)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "keep me\n" {
		t.Errorf("the symlink's target was written: %q", got)
	}
}

func TestCompletionCleanupWaitsWhenBrewTimesOut(t *testing.T) {
	e := newCompletionCleanupEnv(t, "zsh")
	e.brewTimedOut = true

	e.run(t)

	if e.brewRuns != 1 {
		t.Errorf("brew ran %d times, want 1", e.brewRuns)
	}
	assertMarker(t, e, false)
	assertWaiting(t, e, true)
}

func TestCompletionCleanupWaitsAfterARemovalFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can remove from a read-only directory")
	}
	e := newCompletionCleanupEnv(t, "bash")
	e.vars["XDG_DATA_HOME"] = filepath.Join(e.home(), "data")
	earlier := filepath.Join(e.home(), ".local", "share", "bash-completion", "completions", "agtk")
	writeCompletionFile(t, earlier, bashScript)
	writeCompletionFile(t, filepath.Join(e.home(), "data", "bash-completion", "completions", "agtk"), bashScript)
	dir := filepath.Dir(earlier)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	if err := e.runErr(); err == nil {
		t.Error("a failed removal returned no error")
	}

	assertPresent(t, earlier)
	assertMarker(t, e, false)
	assertWaiting(t, e, true)
}

func TestCompletionCleanupWaitingReplacesASymlinkWithoutFollowingIt(t *testing.T) {
	e := newCompletionCleanupEnv(t, "bash")
	e.vars["XDG_DATA_HOME"] = filepath.Join(e.home(), "data")
	writeCompletionFile(t, filepath.Join(e.home(), ".local", "share", "bash-completion", "completions", "agtk"), bashScript)
	victim := filepath.Join(e.home(), "victim")
	writeCompletionFile(t, victim, "keep me\n")
	if err := os.MkdirAll(e.stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, e.stateFile(completionCleanupWaiting)); err != nil {
		t.Fatal(err)
	}

	e.run(t)

	got, err := os.ReadFile(victim)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "keep me\n" {
		t.Errorf("the symlink's target was written: %q", got)
	}
	assertWaiting(t, e, true)
}
