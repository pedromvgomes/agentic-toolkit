package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	vcli "go.vipengele.org/cli/core"
	"go.vipengele.org/cli/core/buildinfo"
	"go.vipengele.org/cli/spec"
	"go.vipengele.org/cli/spec/paths"
	"go.vipengele.org/update"

	"github.com/pedromvgomes/agentic-toolkit/internal/config"
	"github.com/pedromvgomes/agentic-toolkit/internal/identity"
	"github.com/pedromvgomes/agentic-toolkit/internal/selfupdate"
)

// Options are the seams an execution of the App is built from. The zero value
// runs against the process and the production update configuration.
type Options struct {
	// Env is what a command reads and writes: its standard streams, working
	// directory, environment variables and interrupts. Nil is the process's own.
	Env *spec.Env

	// Update adjusts the update configuration after agtk's own is built, so a
	// test replaces the release source, the state directory or the clock
	// without reaching the network or the user's state. Nil leaves it as built.
	Update func(*update.Config)
}

// NewApp returns the App every agtk command runs under.
//
// Every directory it resolves follows the XDG layout on every operating
// system, so on macOS too agtk's configuration lives under ~/.config and its
// state under ~/.local/state, where a user already finds them.
//
// The user configuration, config.yaml, loads before every command but those
// annotated spec.SkipConfig; one that does not load stops the command with
// exit code 1, naming the key and the line. The background update check runs
// around every command but those annotated spec.SkipUpdateCheck.
func NewApp(o Options) *vcli.App {
	info := buildinfo.Read()
	upd := selfupdate.Config(info.Version)
	if o.Update != nil {
		o.Update(&upd)
	}
	preCheck, postCheck := updateCheckHooks(upd)
	app := vcli.New(identity.Agtk(),
		vcli.WithBuildInfo(info),
		vcli.WithCompletion(),
		vcli.WithPathsLayout(paths.LayoutXDG),
		vcli.WithConfig(config.Default()),
		vcli.WithPreRun(removeRetiredUpdateState),
		vcli.WithPreRun(preCheck),
		vcli.WithPostRun(postCheck),
		vcli.WithErrorRenderer(renderParseError),
	)
	for _, cmd := range specCommands() {
		app.Add(cmd)
	}
	for _, cmd := range newUpdateSpec(upd) {
		app.Add(cmd)
	}
	return app
}

// updateCheckHooks returns the hooks that run the background update check
// around a command, from base adjusted per execution: the user's auto_update
// preferences, and the execution's environment for the variables and the home
// directory the check reads. Neither hook ever fails a command: a
// configuration the update library refuses starts no check. An invalid base
// gives no hooks at all.
func updateCheckHooks(base update.Config) (vcli.PreRunHook, vcli.PostRunHook) {
	_, post, err := base.UpdateCheckHooks()
	if err != nil {
		return nil, nil
	}
	pre := func(ctx context.Context, inv *spec.Invocation, cmd spec.CommandInfo) (context.Context, error) {
		cfg := base
		if res, ok := vcli.ConfigFrom[config.Config](ctx); ok {
			selfupdate.ApplyAutoUpdate(&cfg, res.Value().AutoUpdate)
		}
		if cfg.Getenv == nil {
			cfg.Getenv = func(key string) string {
				v, _ := inv.Env.LookupEnv(key)
				return v
			}
		}
		if cfg.UserHomeDir == nil {
			cfg.UserHomeDir = homeOf(inv.Env)
		}
		hook, _, err := cfg.UpdateCheckHooks()
		if err != nil {
			return ctx, nil
		}
		return hook(ctx, inv, cmd)
	}
	return pre, post
}

// retiredStateFile is the update-check state of agtk's own checker, in the
// state directory. The update library keeps its state in update-state.json
// beside it and reads nothing from this one, so the App removes it.
const retiredStateFile = "state.yaml"

// removeRetiredUpdateState removes retiredStateFile from agtk's state
// directory. It returns nil whatever happens: a pre-run hook's error stops the
// command, and on `guard footers` that would let a commit through unchecked.
func removeRetiredUpdateState(ctx context.Context, inv *spec.Invocation, _ spec.CommandInfo) (context.Context, error) {
	dirs, err := appDirs(ctx, inv, paths.State)
	if err != nil {
		return ctx, nil
	}
	_ = os.Remove(filepath.Join(dirs.State(), retiredStateFile))
	return ctx, nil
}

// appDirs resolves agtk's directory of one kind for this execution, in the
// App's layout and from the execution's environment.
func appDirs(ctx context.Context, inv *spec.Invocation, kind paths.Kind) (paths.Dirs, error) {
	return paths.Resolve(identity.Agtk(), paths.Options{
		Layout:      vcli.PathsLayoutFrom(ctx),
		LookupEnv:   inv.Env.LookupEnv,
		UserHomeDir: homeOf(inv.Env),
	}, kind)
}

// homeOf returns the home directory env names in HOME, so a directory is
// resolved from the execution's environment rather than the process's. An
// unset or empty HOME is an error, so no directory is resolved relative to the
// working directory.
func homeOf(env *spec.Env) func() (string, error) {
	return func() (string, error) {
		home, _ := env.LookupEnv("HOME")
		if home == "" {
			return "", errors.New("HOME is not set")
		}
		return home, nil
	}
}

// specCommands are the commands the App runs, but for those the update
// library provides.
func specCommands() []*spec.Command {
	return []*spec.Command{
		newInitSpec(), newLockSpec(), newFetchSpec(), newPlanSpec(),
		newRenderSpec(), newSyncSpec(), newStatusSpec(), newWorkflowSpec(),
		newMemorySpec(), newGuardSpec(), newCloudSpec(), newSessionSpec(), newBacklogSpec(), newUsageGroupSpec(), newMonitorSpec(),
		newPRSpec(), newCodeReviewSpec(), newBumpSpec(),
	}
}

// newUsageGroupSpec is the usage group with every command under it.
func newUsageGroupSpec() *spec.Command {
	group := newUsageSpec()
	group.Commands = append(group.Commands, newUsageLoginSpec(), newUsageLogoutSpec())
	return group
}

// ExecuteApp runs the App against o.Env with args and returns the exit code.
// With a nil Env it runs against the process instead, whose arguments are
// os.Args[1:], and args is not read: interrupts are then delivered as SIGINT
// and SIGTERM.
func ExecuteApp(o Options, args []string) int {
	app := NewApp(o)
	if o.Env == nil {
		return app.Execute()
	}
	return app.ExecuteArgs(o.Env, args)
}
