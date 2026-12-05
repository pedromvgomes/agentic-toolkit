package tests

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	vcli "go.vipengele.org/cli/core"
	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/identity"
)

// Every agtk command runs as a command of the vipengele cli App. These tests
// build a throwaway App, holding no agtk command, and assert each capability
// agtk's commands depend on, so a library release that drops one fails here,
// naming it, before any command that relies on it misbehaves.

// capabilityResult is one execution of a throwaway App.
type capabilityResult struct {
	code   int
	stdout string
	stderr string
}

// runCapability runs cmds as the commands of an App built with opts, against
// buffers and a temporary working directory.
func runCapability(t *testing.T, cmds []*spec.Command, opts []vcli.Option, args ...string) capabilityResult {
	t.Helper()
	var stdout, stderr bytes.Buffer
	app := vcli.New(identity.Agtk(), opts...)
	for _, cmd := range cmds {
		app.Add(cmd)
	}
	env := &spec.Env{Stdout: &stdout, Stderr: &stderr, WorkDir: t.TempDir()}
	code := app.ExecuteArgs(env, args)
	return capabilityResult{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

// failWith returns a run function that returns err.
func failWith(err error) func(context.Context, *spec.Invocation) error {
	return func(context.Context, *spec.Invocation) error { return err }
}

func TestTheLibraryLetsOnlyACommandMarkedExitsTwoExitTwo(t *testing.T) {
	marked := &spec.Command{
		Name: "marked", Summary: "exits 2 when it refuses",
		Annotations: map[string]string{spec.ExitsTwo: "", spec.SkipConfig: ""},
		Run:         failWith(spec.Coded(2, errors.New("denied"))),
	}
	plain := &spec.Command{
		Name: "plain", Summary: "never exits 2 from its own run",
		Run: failWith(spec.Coded(2, errors.New("denied"))),
	}
	cmds := []*spec.Command{marked, plain}

	if res := runCapability(t, cmds, nil, "marked"); res.code != 2 {
		t.Errorf("capability ExitsTwo: a command annotated spec.ExitsTwo returning Coded(2, err) exited %d, want 2; stderr: %s", res.code, res.stderr)
	}
	if res := runCapability(t, cmds, nil, "plain"); res.code == 2 {
		t.Errorf("capability ExitsTwo is scoped: a command without spec.ExitsTwo returning Coded(2, err) exited 2, so exit 2 is not reserved for usage errors")
	}
	for _, name := range []string{"marked", "plain"} {
		if res := runCapability(t, cmds, nil, name, "--bogus"); res.code != 2 {
			t.Errorf("capability usage error exits 2: %s --bogus exited %d, want 2", name, res.code)
		}
	}
}

func TestTheLibraryParsesDurationStringSliceAndInt64Flags(t *testing.T) {
	wait := spec.DurationFlag("wait", "how long to wait", spec.Default(30*time.Second))
	tags := spec.StringSliceFlag("tag", "a tag, repeatable")
	limit := spec.Int64Flag("limit", "the most to read", spec.Default(int64(5)))
	var gotWait time.Duration
	var gotTags []string
	var gotLimit int64
	cmd := &spec.Command{
		Name: "kinds", Summary: "reads every flag kind",
		Flags: []spec.Flag{wait, tags, limit},
		Run: func(_ context.Context, inv *spec.Invocation) error {
			gotWait, gotTags, gotLimit = wait.Get(inv), tags.Get(inv), limit.Get(inv)
			return nil
		},
	}
	cmds := []*spec.Command{cmd}

	if res := runCapability(t, cmds, nil, "kinds"); res.code != 0 {
		t.Fatalf("kinds exited %d: %s", res.code, res.stderr)
	}
	if gotWait != 30*time.Second {
		t.Errorf("capability DurationFlag default: got %v, want 30s", gotWait)
	}
	if gotTags != nil {
		t.Errorf("capability StringSliceFlag unset is nil: got %#v", gotTags)
	}
	if gotLimit != 5 {
		t.Errorf("capability Int64Flag default: got %d, want 5", gotLimit)
	}

	res := runCapability(t, cmds, nil, "kinds", "--wait", "90s", "--tag", "a,b", "--tag", "c", "--limit", "9000000000")
	if res.code != 0 {
		t.Fatalf("kinds with every flag exited %d: %s", res.code, res.stderr)
	}
	if gotWait != 90*time.Second {
		t.Errorf("capability DurationFlag: got %v, want 1m30s", gotWait)
	}
	if want := []string{"a", "b", "c"}; !reflect.DeepEqual(gotTags, want) {
		t.Errorf("capability StringSliceFlag repeatable and comma-separated: got %#v, want %#v", gotTags, want)
	}
	if gotLimit != 9000000000 {
		t.Errorf("capability Int64Flag beyond int32: got %d, want 9000000000", gotLimit)
	}

	for _, bad := range [][]string{{"--wait", "soon"}, {"--limit", "many"}} {
		if res := runCapability(t, cmds, nil, append([]string{"kinds"}, bad...)...); res.code != 2 {
			t.Errorf("capability malformed flag value is a usage error: kinds %s exited %d, want 2", strings.Join(bad, " "), res.code)
		}
	}
}

func TestTheLibraryResolvesAliasesAndShorthands(t *testing.T) {
	yes := spec.BoolFlag("yes", "skip the confirmation", spec.Shorthand("y"))
	var ran, gotYes bool
	cmd := &spec.Command{
		Name: "remove", Aliases: []string{"rm"}, Summary: "removes something",
		Flags: []spec.Flag{yes},
		Run: func(_ context.Context, inv *spec.Invocation) error {
			ran, gotYes = true, yes.Get(inv)
			return nil
		},
	}
	res := runCapability(t, []*spec.Command{cmd}, nil, "rm", "-y")
	if res.code != 0 || !ran {
		t.Fatalf("capability Aliases: rm did not run remove (exit %d): %s", res.code, res.stderr)
	}
	if !gotYes {
		t.Error("capability Shorthand: -y did not set --yes")
	}
}

func TestTheLibraryRefusesFlagsAFlagGroupExcludes(t *testing.T) {
	cmd := &spec.Command{
		Name: "pick", Summary: "takes one of two flags",
		Flags:      []spec.Flag{spec.StringFlag("left", "one side"), spec.StringFlag("right", "the other")},
		FlagGroups: []spec.FlagGroup{{Kind: spec.MutuallyExclusive, Flags: []string{"left", "right"}}},
		Run:        failWith(nil),
	}
	cmds := []*spec.Command{cmd}
	if res := runCapability(t, cmds, nil, "pick", "--left", "a"); res.code != 0 {
		t.Errorf("capability FlagGroups: one flag of a group exited %d: %s", res.code, res.stderr)
	}
	if res := runCapability(t, cmds, nil, "pick", "--left", "a", "--right", "b"); res.code != 2 {
		t.Errorf("capability FlagGroups: both flags of a mutually exclusive group exited %d, want 2", res.code)
	}
}

func TestTheLibraryPrintsNothingForAReportedError(t *testing.T) {
	cmd := &spec.Command{
		Name: "report", Summary: "prints its own failure",
		Run: failWith(spec.Reported(errors.New("already said"))),
	}
	res := runCapability(t, []*spec.Command{cmd}, nil, "report")
	if res.code != 1 {
		t.Errorf("capability Reported: exited %d, want 1", res.code)
	}
	if res.stderr != "" {
		t.Errorf("capability Reported: a reported error was printed again: %q", res.stderr)
	}
}

func TestTheLibraryHandsAPreRunHookTheSkipUpdateCheckAnnotation(t *testing.T) {
	checked := map[string]bool{}
	hook := func(ctx context.Context, _ *spec.Invocation, cmd spec.CommandInfo) (context.Context, error) {
		if _, skip := cmd.Annotation(spec.SkipUpdateCheck); !skip {
			checked[cmd.String()] = true
		}
		return ctx, nil
	}
	cmds := []*spec.Command{
		{Name: "quiet", Summary: "never checks", Annotations: map[string]string{spec.SkipUpdateCheck: ""}, Run: failWith(nil)},
		{Name: "loud", Summary: "checks", Run: failWith(nil)},
	}
	opts := []vcli.Option{vcli.WithPreRun(hook)}
	for _, name := range []string{"quiet", "loud"} {
		if res := runCapability(t, cmds, opts, name); res.code != 0 {
			t.Fatalf("%s exited %d: %s", name, res.code, res.stderr)
		}
	}
	if checked["agtk quiet"] {
		t.Error("capability SkipUpdateCheck: a pre-run hook did not see the annotation on the command carrying it")
	}
	if !checked["agtk loud"] {
		t.Errorf("capability SkipUpdateCheck: a command without the annotation read as carrying it; hook saw %v", checked)
	}
	before := len(checked)
	runCapability(t, cmds, opts, "loud", "--help")
	runCapability(t, cmds, opts, "__complete", "lo")
	if len(checked) != before || checked["agtk __complete"] {
		t.Errorf("capability hookless help and completion: --help or __complete ran a pre-run hook; hook saw %v", checked)
	}
}

func TestTheLibraryRefusesTheWrongNumberOfPositionalArguments(t *testing.T) {
	cmd := &spec.Command{Name: "one", Summary: "takes one argument", Args: spec.ExactArgs(1), Run: failWith(nil)}
	cmds := []*spec.Command{cmd}
	for _, args := range [][]string{{"one"}, {"one", "a", "b"}} {
		if res := runCapability(t, cmds, nil, args...); res.code != 2 {
			t.Errorf("capability positional-count usage error: %s exited %d, want 2", strings.Join(args, " "), res.code)
		}
	}
}

// capabilityGroup is a command with subcommands and no run function of its own.
func capabilityGroup() *spec.Command {
	return &spec.Command{
		Name: "memory", Summary: "a group",
		Commands: []*spec.Command{
			{Name: "stats", Summary: "a leaf", Run: failWith(nil)},
			{Name: "audit", Summary: "another leaf", Run: failWith(nil)},
		},
	}
}

func TestTheLibraryPrintsHelpForABareGroup(t *testing.T) {
	res := runCapability(t, []*spec.Command{capabilityGroup()}, nil, "memory")
	if res.code != 0 {
		t.Errorf("capability bare group prints help: memory exited %d, want 0: %s", res.code, res.stderr)
	}
	if !strings.Contains(res.stdout, "stats") || !strings.Contains(res.stdout, "audit") {
		t.Errorf("capability bare group prints help: memory did not list its subcommands:\n%s", res.stdout)
	}
}

func TestTheLibraryCompletesSubcommands(t *testing.T) {
	res := runCapability(t, []*spec.Command{capabilityGroup()}, nil, "__complete", "memory", "")
	if res.code != 0 {
		t.Fatalf("capability __complete: exited %d: %s", res.code, res.stderr)
	}
	for _, want := range []string{"stats", "audit"} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("capability __complete lists subcommands: %s is missing from:\n%s", want, res.stdout)
		}
	}
}

func TestTheLibraryWritesACompletionScriptForEveryShell(t *testing.T) {
	opts := []vcli.Option{vcli.WithCompletion()}
	help := runCapability(t, []*spec.Command{capabilityGroup()}, opts, "completion", "--help")
	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		if !strings.Contains(help.stdout, shell) {
			t.Errorf("capability completion offers %s: completion --help does not list it:\n%s", shell, help.stdout)
		}
		res := runCapability(t, []*spec.Command{capabilityGroup()}, opts, "completion", shell)
		if res.code != 0 || res.stdout == "" {
			t.Errorf("capability completion %s: exited %d with %d bytes of script: %s", shell, res.code, len(res.stdout), res.stderr)
		}
	}
}
