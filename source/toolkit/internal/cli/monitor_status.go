package cli

import (
	"context"
	"fmt"
	"io"
	"time"

	"go.vipengele.org/cli/core/buildinfo"
	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/monitor"
	"github.com/pedromvgomes/agentic-toolkit/internal/prwait"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
)

const (
	monitorStatusSummary = "Say what the collector is doing and why a session shows no data"
	monitorStatusLong    = "Run it first when a session shows no data. It reports whether a collector\n" +
		"listens on usage.collector_port, the outbox and what was dropped from it,\n" +
		"the registered sessions, the last forward and the ingest token's state, then\n" +
		"the problems and warnings, each with its next step, and a one-line verdict. A\n" +
		"problem means collection does not work; a warning leaves the exit code alone.\n" +
		"It reads the usage state directory without changing or creating it, asks the\n" +
		"port who listens and, when there is an ingest token here, sends the endpoint\n" +
		"that token names an empty batch, which stores nothing, within\n" +
		"usage.request_timeout. It prints no token secret, email address, account id\n" +
		"or working directory.\n" +
		"\n" +
		"Exit codes:\n" +
		"  0  collection works, with or without warnings\n" +
		"  1  the status could not be worked out, such as a config.yaml that does not\n" +
		"     load\n" +
		"  2  usage error\n" +
		"  8  action needed: a problem is listed, after the whole report"
)

func newMonitorStatusSpec() *spec.Command {
	return &spec.Command{
		Name:        "status",
		Summary:     monitorStatusSummary,
		Description: synopsis("agtk monitor status", monitorStatusLong),
		Annotations: map[string]string{spec.SkipUpdateCheck: ""},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			return codedExit(runMonitorStatus(ctx, inv.Env.Stdout))
		},
	}
}

// runMonitorStatus prints the status. One that is not healthy returns an
// exitCodeError with no error of its own, as the report says what is wrong.
func runMonitorStatus(ctx context.Context, out io.Writer) error {
	usage := usageConfig(ctx)
	// Not monitorSettings, which creates the directory.
	dir, err := usagestate.Dir()
	if err != nil {
		return err
	}
	st, err := monitor.ReadStatus(ctx, monitor.StatusConfig{
		Dir:            dir,
		Port:           usage.CollectorPort,
		RequestTimeout: usage.RequestTimeout,
		OutboxMaxBytes: usage.OutboxMaxBytes,
		Version:        buildinfo.Read().Version,
	})
	if err != nil {
		return err
	}
	printMonitorStatus(out, st)
	if !st.Healthy() {
		return &exitCodeError{code: prwait.ExitActionNeeded}
	}
	return nil
}

// printMonitorStatus writes st one fact a line. A Status is safe to print as
// it is.
func printMonitorStatus(w io.Writer, st monitor.Status) {
	line := func(format string, a ...any) { fmt.Fprintf(w, format+"\n", a...) }
	stamp := func(t time.Time) string {
		if t.IsZero() {
			return "none recorded"
		}
		return t.UTC().Format(time.RFC3339)
	}

	line("collector: %s, port %d", st.Daemon, st.Port)
	if st.Daemon == monitor.DaemonRunning {
		line("collector version: agtk %s", st.Version)
		if b := st.OutboxMaxBytes; b != nil {
			line("collector outbox bound: %d bytes", *b)
		}
	}
	switch st.Token.State {
	case monitor.TokenNotChecked:
		line("ingest token: not checked here, as this shell has none")
	case monitor.TokenMissing, monitor.TokenInvalid:
		line("ingest token: %s", st.Token.State)
	default:
		line("ingest token: key id %s, %s", st.Token.KeyID, st.Token.State)
	}
	if e := st.Token.ExpiresAt; e != nil {
		line("ingest token expires: %s", stamp(*e))
	}
	line("outbox: %d batches, %d rows, %d bytes", st.PendingBatches, st.PendingRows, st.PendingBytes)
	line("registered sessions seen in the last %d hours: %d", int(usagestate.SessionIdle.Hours()), st.Sessions)
	line("last successful forward: %s", stamp(st.LastFlush))
	if st.LastFailure.IsZero() {
		line("last failed forward: %s", stamp(st.LastFailure))
	} else {
		line("last failed forward: %s: %s", stamp(st.LastFailure), st.FailureReason)
	}
	c := st.Counters
	line("totals since the state directory was created:")
	line("  rows dropped because the outbox was full: %d", c.OverflowDrops)
	line("  rows lost: %d", c.LostRows)
	line("  rows rejected by the ingest service: %d", c.RejectedRows)
	line("  events dropped as their session was not registered: %d", c.UnregisteredDrops)
	line("  events ignored as the collector does not read them (a large number is normal): %d", c.IgnoredEvents)

	problems, warnings := 0, 0
	for _, f := range st.Findings {
		if f.Severity == monitor.Problem {
			problems++
		} else {
			warnings++
		}
		line("%s: %s", f.Severity, f.Text)
		line("  next: %s", f.Next)
	}
	switch {
	case problems > 0:
		line("verdict: action needed (problems: %d, warnings: %d)", problems, warnings)
	case warnings > 0:
		line("verdict: collection works (warnings: %d)", warnings)
	default:
		line("verdict: collection works")
	}
}
