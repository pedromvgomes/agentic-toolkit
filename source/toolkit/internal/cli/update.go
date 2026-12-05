package cli

import (
	"context"
	"path/filepath"

	"go.vipengele.org/cli/spec"
	"go.vipengele.org/update"
	"go.vipengele.org/update/updatecmd"

	"github.com/pedromvgomes/agentic-toolkit/internal/completioninstall"
)

// noCompletionUsage describes --no-completion.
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
