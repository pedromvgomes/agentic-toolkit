package cli

import (
	"context"
	"fmt"
	"os/signal"
	"syscall"

	vcli "go.vipengele.org/cli/core"
	"go.vipengele.org/cli/core/buildinfo"
	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/config"
	"github.com/pedromvgomes/agentic-toolkit/internal/monitor"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

const (
	monitorSummary = "Run the token-usage collector in the background"
	monitorLong    = "The collector listens on the loopback port usage.collector_port (43180 by\n" +
		"default) and forwards token-usage rows to the ingest endpoint of the stored\n" +
		"ingest token. Its files are in the usage state directory: collector.pid,\n" +
		"collector.log, collector.lock and monitor.lock."

	monitorStartSummary = "Start the collector unless it is already running"
	monitorStartLong    = "Starts a detached collector on usage.collector_port and waits until it\n" +
		"answers. Nothing happens, and \"already running\" is printed, when a collector\n" +
		"of this agtk version already serves the port; a collector of another version,\n" +
		"or one sending with a different ingest token, is stopped and replaced. The\n" +
		"outbox bound and request timeout are read when the collector starts, so a\n" +
		"change to usage.outbox_max_bytes or usage.request_timeout takes effect after\n" +
		"`agtk monitor stop` and a new start. The collector forwards only sessions\n" +
		"registered with it (POST /v1/sessions); events of any other session are\n" +
		"dropped and counted. `agtk session init CLAUDE|GHA|SHELL` gives a session\n" +
		"its id and registers it, with a monitoring environment taken from\n" +
		"AGTK_MONITORING_ENVIRONMENT or else inferred (GHA, CLAUDE_CLOUD or LOCAL);\n" +
		"a CLAUDE session started under another session's AGTK_SESSION_ID records it\n" +
		"as its parent. `agtk code-review` and `agtk memory curate` register each\n" +
		"Claude session they start, when they run with an AGTK_SESSION_ID. With no\n" +
		"collector running nothing is registered or printed.\n" +
		"Without a usable ingest token nothing is started:\n" +
		"run `agtk usage login` first. The collector writes collector.log and\n" +
		"collector.pid in the usage state directory and holds collector.lock there\n" +
		"while it runs; monitor.lock keeps concurrent starts and stops from racing.\n" +
		"\n" +
		"Exit codes:\n" +
		"  0  the collector is running\n" +
		"  1  no usable ingest token, the port is held by another program, the\n" +
		"     collector did not start, or another start or stop holds the lock"

	monitorStopSummary = "Stop the collector"
	monitorStopLong    = "Signals the collector named by collector.pid in the usage state directory,\n" +
		"while it holds collector.lock there, and waits until it exits; monitor.lock\n" +
		"keeps concurrent starts and stops from racing. A collector that is not\n" +
		"running is not an error.\n" +
		"Stop waits for the exports being received to be answered, and for the rows\n" +
		"held for sessions awaiting their parent to be sent or staged in the outbox.\n" +
		"Rows in the outbox and not yet sent stay on disk; the next collector whose\n" +
		"ingest token has the same key id and endpoint sends them, and rows held for\n" +
		"another token stay until such a collector runs or the outbox bound displaces\n" +
		"them. A container or job discarded after stop sets usage.outbox_max_bytes to 0.\n" +
		"\n" +
		"Exit codes:\n" +
		"  0  the collector is not running\n" +
		"  1  the collector could not be stopped, the port is held by another\n" +
		"     program, or another start or stop holds the lock"
)

// newMonitorSpec is the monitor group with start, stop and the hidden run
// that start spawns.
func newMonitorSpec() *spec.Command {
	return &spec.Command{
		Name:        "monitor",
		Summary:     monitorSummary,
		Description: synopsis("agtk monitor start|stop", monitorLong),
		Commands:    []*spec.Command{newMonitorStartSpec(), newMonitorStopSpec(), newMonitorRunSpec()},
	}
}

// monitorSettings is the usage configuration of this execution and the usage
// state directory, created owner-only when absent.
func monitorSettings(ctx context.Context) (config.Usage, string, error) {
	usage := config.Default().Usage
	if res, ok := vcli.ConfigFrom[config.Config](ctx); ok {
		usage = res.Value().Usage
	}
	dir, err := usagestate.Dir()
	if err != nil {
		return usage, "", err
	}
	if err := usagestate.EnsureDir(dir); err != nil {
		return usage, "", err
	}
	return usage, dir, nil
}

func newMonitorStartSpec() *spec.Command {
	return &spec.Command{
		Name:        "start",
		Summary:     monitorStartSummary,
		Description: synopsis("agtk monitor start", monitorStartLong),
		Annotations: map[string]string{spec.SkipUpdateCheck: ""},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			usage, dir, err := monitorSettings(ctx)
			if err != nil {
				return err
			}
			out, err := monitor.Start(ctx, monitor.StartConfig{
				Dir:       dir,
				Port:      usage.CollectorPort,
				Version:   buildinfo.Read().Version,
				StopWait:  monitor.StopWaitFor(usage.RequestTimeout),
				LockBound: monitor.LockBoundFor(usage.RequestTimeout),
			})
			if err != nil {
				return err
			}
			fmt.Fprintln(inv.Env.Stdout, out.Message)
			return nil
		},
	}
}

func newMonitorStopSpec() *spec.Command {
	return &spec.Command{
		Name:        "stop",
		Summary:     monitorStopSummary,
		Description: synopsis("agtk monitor stop", monitorStopLong),
		Annotations: map[string]string{spec.SkipUpdateCheck: ""},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			usage, dir, err := monitorSettings(ctx)
			if err != nil {
				return err
			}
			out, err := monitor.Stop(ctx, monitor.StopConfig{Dir: dir, Port: usage.CollectorPort, Wait: monitor.StopWaitFor(usage.RequestTimeout), LockBound: monitor.LockBoundFor(usage.RequestTimeout)})
			if err != nil {
				return err
			}
			fmt.Fprintln(inv.Env.Stdout, out.Message)
			return nil
		},
	}
}

// newMonitorRunSpec is the collector in the foreground, the command
// `monitor start` spawns detached. It ends cleanly on SIGTERM or SIGINT.
func newMonitorRunSpec() *spec.Command {
	return &spec.Command{
		Name:        "run",
		Summary:     "Run the collector in the foreground",
		Description: synopsis("agtk monitor run", "Serves the collector until SIGTERM or SIGINT. `agtk monitor start` runs it detached."),
		Hidden:      true,
		Annotations: map[string]string{spec.SkipUpdateCheck: ""},
		Run: func(ctx context.Context, _ *spec.Invocation) error {
			usage, dir, err := monitorSettings(ctx)
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(ctx, syscall.SIGTERM, syscall.SIGINT)
			defer stop()
			return monitor.Run(ctx, monitor.RunConfig{
				Dir:            dir,
				Port:           usage.CollectorPort,
				Version:        buildinfo.Read().Version,
				RequestTimeout: usage.RequestTimeout,
				OutboxMaxBytes: usage.OutboxMaxBytes,
			})
		},
	}
}
