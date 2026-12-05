package tests

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/goccy/go-yaml"
	"go.vipengele.org/cli/spec"
	"go.vipengele.org/cli/spec/paths"
	"go.vipengele.org/update"
	"go.vipengele.org/update/asset"
	"go.vipengele.org/update/updatetest"

	"github.com/pedromvgomes/agentic-toolkit/internal/cli"
	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
	"github.com/pedromvgomes/agentic-toolkit/internal/identity"
	"github.com/pedromvgomes/agentic-toolkit/internal/selfupdate"
)

// userHome is a home directory of the test's own, with agtk's configuration
// and state directories under it, and the environment an execution reads.
type userHome struct {
	home string
	vars map[string]string
}

func newUserHome(t *testing.T) *userHome {
	t.Helper()
	home := t.TempDir()
	return &userHome{home: home, vars: map[string]string{
		"HOME":            home,
		"XDG_CONFIG_HOME": filepath.Join(home, ".config"),
		"XDG_STATE_HOME":  filepath.Join(home, ".local", "state"),
	}}
}

func (h *userHome) configDir() string { return filepath.Join(h.home, ".config", "agentic-toolkit") }
func (h *userHome) stateDir() string {
	return filepath.Join(h.home, ".local", "state", "agentic-toolkit")
}

// writeConfig writes config.yaml with content.
func (h *userHome) writeConfig(t *testing.T, content string) {
	t.Helper()
	writeFile(t, filepath.Join(h.configDir(), "config.yaml"), content)
}

// appRun is one execution of the App.
type appRun struct {
	code           int
	stdout, stderr string
}

// run executes args under the App with h's environment, plus extra, and stdin.
func (h *userHome) run(t *testing.T, o cli.Options, stdin string, extra map[string]string, args ...string) appRun {
	t.Helper()
	vars := map[string]string{}
	for k, v := range h.vars {
		vars[k] = v
	}
	for k, v := range extra {
		vars[k] = v
	}
	var stdout, stderr bytes.Buffer
	o.Env = &spec.Env{
		Stdin:   strings.NewReader(stdin),
		Stdout:  &stdout,
		Stderr:  &stderr,
		WorkDir: t.TempDir(),
		LookupEnv: func(key string) (string, bool) {
			v, ok := vars[key]
			return v, ok
		},
	}
	code := cli.ExecuteApp(o, args)
	return appRun{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

// brokenConfig sets a key the schema does not hold, on line 3.
const brokenConfig = "auto_update:\n  enabled: true\n  bogus: 1\n"

// allowedBashCall is a hook payload `guard footers` lets through.
const allowedBashCall = `{"tool_name":"Bash","tool_input":{"command":"ls"}}`

func TestABrokenConfigStopsACommandNamingTheKeyAndItsLine(t *testing.T) {
	for _, args := range [][]string{{"plan"}, {"update", "--check"}, {"memory", "stats"}} {
		h := newUserHome(t)
		h.writeConfig(t, brokenConfig)
		r := h.run(t, cli.Options{}, "", nil, args...)
		if r.code != 1 {
			t.Errorf("agtk %s under a broken config.yaml exited %d, want 1: %s", strings.Join(args, " "), r.code, r.stderr)
		}
		for _, want := range []string{"load config", "config.yaml:3", "bogus"} {
			if !strings.Contains(r.stderr, want) {
				t.Errorf("agtk %s under a broken config.yaml did not name %q: %s", strings.Join(args, " "), want, r.stderr)
			}
		}
	}
}

func TestACheckIntervalUnderAnHourStopsACommandNamingTheKey(t *testing.T) {
	h := newUserHome(t)
	h.writeConfig(t, "auto_update:\n  check_interval: 30m\n")
	r := h.run(t, cli.Options{}, "", nil, "plan")
	if r.code != 1 || !strings.Contains(r.stderr, "auto_update.check_interval") {
		t.Errorf("a 30m check interval exited %d, want 1 naming auto_update.check_interval: %s", r.code, r.stderr)
	}
}

func TestCommandsThatSkipTheConfigRunUnderABrokenConfig(t *testing.T) {
	for _, tc := range []struct {
		stdin string
		args  []string
	}{
		{allowedBashCall, []string{"guard", "footers"}},
		{"", []string{"guard", "footers", "--help"}},
		{"", []string{"cloud", "init"}},
		{"", []string{"version"}},
		{"", []string{"completion", "zsh"}},
	} {
		h := newUserHome(t)
		h.writeConfig(t, brokenConfig)
		r := h.run(t, cli.Options{}, tc.stdin, nil, tc.args...)
		if r.code != 0 {
			t.Errorf("agtk %s under a broken config.yaml exited %d, want 0: %s", strings.Join(tc.args, " "), r.code, r.stderr)
		}
	}
}

func TestUnknownAgtkVariablesDoNotFailTheConfigLoad(t *testing.T) {
	h := newUserHome(t)
	extra := map[string]string{
		"AGTK_BOGUS":           "1",
		"AGTK_NO_UPDATE_CHECK": "1",
		"AGTK_NO_COMPLETION":   "1",
		"AGTK_GH_USER":         "someone",
	}
	if r := h.run(t, cli.Options{}, "", extra, "init"); r.code != 0 {
		t.Errorf("agtk init beside unknown AGTK_ variables exited %d: %s", r.code, r.stderr)
	}
}

// countingSource is a release source that reports tag and counts its queries.
type countingSource struct {
	tag   string
	calls atomic.Int32
}

func (s *countingSource) Latest(context.Context, update.Channel) (update.Release, error) {
	s.calls.Add(1)
	return update.Release{Tag: s.tag}, nil
}

// releasedAs makes the App a release build at current, on a terminal, whose
// releases come from src and whose update state lives in stateDir.
func releasedAs(current string, src update.Source, stateDir string) func(*update.Config) {
	return func(c *update.Config) {
		c.Version = current
		c.Source = src
		c.StateDir = stateDir
		c.IsTerminal = func() bool { return true }
	}
}

func TestTheBackgroundCheckSkipsCloudInitAndRunsAroundInit(t *testing.T) {
	h := newUserHome(t)
	src := &countingSource{tag: "v2.0.0"}
	o := cli.Options{Update: releasedAs("v1.0.0", src, t.TempDir())}

	if r := h.run(t, o, "", nil, "cloud", "init"); r.code != 0 {
		t.Fatalf("agtk cloud init exited %d: %s", r.code, r.stderr)
	}
	if n := src.calls.Load(); n != 0 {
		t.Errorf("agtk cloud init queried the release source %d times, want none", n)
	}

	r := h.run(t, o, "", nil, "init")
	if n := src.calls.Load(); n == 0 {
		t.Errorf("agtk init started no update check: %s", r.stderr)
	}
	if !strings.Contains(r.stderr, "v2.0.0") {
		t.Errorf("agtk init did not announce v2.0.0: %s", r.stderr)
	}
}

func TestDisablingAutoUpdateStartsNoBackgroundCheck(t *testing.T) {
	h := newUserHome(t)
	h.writeConfig(t, "auto_update:\n  enabled: false\n")
	src := &countingSource{tag: "v2.0.0"}
	o := cli.Options{Update: releasedAs("v1.0.0", src, t.TempDir())}
	r := h.run(t, o, "", nil, "init")
	if r.code != 0 {
		t.Fatalf("agtk init exited %d: %s", r.code, r.stderr)
	}
	if n := src.calls.Load(); n != 0 {
		t.Errorf("agtk init with auto_update.enabled false queried the release source %d times", n)
	}
}

// unsetHomeRun executes args under the App with an empty environment and work
// as the working directory. The process's own HOME is processHome and its
// XDG_CONFIG_HOME and XDG_STATE_HOME are empty, so a directory resolved from
// the process environment lands under processHome through the HOME-relative
// XDG defaults.
func unsetHomeRun(t *testing.T, work, processHome string, o cli.Options, args ...string) (int, string) {
	t.Helper()
	t.Setenv("HOME", processHome)
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Chdir(work)
	var stdout, stderr bytes.Buffer
	o.Env = &spec.Env{
		Stdin:     strings.NewReader(""),
		Stdout:    &stdout,
		Stderr:    &stderr,
		WorkDir:   work,
		LookupEnv: func(string) (string, bool) { return "", false },
	}
	return cli.ExecuteApp(o, args), stderr.String()
}

func TestAnUnsetHomeWritesNothingUnderTheWorkingDirectory(t *testing.T) {
	t.Run("version removes no state.yaml of the working directory", func(t *testing.T) {
		work := t.TempDir()
		processHome := t.TempDir()
		writeFile(t, filepath.Join(work, "state.yaml"), "kept: true\n")
		src := &countingSource{tag: "v2.0.0"}
		o := cli.Options{Update: releasedAs("v1.0.0", src, t.TempDir())}
		if code, stderr := unsetHomeRun(t, work, processHome, o, "version"); code != 0 {
			t.Fatalf("agtk version exited %d: %s", code, stderr)
		}
		if _, err := os.Stat(filepath.Join(work, "state.yaml")); err != nil {
			t.Errorf("a state.yaml in the working directory was removed: %v", err)
		}
		entries, _ := os.ReadDir(work)
		if len(entries) != 1 {
			t.Errorf("the working directory holds %d entries, want only state.yaml", len(entries))
		}
	})

	t.Run("a command that checks for updates resolves no directory", func(t *testing.T) {
		work := t.TempDir()
		processHome := t.TempDir()
		src := &countingSource{tag: "v2.0.0"}
		o := cli.Options{Update: releasedAs("v1.0.0", src, "")}
		if code, stderr := unsetHomeRun(t, work, processHome, o, "init"); code != 0 {
			t.Fatalf("agtk init exited %d: %s", code, stderr)
		}
		if n := src.calls.Load(); n != 0 {
			t.Errorf("an unset HOME still queried the release source %d times", n)
		}
		if _, err := os.Stat(filepath.Join(work, "update-state.json")); err == nil {
			t.Error("an update-state.json was written in the working directory")
		}
		found := false
		_ = filepath.WalkDir(processHome, func(path string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() && filepath.Base(path) == "update-state.json" {
				found = true
			}
			return nil
		})
		if found {
			t.Error("an update-state.json was written under the process's HOME")
		}
	})
}

func TestUpdateCheckExitsTenWhenANewerReleaseExistsAndZeroWhenUpToDate(t *testing.T) {
	h := newUserHome(t)
	newer := cli.Options{Update: releasedAs("v1.0.0", &countingSource{tag: "v2.0.0"}, t.TempDir())}
	r := h.run(t, newer, "", nil, "update", "--check")
	if r.code != 10 || !strings.Contains(r.stdout, "v2.0.0") {
		t.Errorf("update --check with v2.0.0 out exited %d, want 10 naming it: %q %q", r.code, r.stdout, r.stderr)
	}

	current := cli.Options{Update: releasedAs("v1.0.0", &countingSource{tag: "v1.0.0"}, t.TempDir())}
	if r := h.run(t, current, "", nil, "update", "--check"); r.code != 0 {
		t.Errorf("update --check when up to date exited %d, want 0: %q %q", r.code, r.stdout, r.stderr)
	}
}

func TestTheRegistrationDirectoryIsAgtksConfigDirectory(t *testing.T) {
	t.Setenv("AGTK_HOME", "")
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	assertSameDir(t, filepath.Join(xdg, "agentic-toolkit"))

	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", home)
	assertSameDir(t, filepath.Join(home, ".config", "agentic-toolkit"))
}

// assertSameDir fails unless githubapp.Dir and the App's configuration
// directory both answer want.
func assertSameDir(t *testing.T, want string) {
	t.Helper()
	got, err := githubapp.Dir()
	if err != nil || got != want {
		t.Errorf("githubapp.Dir() = %q, %v; want %q", got, err, want)
	}
	dirs, err := paths.Resolve(identity.Agtk(), paths.Options{Layout: paths.LayoutXDG}, paths.Config)
	if err != nil || dirs.Config() != got {
		t.Errorf("the App's configuration directory = %q, %v; githubapp.Dir() = %q", dirs.Config(), err, got)
	}
}

func TestTheAssetTemplateNamesTheArchiveGoReleaserPublishes(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), ".goreleaser.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Archives []struct {
			NameTemplate string   `yaml:"name_template"`
			Formats      []string `yaml:"formats"`
		} `yaml:"archives"`
		Checksum struct {
			NameTemplate string `yaml:"name_template"`
		} `yaml:"checksum"`
	}
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Archives) != 1 {
		t.Fatalf(".goreleaser.yaml declares %d archives, want 1", len(cfg.Archives))
	}
	want, err := asset.GoReleaserArchive(selfupdate.AssetTemplate, identity.Agtk().Name)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Archives[0].NameTemplate; got != want {
		t.Errorf(".goreleaser.yaml names the archive %q, the updater looks for %q", got, want)
	}
	if f := cfg.Archives[0].Formats; len(f) != 1 || f[0] != selfupdate.AssetExt {
		t.Errorf(".goreleaser.yaml publishes formats %v, the updater reads %q", f, selfupdate.AssetExt)
	}
	if got := cfg.Checksum.NameTemplate; got != selfupdate.ChecksumsAsset {
		t.Errorf(".goreleaser.yaml names the checksums %q, the updater reads %q", got, selfupdate.ChecksumsAsset)
	}
}

func TestTheEmbeddedKeyIsAValidSignaturePolicy(t *testing.T) {
	if err := selfupdate.Config("1.2.3").Validate(); err != nil {
		t.Errorf("agtk's update configuration is invalid: %v", err)
	}
	if got := selfupdate.Config("1.2.3").Version; got != "v1.2.3" {
		t.Errorf("a release stamped 1.2.3 compares as %q, want v1.2.3", got)
	}
}

// signedRelease serves tag as agtk publishes it, its checksums signed with a
// throwaway key, and returns the configuration that installs it over exe.
func signedRelease(t *testing.T, tag, exe string) func(*update.Config) {
	t.Helper()
	name, err := asset.Render(selfupdate.AssetTemplate, asset.Fields{
		Name: identity.Agtk().Name, Tag: tag, OS: runtime.GOOS, Arch: runtime.GOARCH, Ext: selfupdate.AssetExt,
	})
	if err != nil {
		t.Fatal(err)
	}
	archive, err := updatetest.BuildArchive(updatetest.ExtTarGz, []updatetest.Entry{
		{Name: identity.Agtk().Name, Mode: 0o755, Body: updatetest.ReleaseExecutable(t, tag)},
	})
	if err != nil {
		t.Fatal(err)
	}
	id := identity.Agtk()
	srv := updatetest.NewServer(t, updatetest.Release{
		Owner: id.Owner, Repo: id.Repo, Tag: tag,
		ArchiveName: name, Archive: archive, ChecksumsName: selfupdate.ChecksumsAsset,
	})
	stateDir := t.TempDir()
	return func(c *update.Config) {
		c.Version = "v1.0.0"
		c.Source = &update.GitHubSource{
			Owner: id.Owner, Repo: id.Repo,
			WebURL: srv.WebURL(), APIURL: srv.APIURL(), HTTPClient: srv.Client(),
		}
		c.HTTPClient = srv.Client()
		c.TrustedKeys = []string{srv.PublicKey()}
		c.StateDir = stateDir
		c.Executable = func() (string, error) { return exe, nil }
		c.InContainer = func() bool { return false }
	}
}

// installedBinary writes a stand-in for the running agtk and returns its path.
func installedBinary(t *testing.T) string {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "agtk")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\necho v1.0.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe
}

func TestUpdateReplacesTheBinaryAndRefreshesCompletion(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("agtk publishes no Windows release")
	}
	const tag = "v1.1.0"
	h := newUserHome(t)
	exe := installedBinary(t)
	o := cli.Options{Update: signedRelease(t, tag, exe)}

	r := h.run(t, o, "", map[string]string{"SHELL": "/bin/bash"}, "update", "--yes")
	if r.code != 0 {
		t.Fatalf("agtk update --yes exited %d: %s", r.code, r.stderr)
	}
	got, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, updatetest.ReleaseExecutable(t, tag)) {
		t.Errorf("the binary at %s is not the %s release: %q", exe, tag, got)
	}
	if _, err := os.Stat(exe + ".old"); !os.IsNotExist(err) {
		t.Errorf("the previous binary's backup was left behind: %v", err)
	}
	script := filepath.Join(h.home, ".local", "share", "bash-completion", "completions", "agtk")
	if got := readFile(t, script); !strings.Contains(got, tag) {
		t.Errorf("the completion script was not written by the installed %s: %q", tag, got)
	}
	if want := "installed bash completion → " + script; !strings.Contains(r.stderr, want) {
		t.Errorf("agtk update did not report %q: %s", want, r.stderr)
	}
	for _, unwanted := range []string{"previous binary is left", "completion refresh skipped"} {
		if strings.Contains(r.stderr, unwanted) {
			t.Errorf("an update that succeeded warned %q: %s", unwanted, r.stderr)
		}
	}
}

func TestNoCompletionSkipsTheCompletionRefresh(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("agtk publishes no Windows release")
	}
	for _, tc := range []struct {
		name  string
		extra map[string]string
		args  []string
	}{
		{"flag", map[string]string{"SHELL": "/bin/bash"}, []string{"update", "--yes", "--no-completion"}},
		{"variable", map[string]string{"SHELL": "/bin/bash", "AGTK_NO_COMPLETION": "1"}, []string{"update", "--yes"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newUserHome(t)
			exe := installedBinary(t)
			o := cli.Options{Update: signedRelease(t, "v1.1.0", exe)}
			if r := h.run(t, o, "", tc.extra, tc.args...); r.code != 0 {
				t.Fatalf("agtk %s exited %d: %s", strings.Join(tc.args, " "), r.code, r.stderr)
			}
			script := filepath.Join(h.home, ".local", "share", "bash-completion", "completions", "agtk")
			if _, err := os.Stat(script); !os.IsNotExist(err) {
				t.Errorf("a completion script was written despite the opt-out: %v", err)
			}
		})
	}
}

func TestTheRetiredUpdateStateIsRemovedEvenOnTheGuard(t *testing.T) {
	h := newUserHome(t)
	h.writeConfig(t, brokenConfig)
	retired := filepath.Join(h.stateDir(), "state.yaml")
	writeFile(t, retired, "last_update_check: 2026-01-01T00:00:00Z\n")
	if r := h.run(t, cli.Options{}, allowedBashCall, nil, "guard", "footers"); r.code != 0 {
		t.Fatalf("agtk guard footers exited %d: %s", r.code, r.stderr)
	}
	if _, err := os.Stat(retired); !os.IsNotExist(err) {
		t.Errorf("state.yaml survived a command: %v", err)
	}
}
