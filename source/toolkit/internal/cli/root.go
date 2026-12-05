// Package cli wires the cobra-based command tree for the agtk binary.
// Subcommand impls live alongside this file; source/toolkit/cmd/agtk/main.go simply
// constructs Env from os.Stdin/Stdout/Stderr and calls Execute.
//
// Slice-2 commands: init, lock, fetch, plan. Each subcommand reads from
// and writes to Env rather than the global os.* streams so package
// tests can capture output and use a temp working directory.
package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
	"github.com/pedromvgomes/agentic-toolkit/internal/updatecheck"
	"github.com/pedromvgomes/agentic-toolkit/internal/updater"
	"github.com/pedromvgomes/agentic-toolkit/internal/updatestate"
	"github.com/pedromvgomes/agentic-toolkit/internal/userconfig"
	"github.com/pedromvgomes/agentic-toolkit/internal/version"
)

// Env carries per-invocation streams and the directories the commands
// read/write against. Tests construct an Env explicitly; Execute fills
// it from os.* defaults.
//
// Two directory concepts:
//
//   - WorkDir is the *apply* directory — where rendered output lands
//     (`.claude/`, `CLAUDE.md`, the per-platform manifest). Defaults
//     to the user's cwd. This is what the `agentic-toolkit` writes
//     INTO.
//
//   - ConfigPath, when non-empty, is the absolute path to the entry
//     stack manifest. The lockfile lives next to it (in the same
//     directory) and local `./...` refs in the config resolve from
//     there. When empty, the config is `<WorkDir>/.agentic-toolkit.yaml`
//     and the lockfile lives next to that.
//
// In the bare-repo + worktree workflow the user runs from the bare-
// repo root (cwd = bare root), points `--config` at a worktree's
// `.agentic-toolkit.yaml`, and gets render output written to the
// bare-repo root. Without `--config` the two collapse into the
// pre-v0.5 single-directory behavior.
type Env struct {
	Stdin   io.Reader
	Stdout  io.Writer
	Stderr  io.Writer
	WorkDir string

	// ConfigPath, when set, is the absolute path to the stack manifest.
	// Bound to the persistent --config flag; resolved to absolute in
	// PersistentPreRunE. Empty means "use the default in WorkDir".
	ConfigPath string

	// SourceDir, when set, is the absolute path to a toolkit source tree
	// (containing stacks/ and definitions/). Bound to --source; resolved
	// to absolute in PersistentPreRunE. Mutually exclusive with ConfigPath.
	// agtk applies from it as if run there: the entry manifest is
	// <SourceDir>/.agentic-toolkit.yaml by default, or the named stack at
	// <SourceDir>/stacks/<StackName>.yaml when StackName is set. Output and
	// the lockfile land in WorkDir, leaving the source tree untouched.
	SourceDir string

	// StackName optionally names a stack to apply from SourceDir (the
	// `--stack` flag), overriding the source's default .agentic-toolkit.yaml
	// entry. Only meaningful together with SourceDir.
	StackName string

	// UpdateProvider, when non-nil, replaces the default GitHub-backed
	// LatestVersionProvider. Tests inject stubs to keep the network
	// out of unit tests.
	UpdateProvider updatecheck.LatestVersionProvider

	// UpdateInstaller, when non-nil, replaces the default GitHub-backed
	// installer. Tests inject stubs to assert on Install calls without
	// touching the running binary.
	UpdateInstaller updater.Installer

	// UpdateResult, when non-nil, is the channel the persistent
	// pre-run hook posts background-check results to. The post-run
	// hook drains it non-blockingly to surface a one-liner.
	UpdateResult <-chan updatecheck.UpdateInfo

	// StartUpdateCheck, when non-nil, replaces the gated background
	// check the persistent pre-run starts. The default gates refuse a
	// non-terminal stdout, so tests inject a recorder to observe which
	// commands start a check at all.
	StartUpdateCheck func(env *Env) <-chan updatecheck.UpdateInfo

	// StdinIsTerminal, when non-nil, answers whether Stdin is a terminal a
	// person types at. When nil, it is one only when Stdin is the process's
	// own standard input and that is a terminal, so a buffer never is. A
	// command that asks a person to confirm a deletion refuses without one;
	// tests inject an answer to present a terminal or not.
	StdinIsTerminal func() bool
}

// annotationSkipUpdateCheck, set on a command's Annotations, keeps the
// persistent pre-run from starting the background update check for it.
// An annotation rather than a name: subcommand names repeat across the
// tree (`agtk init` and `agtk cloud init`), so a name match exempts both.
const annotationSkipUpdateCheck = "agtk.skip-update-check"

// ConfigFileName is the canonical filename for the consumer config in
// the working directory. The filename is fixed in slice 2 — no global
// override flag — to keep discovery predictable.
const ConfigFileName = ".agentic-toolkit.yaml"

// LockFileName is the canonical filename for the lockfile in the
// working directory.
const LockFileName = ".agentic-toolkit.lock.yaml"

// NewRootCmd builds the root cobra command and attaches the subcommand
// tree. Each subcommand captures env by closure so it can read/write
// from the right streams and resolve relative paths against env.WorkDir.
func NewRootCmd(env *Env) *cobra.Command {
	root := &cobra.Command{
		Use:           "agtk",
		Short:         "agentic toolkit",
		Long:          "agtk drives the agentic-toolkit consumer workflow: init a config, lock its sources, fetch them into a cache, and inspect the resolved plan.",
		Version:       version.Current(),
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetIn(env.Stdin)
	root.SetOut(env.Stdout)
	root.SetErr(env.Stderr)

	// Global --config: when set, every command reads/writes the stack
	// manifest at this path and places the lockfile next to it. Render
	// output (.claude/, CLAUDE.md) keeps using env.WorkDir (cwd by
	// default), so consumers using a bare-repo + worktree layout can
	// run from the bare root and point --config at a worktree's
	// manifest.
	root.PersistentFlags().StringVar(&env.ConfigPath, "config", "",
		"path to the stack manifest (default: ./"+ConfigFileName+"). The lockfile lands next to this file; render output still goes to the working directory.")

	// Global --source/--stack: apply a named stack from a toolkit source
	// tree elsewhere on disk. Definitions and stacks are read from
	// <source>/{definitions,stacks}; the lockfile and rendered output land
	// in the working directory, so the source tree stays untouched.
	// Mutually exclusive with --config.
	root.PersistentFlags().StringVar(&env.SourceDir, "source", "",
		"path to a toolkit source tree (with stacks/ and definitions/) to apply from, as if agtk were run there. Output and lockfile go to the working directory. Mutually exclusive with --config.")
	root.PersistentFlags().StringVar(&env.StackName, "stack", "",
		"optional named stack to apply from --source (resolves to <source>/stacks/<stack>.yaml instead of the source's .agentic-toolkit.yaml).")

	// Persistent pre-run: resolve --config to an absolute path so
	// downstream helpers don't have to care about cwd, and spawn the
	// background update checker once for the whole invocation.
	root.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		if env.SourceDir != "" && env.ConfigPath != "" {
			return fmt.Errorf("--source and --config are mutually exclusive")
		}
		if env.StackName != "" && env.SourceDir == "" {
			return fmt.Errorf("--stack requires --source <dir>")
		}
		if env.ConfigPath != "" && !filepath.IsAbs(env.ConfigPath) {
			abs, err := filepath.Abs(env.ConfigPath)
			if err != nil {
				return fmt.Errorf("resolve --config %q: %w", env.ConfigPath, err)
			}
			env.ConfigPath = abs
		}
		if env.SourceDir != "" && !filepath.IsAbs(env.SourceDir) {
			abs, err := filepath.Abs(env.SourceDir)
			if err != nil {
				return fmt.Errorf("resolve --source %q: %w", env.SourceDir, err)
			}
			env.SourceDir = abs
		}
		if env.UpdateResult == nil && cmd.Name() != "update" && cmd.Annotations[annotationSkipUpdateCheck] == "" {
			start := env.StartUpdateCheck
			if start == nil {
				start = startBackgroundCheck
			}
			env.UpdateResult = start(env)
		}
		return nil
	}
	root.PersistentPostRunE = func(cmd *cobra.Command, args []string) error {
		drainBackgroundCheck(env)
		return nil
	}

	root.AddCommand(
		newInitCmd(env), newLockCmd(env), newFetchCmd(env), newPlanCmd(env),
		newRenderCmd(env), newSyncCmd(env), newStatusCmd(env), newUpdateCmd(env),
		newMemoryCmd(env), newCodeReviewCmd(env), newGuardCmd(env),
		newCloudCmd(env), newBacklogCmd(env), newPRCmd(env), newWorkflowCmd(env),
		newBumpCmd(env),
	)
	return root
}

// startBackgroundCheck applies the throttle gates and, if all pass,
// spawns one Checker goroutine. Returns the result channel; nil when
// any gate is closed.
func startBackgroundCheck(env *Env) <-chan updatecheck.UpdateInfo {
	current := version.Current()
	if current == "dev" {
		return nil
	}
	cfg, err := userconfig.Load()
	if err != nil {
		// Misconfigured user file: don't crash, just skip.
		return nil
	}
	state, _ := updatestate.Load()
	gate := updatecheck.Gate{
		Now:            time.Now(),
		IsTerminal:     stdoutIsTerminal(env),
		CurrentVersion: current,
		Config:         cfg.AutoUpdate,
		State:          state,
	}
	if !updatecheck.ShouldCheck(gate) {
		return nil
	}
	provider := env.UpdateProvider
	if provider == nil {
		provider = updatecheck.NewGitHubProvider(githubOwner, githubRepo)
	}
	checker := updatecheck.NewChecker(provider, current)
	statePath, _ := updatestate.Path()
	checker.Start(statePath)
	return checker.Result
}

// drainBackgroundCheck does a non-blocking select on env.UpdateResult.
// If a positive UpdateInfo is already there, prints a one-liner to
// stderr; otherwise drops the result silently.
func drainBackgroundCheck(env *Env) {
	if env.UpdateResult == nil {
		return
	}
	select {
	case info, ok := <-env.UpdateResult:
		if !ok || !info.Available {
			return
		}
		fmt.Fprintf(env.Stderr, "agtk %s is available (you're on %s). Run 'agtk update' to install.\n",
			info.Latest, info.Current)
	default:
		return
	}
}

// stdoutIsTerminal returns true when env.Stdout is the process's real
// stdout AND that stdout is a terminal. Tests pass buffers and get
// false here, which is what we want.
func stdoutIsTerminal(env *Env) bool {
	if env.Stdout != os.Stdout {
		return false
	}
	return term.IsTerminal(int(os.Stdout.Fd()))
}

// stdinIsTerminal returns env.StdinIsTerminal's answer when it is set, and
// otherwise true only when env.Stdin is the process's real stdin AND that
// stdin is a terminal.
func stdinIsTerminal(env *Env) bool {
	if env.StdinIsTerminal != nil {
		return env.StdinIsTerminal()
	}
	if env.Stdin != os.Stdin {
		return false
	}
	return term.IsTerminal(int(os.Stdin.Fd()))
}

// Execute runs the CLI with the process's standard streams and cwd.
// Returns the exit code main should pass to os.Exit.
func Execute() int {
	wd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "agtk:", err)
		return 1
	}
	env := &Env{Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, WorkDir: wd}
	return ExecuteArgs(env, os.Args[1:])
}

// ExecuteArgs runs the CLI against an already-built Env and an explicit
// argument list, and maps the result to an exit code — the same mapping
// Execute uses against the process's real streams and os.Args. Exported
// so a test can assert on the exit code a sentinel error carries
// without spawning the built binary.
func ExecuteArgs(env *Env, args []string) int {
	root := NewRootCmd(env)
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		// `agtk status` prints its own structured drift report and
		// returns errStatusDrift to flip the exit code; suppress the
		// generic error prefix in that case so users see only the
		// bucket lines.
		if errors.Is(err, errStatusDrift) {
			return 1
		}
		// `agtk memory audit`/`lint` print their own reports and return a
		// sentinel purely to flip the exit code for CI and hooks.
		if errors.Is(err, errMemoryStale) || errors.Is(err, errMemoryLint) {
			return 1
		}
		// `agtk memory curate` prints the curator's own report before
		// returning errMemoryCurate, so the report is not repeated as an
		// error message with the generic prefix.
		if errors.Is(err, errMemoryCurate) {
			return 1
		}
		// `agtk memory hits fold --check` prints its own report, text or
		// JSON, before returning errMemoryUnfolded, so stderr stays empty
		// and a `--json` caller reads the whole report from stdout.
		if errors.Is(err, errMemoryUnfolded) {
			return 1
		}
		// `agtk guard footers` prints its own deny message before
		// returning errGuardFootersDenied; the hook that invoked it reads
		// exit code 2 as "denied" versus 1 for "the guard itself broke".
		if errors.Is(err, errGuardFootersDenied) {
			return GuardFootersExitCode
		}
		// `agtk cloud init` prints its own failure to stderr before
		// returning errCloudInit, so the message is not repeated with the
		// generic prefix.
		if errors.Is(err, errCloudInit) {
			return 1
		}
		// `agtk update --check` returns updateNewerErr when newer is
		// available; map that to UpdateCheckExitCode without the
		// generic prefix so scripts can read the message verbatim.
		// A command ending with a code of its own carries it in an
		// exitCodeError, with the error to print or none when the command
		// has already written its report.
		var coded *exitCodeError
		if errors.As(err, &coded) {
			if coded.err != nil {
				renderTopLevelError(env.Stderr, coded.err)
			}
			return coded.code
		}
		var newerErr *updateNewerErr
		if errors.As(err, &newerErr) {
			fmt.Fprintln(env.Stdout, newerErr.Error())
			return UpdateCheckExitCode
		}
		renderTopLevelError(env.Stderr, err)
		return 1
	}
	return 0
}

// renderTopLevelError prints err to w in a multi-line form so the
// reader doesn't have to parse a single colon-joined wall of text.
//
// Two paths:
//
//   - If the chain unwraps to a *stack.ParseError, render its
//     structured fields (file, reason, detail) on labelled rows.
//   - Otherwise walk the wrap chain via errors.Unwrap and print each
//     layer on its own indented row. Each layer's "own" message is
//     recovered by trimming the inner error's text from the outer's
//     Error() output (which is what `%w` produces). The inner-most
//     layer is often what the user actually needs to read; surfacing
//     it on its own line is the whole point.
func renderTopLevelError(w io.Writer, err error) {
	var pe *stack.ParseError
	if errors.As(err, &pe) {
		fmt.Fprintln(w, "agtk: failed to parse stack manifest")
		loc := pe.Path
		if pe.Line > 0 {
			loc = fmt.Sprintf("%s:%d", pe.Path, pe.Line)
			if pe.Column > 0 {
				loc = fmt.Sprintf("%s:%d:%d", pe.Path, pe.Line, pe.Column)
			}
		}
		fmt.Fprintf(w, "  file:    %s\n", loc)
		fmt.Fprintf(w, "  reason:  %s\n", pe.Kind)
		for i, line := range strings.Split(pe.Message, "\n") {
			label := "  detail:  "
			if i > 0 {
				label = "           "
			}
			fmt.Fprintf(w, "%s%s\n", label, line)
		}
		return
	}

	layers := flattenError(err)
	if len(layers) <= 1 {
		fmt.Fprintln(w, "agtk:", err)
		return
	}
	fmt.Fprintln(w, "agtk: command failed")
	for _, layer := range layers {
		for i, line := range strings.Split(layer, "\n") {
			label := "  → "
			if i > 0 {
				label = "    "
			}
			fmt.Fprintf(w, "%s%s\n", label, line)
		}
	}
}

// flattenError turns an arbitrarily-wrapped error chain into an
// ordered list of human-readable layers. It handles three shapes:
//
//   - Standard `%w`-wrapped errors (errors.Unwrap returns one inner).
//     The wrapper's "own" message is recovered by trimming the inner
//     error's text off the end of the outer's Error() output.
//   - Joined errors (errors.Join, returns []error). Each child is
//     flattened recursively and concatenated with a separator marker
//     so the caller can see they were sibling failures, not nested.
//   - Leaf errors. Surfaced as-is.
//
// Empty layers (a wrapper that adds no prefix of its own) are dropped.
func flattenError(err error) []string {
	var out []string
	var walk func(err error)
	walk = func(err error) {
		for err != nil {
			if multi, ok := err.(interface{ Unwrap() []error }); ok {
				children := multi.Unwrap()
				for i, child := range children {
					if i > 0 {
						out = append(out, "— and —")
					}
					walk(child)
				}
				return
			}
			msg := err.Error()
			inner := errors.Unwrap(err)
			if inner != nil {
				innerMsg := inner.Error()
				trimmed := strings.TrimSuffix(msg, innerMsg)
				trimmed = strings.TrimSuffix(trimmed, ": ")
				if s := strings.TrimSpace(trimmed); s != "" {
					out = append(out, s)
				}
			} else {
				if s := strings.TrimSpace(msg); s != "" {
					out = append(out, s)
				}
			}
			err = inner
		}
	}
	walk(err)
	return out
}
