// Package cli is the agtk binary's command tree, run by the App NewApp builds.
// source/toolkit/cmd/agtk/main.go calls Execute. Each command reads from and
// writes to the Env it is given rather than the global os.* streams, so tests
// capture its output and run it in a temporary working directory.
package cli

import (
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

// Env carries a command body's streams and the directories it reads and
// writes against. A command builds it from its invocation.
//
// Two directory concepts:
//
//   - WorkDir is the *apply* directory — where rendered output lands
//     (`.claude/`, `CLAUDE.md`, the per-platform manifest). Defaults
//     to the user's cwd. This is what the `agentic-toolkit` writes
//     INTO.
//
//   - ConfigPath, when non-empty, is the absolute path to the entry
//     manifest. When empty, the entry manifest is
//     `<WorkDir>/.agentic-toolkit/manifest.yaml`. paths.go derives the
//     project root every path the manifest names resolves from, and the
//     lockfile's path, from it.
//
// In the bare-repo + worktree workflow the user runs from the bare-
// repo root (cwd = bare root), points `--config` at a worktree's
// `.agentic-toolkit/manifest.yaml`, and gets render output written to the
// bare-repo root. Without `--config` the two are the same directory.
type Env struct {
	Stdin   io.Reader
	Stdout  io.Writer
	Stderr  io.Writer
	WorkDir string

	// ConfigPath, when set, is the absolute path to the stack manifest,
	// from --config. Empty means "use the default in WorkDir".
	ConfigPath string

	// SourceDir, when set, is the absolute path to a toolkit source tree
	// (containing .agentic-toolkit/catalog/), from --source. Mutually
	// exclusive with ConfigPath. agtk applies from it as if run there: the
	// entry manifest is <SourceDir>/.agentic-toolkit/manifest.yaml by default, or the
	// named stack at <SourceDir>/.agentic-toolkit/catalog/stacks/<StackName>.yaml when StackName is
	// set. Output and the lockfile land in WorkDir, leaving the source tree
	// untouched.
	SourceDir string

	// StackName optionally names a stack to apply from SourceDir (the
	// `--stack` flag), overriding the source's default entry manifest. Only meaningful together with SourceDir.
	StackName string

	// StdinIsTerminal, when non-nil, answers whether Stdin is a terminal a
	// person types at. When nil, it is one only when Stdin is the process's
	// own standard input and that is a terminal, so a buffer never is. A
	// command that asks a person to confirm a deletion refuses without one;
	// tests inject an answer to present a terminal or not.
	StdinIsTerminal func() bool
}

// NamespaceDir is the Toolkit namespace: the directory at the project root
// holding the configuration agtk reads about itself. The project root is the
// directory that holds it.
const NamespaceDir = ".agentic-toolkit"

// ConfigFileName is the entry manifest's path relative to the project root.
// The path is fixed — no global override flag — to keep discovery
// predictable; --config names a file elsewhere for one invocation.
const ConfigFileName = NamespaceDir + "/manifest.yaml"

// LockFileName is the lockfile's path relative to the project root.
const LockFileName = NamespaceDir + "/lock.yaml"

// LegacyConfigFileName and LegacyLockFileName are the root-level paths the
// Toolkit namespace replaces for the entry manifest and its lockfile. A
// working tree holding either is refused with the command that moves it
// (see legacylayout.go); neither is ever read.
const (
	LegacyConfigFileName = ".agentic-toolkit.yaml"
	LegacyLockFileName   = ".agentic-toolkit.lock.yaml"
)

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

// synopsis puts line, the command line a command takes, above long. The App's
// own usage line is `agtk <path> [flags]`, which leaves out the arguments and
// a flag the command cannot run without; a skill probing for a command greps
// its --help for this line.
func synopsis(line, long string) string {
	return line + "\n\n" + long
}

// Execute runs the App against the process: its standard streams, working
// directory, environment and os.Args. It returns the exit code main passes to
// os.Exit.
func Execute() int {
	return ExecuteApp(Options{}, nil)
}

// renderParseError renders a stack manifest that does not parse as labelled
// rows — the file with its line and column, the reason, and the detail — so
// the path is printed once and a multi-line detail stays readable. A
// legacy-layout refusal gets its own heading, since no parse took place.
func renderParseError(pe *stack.ParseError) string {
	loc := pe.Path
	if pe.Line > 0 {
		loc = fmt.Sprintf("%s:%d", pe.Path, pe.Line)
		if pe.Column > 0 {
			loc = fmt.Sprintf("%s:%d:%d", pe.Path, pe.Line, pe.Column)
		}
	}
	header := "failed to parse stack manifest"
	if pe.Kind == stack.ErrLegacyLayout {
		// Nothing was parsed: the file is refused for where it is.
		header = "found agtk's configuration in a layout this version does not read"
	}
	var b strings.Builder
	b.WriteString(header + "\n")
	fmt.Fprintf(&b, "file:    %s\n", loc)
	fmt.Fprintf(&b, "reason:  %s", pe.Kind)
	for i, line := range strings.Split(pe.Message, "\n") {
		label := "\ndetail:  "
		if i > 0 {
			label = "\n         "
		}
		b.WriteString(label + line)
	}
	return b.String()
}
