package monitor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/collector"
	"github.com/pedromvgomes/agentic-toolkit/internal/usageingest"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagestate"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

// DefaultShutdownTimeout bounds how long Run waits for the requests in flight
// once it is asked to stop.
const DefaultShutdownTimeout = 30 * time.Second

// shutdownMargin is the slack ShutdownTimeoutFor adds beyond the worst case.
const shutdownMargin = 5 * time.Second

// ShutdownTimeoutFor is the shutdown bound for a collector whose requests
// take up to requestTimeout. Its worst case is four of them in sequence: a
// handler reading its body, that handler's send, a child's settlement already
// under way, and the last send of the rows still held. A shorter bound
// abandons a send in flight and drops its rows. It is never below
// DefaultShutdownTimeout.
func ShutdownTimeoutFor(requestTimeout time.Duration) time.Duration {
	return max(DefaultShutdownTimeout, 4*requestTimeout+shutdownMargin)
}

// RunConfig is what Run needs to serve the collector in the foreground.
type RunConfig struct {
	// Dir is the usage state directory, which holds the Outbox and the pid
	// file. It must exist.
	Dir string
	// Port is the loopback port to listen on.
	Port int
	// Version is the agtk version the collector reports and stamps on rows.
	Version string
	// RequestTimeout is usage.request_timeout.
	RequestTimeout time.Duration
	// OutboxMaxBytes is usage.outbox_max_bytes.
	OutboxMaxBytes int64
	// Token is the ingest token. The zero Token is resolved with
	// usagetoken.Resolve.
	Token usagetoken.Token
	// Doer sends the ingest requests. Nil is the Sender's default client.
	Doer usageingest.Doer
	// ShutdownTimeout bounds the wait for requests in flight after Run's
	// context ends. Zero is ShutdownTimeoutFor(RequestTimeout).
	ShutdownTimeout time.Duration
}

// Run serves the collector on the loopback port until ctx ends, which is how
// the caller delivers SIGTERM or SIGINT. The pid file, which records the port
// and the shutdown timeout, is written once the port is bound, so a Run that
// cannot bind leaves the pid file of the daemon that holds the port alone. The
// collector lock is held from before the port is bound until Run returns, so a
// second Run on the same state directory is refused, whatever its port, without
// touching the pid file. On
// ctx ending Run shuts the server down within the shutdown timeout, removes the
// pid file when it holds this process's pid and returns nil; a shutdown that
// outlives the timeout returns an error. The token is never printed or logged.
func Run(ctx context.Context, cfg RunConfig) error {
	tok := cfg.Token
	if tok.IsZero() {
		var err error
		if tok, _, err = usagetoken.Resolve(); err != nil {
			return err
		}
	}
	// The git the collector runs to resolve a session's repo inherits this
	// process's environment.
	usagetoken.Withhold()
	sender, err := usageingest.NewSender(tok, usageingest.Options{Doer: cfg.Doer, RequestTimeout: cfg.RequestTimeout})
	if err != nil {
		return err
	}
	store, err := usagestate.Open(cfg.Dir, cfg.OutboxMaxBytes)
	if err != nil {
		return err
	}
	srv := collector.New(collector.Options{
		Sender:         sender,
		Store:          store,
		AgtkVersion:    cfg.Version,
		RequestTimeout: cfg.RequestTimeout,
	})
	release, err := acquireLock(CollectorLockPath(cfg.Dir), collectorLockBound)
	if errors.Is(err, ErrBusy) {
		return fmt.Errorf("monitor: a collector already runs on the state directory %s", cfg.Dir)
	}
	if err != nil {
		return err
	}
	// Deferred before the pid file's removal so the lock is released last: a
	// free lock means the collector is done with the directory.
	defer release()
	l, err := collector.Listen(cfg.Port)
	if err != nil {
		return fmt.Errorf("monitor: %w", err)
	}
	timeout := cfg.ShutdownTimeout
	if timeout <= 0 {
		timeout = ShutdownTimeoutFor(cfg.RequestTimeout)
	}
	pid := os.Getpid()
	if err := WritePid(cfg.Dir, pid, cfg.Port, timeout); err != nil {
		_ = l.Close()
		return err
	}
	defer func() { _ = RemovePid(cfg.Dir, pid) }()

	served := make(chan error, 1)
	go func() { served <- srv.Serve(l) }()

	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		return fmt.Errorf("monitor: shutdown: %w", err)
	}
	return <-served
}
