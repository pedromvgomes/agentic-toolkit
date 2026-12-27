package cli

import (
	"context"
	"os"

	vcli "go.vipengele.org/cli/core"

	"github.com/pedromvgomes/agentic-toolkit/internal/config"
	"github.com/pedromvgomes/agentic-toolkit/internal/provider"
)

// sessionMonitor is what gives each model run of this command its own session,
// registered on usage.collector_port as running in the command's directory.
func sessionMonitor(ctx context.Context, env *Env) provider.Monitor {
	usage := config.Default().Usage
	if res, ok := vcli.ConfigFrom[config.Config](ctx); ok {
		usage = res.Value().Usage
	}
	return provider.NewMonitor(os.Getenv, env.WorkDir, usage.CollectorPort)
}
