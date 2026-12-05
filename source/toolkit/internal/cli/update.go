package cli

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"go.vipengele.org/cli/spec"
	"go.vipengele.org/update"
	"go.vipengele.org/update/updatecmd"

	"github.com/pedromvgomes/agentic-toolkit/internal/completioninstall"
	"github.com/pedromvgomes/agentic-toolkit/internal/updatecheck"
	"github.com/pedromvgomes/agentic-toolkit/internal/updater"
	"github.com/pedromvgomes/agentic-toolkit/internal/version"
)

// UpdateCheckExitCode is the conventional non-zero status returned by
// `agtk update --check` when a newer version is available. Scriptable
// CI gates can branch on it.
const UpdateCheckExitCode = 10

// errUpdateNewer is the sentinel returned by --check on a positive
// availability hit. Execute() maps it to UpdateCheckExitCode and
// suppresses the generic `agtk:` error prefix.
type updateNewerErr struct{ latest, current string }

func (e *updateNewerErr) Error() string {
	return fmt.Sprintf("update available: %s (running %s)", e.latest, e.current)
}

func newUpdateCmd(env *Env) *cobra.Command {
	var (
		check        bool
		yes          bool
		noCompletion bool
	)
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Check for and install the latest agtk release",
		Long: "Queries the GitHub releases API for the latest agtk tag and (unless\n" +
			"--check is passed) replaces the running binary in place. After a\n" +
			"successful install, refreshes the shell-completion script for the\n" +
			"detected shell (bash, zsh, fish) so completions stay in sync with\n" +
			"the new command tree.\n" +
			"\n" +
			"Modes:\n" +
			"  agtk update           Prompt before installing.\n" +
			"  agtk update --yes     Install immediately if newer.\n" +
			"  agtk update --check   Print the latest version. Exit 0 if up to date,\n" +
			"                        " + fmt.Sprintf("%d", UpdateCheckExitCode) + " if a newer release is available. No install.\n" +
			"\n" +
			"Dev builds (Version=\"dev\") report 'no version known' and exit 0 from\n" +
			"--check; install is refused.\n" +
			"\n" +
			"Skip completion refresh with --no-completion or AGTK_NO_COMPLETION=1.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runUpdate(env, check, yes, noCompletion)
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "report newer version availability without installing (exit 10 if available)")
	cmd.Flags().BoolVar(&yes, "yes", false, "skip the install confirmation prompt")
	cmd.Flags().BoolVar(&noCompletion, "no-completion", false, noCompletionUsage)
	return cmd
}

func runUpdate(env *Env, checkOnly, yes, noCompletion bool) error {
	current := version.Current()
	if version.IsDev() {
		fmt.Fprintln(env.Stdout, "running a dev build (no version tag); update unavailable")
		return nil
	}

	provider := env.UpdateProvider
	if provider == nil {
		provider = updatecheck.NewGitHubProvider(githubOwner, githubRepo)
	}

	checker := updatecheck.NewChecker(provider, current)
	checker.Start("") // no state persistence — `agtk update` is explicit
	info, ok := <-checker.Result
	if !ok {
		return fmt.Errorf("update check failed (no response)")
	}
	fmt.Fprintf(env.Stdout, "current: %s\nlatest:  %s\n", info.Current, info.Latest)
	if !info.Available {
		fmt.Fprintln(env.Stdout, "up to date")
		return nil
	}

	if checkOnly {
		return &updateNewerErr{latest: info.Latest, current: info.Current}
	}

	if !yes {
		fmt.Fprintf(env.Stdout, "install %s? [y/N] ", info.Latest)
		reader := bufio.NewReader(env.Stdin)
		line, _ := reader.ReadString('\n')
		line = strings.TrimSpace(strings.ToLower(line))
		if line != "y" && line != "yes" {
			fmt.Fprintln(env.Stdout, "aborted")
			return nil
		}
	}

	installer := env.UpdateInstaller
	if installer == nil {
		installer = updater.NewGitHubInstaller(githubOwner, githubRepo)
	}
	if err := updater.CheckExecutableWritable(); err != nil {
		return err
	}
	if err := installer.Install(info.Latest); err != nil {
		return err
	}
	fmt.Fprintf(env.Stdout, "installed %s\n", info.Latest)

	// Completion refresh runs against the now-replaced binary so the
	// emitted script reflects the new command tree. Failures are
	// non-fatal: the binary update already succeeded, so we surface a
	// hint to stderr and let the user re-run install.sh or
	// `agtk completion <shell>` manually if needed.
	disabled := noCompletion || os.Getenv(completioninstall.EnvNoCompletion) == "1"
	if _, err := completioninstall.Install(env.Stdout, completioninstall.Options{Disabled: disabled}); err != nil {
		fmt.Fprintf(env.Stderr, "agtk: completion refresh skipped: %v\n", err)
		fmt.Fprintln(env.Stderr, "  run 'agtk completion <shell>' manually to regenerate")
	}
	return nil
}

// noCompletionUsage describes --no-completion on both fronts.
const noCompletionUsage = "skip refreshing shell completion after install (also set via AGTK_NO_COMPLETION=1)"

// newUpdateSpec is the update library's `update` command for cfg, which after
// installing a release refreshes the shell-completion script from the
// installed binary, so completions follow the new command tree.
func newUpdateSpec(cfg update.Config) []*spec.Command {
	noCompletion := spec.BoolFlag("no-completion", noCompletionUsage)
	installed := func(_ context.Context, inv *spec.Invocation, a updatecmd.Applied) error {
		backup := a.Installed.Backup()
		if err := a.Installed.Discard(); err != nil {
			inv.Warning("the previous binary is left at %s: %v", backup, err)
		}
		refreshCompletion(inv, a.Installed.Path(), noCompletion.Get(inv))
		return nil
	}
	cmds := updatecmd.Commands(cfg, updatecmd.WithInstalled(installed))
	for _, cmd := range cmds {
		if cmd.Name != "update" {
			continue
		}
		cmd.Flags = append(cmd.Flags, noCompletion)
		cmd.Description += "\n\nAfter an update, the shell-completion script of the detected shell\n" +
			"(bash, zsh or fish) is rewritten from the installed binary. --no-completion\n" +
			"or " + completioninstall.EnvNoCompletion + "=1 skips that."
	}
	return cmds
}

// refreshCompletion rewrites the completion script from the binary at
// installedPath. A failure is a warning: the update it follows stands.
func refreshCompletion(inv *spec.Invocation, installedPath string, noCompletion bool) {
	optOut, _ := inv.Env.LookupEnv(completioninstall.EnvNoCompletion)
	shell, _ := inv.Env.LookupEnv("SHELL")
	if shell != "" {
		shell = filepath.Base(shell)
	}
	home, _ := inv.Env.LookupEnv("HOME")
	res, err := completioninstall.Install(nil, completioninstall.Options{
		Disabled:   noCompletion || optOut == "1",
		Shell:      shell,
		Home:       home,
		Executable: installedPath,
	})
	if err != nil {
		inv.Warning("completion refresh skipped: %v; run 'agtk completion <shell>' to regenerate it", err)
		return
	}
	if !res.Skipped {
		inv.Info("installed %s completion → %s", res.Shell, res.Path)
		if res.Note != "" {
			inv.Detail("%s", res.Note)
		}
	}
}

// githubOwner / githubRepo identify the canonical agtk repository for
// release downloads. Centralized here so tests can swap by injecting a
// stub provider on Env instead.
const (
	githubOwner = "pedromvgomes"
	githubRepo  = "agentic-toolkit"
)
