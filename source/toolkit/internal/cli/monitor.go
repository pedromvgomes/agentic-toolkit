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
	"github.com/pedromvgomes/agentic-toolkit/internal/provider"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

const (
	monitorSummary = "Run the token-usage collector and turn on the telemetry it reads"
	monitorLong    = "The collector listens on the loopback port usage.collector_port (43180 by\n" +
		"default) and forwards token-usage rows to the ingest endpoint of the stored\n" +
		"ingest token. Its files are in the usage state directory: collector.pid,\n" +
		"collector.log, collector.lock and monitor.lock."

	monitorInitSummary = "Turn on Claude Code's telemetry for the collector"
	monitorInitLong    = "Sets six variables under env in Claude Code's user settings file\n" +
		"(settings.json in the directory CLAUDE_CONFIG_DIR names, else in ~/.claude),\n" +
		"so that every session started afterwards exports its log events to the\n" +
		"collector on usage.collector_port. Every other setting keeps its value, and\n" +
		"nothing is written when the six already hold theirs. Running sessions keep\n" +
		"their old settings. It needs no ingest token and starts no collector.\n" +
		"It needs Claude Code " + provider.MinClaudeVersion + " or newer. With an older one, the logs, command\n" +
		"text included, can go through a configured proxy, and OTLP headers set in\n" +
		"managed settings can go to the collector's port with the logs. Every run reads\n" +
		"`claude --version`, from the claude on PATH, and refuses an older version,\n" +
		"writing nothing. When the version cannot be read, the variables are written and\n" +
		"the output says that it was not checked. An older version run later is not\n" +
		"covered.\n" +
		"It refuses, writing nothing, when OTEL_LOGS_EXPORTER,\n" +
		"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT or OTEL_EXPORTER_OTLP_LOGS_PROTOCOL is set\n" +
		"in the file or the environment, whatever its value (an exporter of none\n" +
		"included), and the logs endpoint of that same source is not\n" +
		"http://127.0.0.1:<any port>/v1/logs. An empty value counts as unset. Such an\n" +
		"endpoint on another port, a collector of your own included, is replaced, with\n" +
		"the exporter and protocol beside it.\n" +
		"It also refuses, writing nothing, when OTEL_EXPORTER_OTLP_HEADERS or\n" +
		"OTEL_EXPORTER_OTLP_LOGS_HEADERS is set in the file or the environment: the\n" +
		"headers, which can hold a credential, would be sent to the collector's port\n" +
		"with the logs. Remove it to proceed. An empty value counts as unset.\n" +
		"The same holds for the otelHeadersHelper setting, a script whose output\n" +
		"Claude Code adds as headers. It is read from the user settings file only.\n" +
		"It also refuses, writing nothing, when OTEL_LOG_TOOL_DETAILS, the file's or\n" +
		"else the environment's, is set to something other than 1, true, yes or on\n" +
		"(any case). Remove it or set it to 1 to proceed.\n" +
		"When neither sets it, it refuses, writing nothing, if OTEL_TRACES_EXPORTER,\n" +
		"the file's or else the environment's, is set and is not none: tool inputs\n" +
		"would be added to those traces. Set OTEL_LOG_TOOL_DETAILS to 1 to proceed.\n" +
		"The same holds when ENABLE_BETA_TRACING_DETAILED is 1, true, yes or on and\n" +
		"BETA_TRACING_ENDPOINT is set, each the file's or else the environment's,\n" +
		"whatever OTEL_TRACES_EXPORTER says: tool inputs would be sent there.\n" +
		"The output names each of the six, with the value it had, when the file's is\n" +
		"replaced, or when the file has none and the environment's is overridden.\n" +
		"\n" +
		"Telemetry is also on for traces and metrics you export yourself, and\n" +
		"OTEL_LOG_TOOL_DETAILS=1 adds tool inputs, such as the full text of Bash\n" +
		"commands and any token in it, to logs and trace spans, wherever they go. In\n" +
		"metrics it only puts real agent, skill, plugin and MCP names in place of\n" +
		"placeholders. While Claude Code's detailed beta tracing is active, logs go to\n" +
		"BETA_TRACING_ENDPOINT and the collector gets none. The output says so on every\n" +
		"run, whether or not you use any of these, so also when the command succeeds\n" +
		"with beta tracing on because OTEL_LOG_TOOL_DETAILS is already on.\n" +
		"Metrics exporters are not detected.\n" +
		"\n" +
		"Managed settings are not read. They outrank these variables, and a logs\n" +
		"destination they set receives the tool details too.\n" +
		"\n" +
		"Exit codes:\n" +
		"  0  the variables are set\n" +
		"  1  refused over a logs variable, OTLP headers, OTEL_LOG_TOOL_DETAILS, a\n" +
		"     traces exporter, beta tracing or an older Claude Code, or the settings\n" +
		"     file could not be read or written\n" +
		"  2  usage error"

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

// newMonitorSpec is the monitor group with init, start, stop, status and the
// hidden run that start spawns.
func newMonitorSpec() *spec.Command {
	return &spec.Command{
		Name:        "monitor",
		Summary:     monitorSummary,
		Description: synopsis("agtk monitor init|start|stop|status", monitorLong),
		Commands:    []*spec.Command{newMonitorInitSpec(), newMonitorStartSpec(), newMonitorStopSpec(), newMonitorStatusSpec(), newMonitorRunSpec()},
	}
}

// usageConfig is the usage configuration of this execution.
func usageConfig(ctx context.Context) config.Usage {
	if res, ok := vcli.ConfigFrom[config.Config](ctx); ok {
		return res.Value().Usage
	}
	return config.Default().Usage
}

// monitorSettings is the usage configuration of this execution and the usage
// state directory, created owner-only when absent.
func monitorSettings(ctx context.Context) (config.Usage, string, error) {
	usage := usageConfig(ctx)
	dir, err := usagestate.Dir()
	if err != nil {
		return usage, "", err
	}
	if err := usagestate.EnsureDir(dir); err != nil {
		return usage, "", err
	}
	return usage, dir, nil
}

func newMonitorInitSpec() *spec.Command {
	return &spec.Command{
		Name:        "init",
		Summary:     monitorInitSummary,
		Description: synopsis("agtk monitor init", monitorInitLong),
		Annotations: map[string]string{spec.SkipUpdateCheck: ""},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			dir, err := monitor.SettingsDir()
			if err != nil {
				return err
			}
			out, err := monitor.InitTelemetry(ctx, monitor.TelemetryConfig{Dir: dir, Port: usageConfig(ctx).CollectorPort})
			if err != nil {
				return err
			}
			fmt.Fprintln(inv.Env.Stdout, out.Message)
			return nil
		},
	}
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
