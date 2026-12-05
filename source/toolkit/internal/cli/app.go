package cli

import (
	vcli "go.vipengele.org/cli/core"
	"go.vipengele.org/cli/core/buildinfo"
	"go.vipengele.org/cli/spec"
	"go.vipengele.org/cli/spec/paths"
	"go.vipengele.org/update"

	"github.com/pedromvgomes/agentic-toolkit/internal/identity"
	"github.com/pedromvgomes/agentic-toolkit/internal/version"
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
func NewApp(o Options) *vcli.App {
	app := vcli.New(identity.Agtk(),
		vcli.WithBuildInfo(buildInfo()),
		vcli.WithCompletion(),
		vcli.WithPathsLayout(paths.LayoutXDG),
	)
	for _, cmd := range specCommands() {
		app.Add(cmd)
	}
	return app
}

// specCommands are the commands the App runs, each a front over the body its
// cobra front shares.
func specCommands() []*spec.Command {
	return []*spec.Command{
		newInitSpec(), newLockSpec(), newFetchSpec(), newPlanSpec(),
		newRenderSpec(), newSyncSpec(), newStatusSpec(), newWorkflowSpec(),
		newMemorySpec(), newGuardSpec(), newCloudSpec(), newBacklogSpec(),
		newPRSpec(), newCodeReviewSpec(),
	}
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

// buildInfo is what `agtk version` prints. A release stamps its version into
// the version package at link time, which buildinfo.Read does not look at, so
// a stamped version replaces the one the build information reports.
func buildInfo() buildinfo.Info {
	info := buildinfo.Read()
	if !version.IsDev() {
		info.Version = version.Current()
	}
	return info
}
