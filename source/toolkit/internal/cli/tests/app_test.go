package tests

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/cli"
)

// appEnv returns an Env over fresh buffers, working in a temporary directory,
// whose environment holds nothing but configuration and state directories of
// the test's own.
func appEnv(t *testing.T) (*spec.Env, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	return &spec.Env{Stdout: &stdout, Stderr: &stderr, WorkDir: t.TempDir(), LookupEnv: ownDirsOnly(t)}, &stdout, &stderr
}

func TestTheAppAnswersVersionUnderAgtksName(t *testing.T) {
	env, stdout, stderr := appEnv(t)
	if code := cli.ExecuteApp(cli.Options{Env: env}, []string{"version", "--json"}); code != 0 {
		t.Fatalf("agtk version --json exited %d: %s", code, stderr)
	}
	if !strings.Contains(stdout.String(), `"version"`) {
		t.Errorf("agtk version --json printed no version: %s", stdout)
	}

	env, stdout, _ = appEnv(t)
	cli.ExecuteApp(cli.Options{Env: env}, nil)
	if !strings.Contains(stdout.String(), "agtk") {
		t.Errorf("a bare agtk did not print help naming the tool: %s", stdout)
	}
}

func TestTheAppWritesACompletionScript(t *testing.T) {
	env, stdout, stderr := appEnv(t)
	if code := cli.ExecuteApp(cli.Options{Env: env}, []string{"completion", "zsh"}); code != 0 || stdout.Len() == 0 {
		t.Errorf("agtk completion zsh exited %d with %d bytes: %s", code, stdout.Len(), stderr)
	}
}

// manifestProbe is a command declaring the manifest flags, with a subcommand
// that inherits them, recording what each resolved.
type manifestProbe struct {
	got  cli.ManifestPaths
	ran  bool
	root *spec.Command
}

func newManifestProbe() *manifestProbe {
	p := &manifestProbe{}
	flags := cli.NewManifestFlags()
	run := func(_ context.Context, inv *spec.Invocation) error {
		got, err := flags.Resolve(inv)
		if err != nil {
			return err
		}
		p.got, p.ran = got, true
		return nil
	}
	p.root = &spec.Command{
		Name: "probe", Summary: "reads the manifest flags",
		Flags:      flags.Flags(),
		FlagGroups: []spec.FlagGroup{flags.Group()},
		Run:        run,
		Commands: []*spec.Command{{
			Name: "leaf", Summary: "inherits the manifest flags",
			FlagGroups: []spec.FlagGroup{flags.Group()},
			Run:        run,
		}},
	}
	return p
}

// runProbe runs the probe under the App with args, returning the exit code.
func (p *manifestProbe) runProbe(env *spec.Env, args ...string) int {
	app := cli.NewApp(cli.Options{Env: env})
	app.Add(p.root)
	return app.ExecuteArgs(env, args)
}

func TestAManifestFlagResolvesAgainstTheWorkingDirectory(t *testing.T) {
	env, _, stderr := appEnv(t)
	p := newManifestProbe()
	if code := p.runProbe(env, "probe", "--config", "sub/manifest.yaml"); code != 0 {
		t.Fatalf("probe --config exited %d: %s", code, stderr)
	}
	if want := filepath.Join(env.WorkDir, "sub", "manifest.yaml"); p.got.ConfigPath != want {
		t.Errorf("--config resolved to %q, want %q", p.got.ConfigPath, want)
	}

	p = newManifestProbe()
	if code := p.runProbe(env, "probe", "leaf", "--source", "tree", "--stack", "default"); code != 0 {
		t.Fatalf("probe leaf --source --stack exited %d: %s", code, stderr)
	}
	want := cli.ManifestPaths{SourceDir: filepath.Join(env.WorkDir, "tree"), StackName: "default"}
	if p.got != want {
		t.Errorf("a subcommand resolved %+v, want %+v", p.got, want)
	}

	abs := filepath.Join(t.TempDir(), "manifest.yaml")
	p = newManifestProbe()
	if code := p.runProbe(env, "probe", "--config", abs); code != 0 || p.got.ConfigPath != abs {
		t.Errorf("an absolute --config exited %d and resolved to %q, want %q", code, p.got.ConfigPath, abs)
	}
}

func TestConfigBesideSourceIsAUsageError(t *testing.T) {
	for _, args := range [][]string{
		{"probe", "--config", "a.yaml", "--source", "tree"},
		{"probe", "leaf", "--config", "a.yaml", "--source", "tree"},
	} {
		env, _, stderr := appEnv(t)
		p := newManifestProbe()
		if code := p.runProbe(env, args...); code != 2 || p.ran {
			t.Errorf("agtk %s exited %d (ran: %v), want a usage error: %s", strings.Join(args, " "), code, p.ran, stderr)
		}
	}
}

func TestStackWithoutSourceIsAUsageErrorNamingTheMissingFlag(t *testing.T) {
	env, _, stderr := appEnv(t)
	p := newManifestProbe()
	if code := p.runProbe(env, "probe", "--stack", "default"); code != 2 || p.ran {
		t.Errorf("--stack without --source exited %d (ran: %v), want 2", code, p.ran)
	}
	if got, want := stderr.String(), "agtk: --stack requires --source <dir>\n"; got != want {
		t.Errorf("--stack without --source printed %q, want %q", got, want)
	}
}
