package sessionreg

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"time"
)

// ProbeTimeout bounds one probe.
const ProbeTimeout = 2 * time.Second

// loopbackClient never follows a redirect and never uses a proxy: a listener on
// the port could otherwise send a request, and what it carries, to any host and
// have that host's answer read as the port's. A 3xx is returned as it is.
var loopbackClient = &http.Client{
	Transport:     &http.Transport{Proxy: nil},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Kind says what answers on the collector's port.
type Kind int

const (
	// None: nothing listens there, as no connection can be opened.
	None Kind = iota
	// Daemon: the collector answers.
	Daemon
	// Foreign: something else holds the port, whether or not it speaks HTTP.
	Foreign
)

// Result is what a probe found. Version, PID, KeyID, Destination and
// OutboxMaxBytes are set only for a Daemon. KeyID and Destination identify the
// ingest token the Daemon sends with, never its secret; a Daemon that does not
// report them leaves them empty, which differs from every token's.
// OutboxMaxBytes is the Outbox bound the Daemon runs with, nil when it does not report one, which
// differs from a bound of 0.
type Result struct {
	Kind           Kind
	Version        string
	PID            int
	KeyID          string
	Destination    string
	OutboxMaxBytes *int64
	// TimedOut: the probe's time ran out before the listener identified itself,
	// so it may be a slow Daemon.
	TimedOut bool
}

// Probe asks the loopback port who answers GET /v1/identity. It sends no
// credential.
func Probe(ctx context.Context, port int) Result {
	return ProbeAt(ctx, baseURL(port))
}

// ProbeAt is Probe against baseURL.
func ProbeAt(ctx context.Context, baseURL string) Result {
	ctx, cancel := context.WithTimeout(ctx, ProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/v1/identity", nil)
	if err != nil {
		return Result{Kind: Foreign}
	}
	resp, err := loopbackClient.Do(req) // #nosec G107 -- loopback or a test server
	if err != nil && ctx.Err() == nil && !dialFailed(err) {
		// A collector that is stopping resets connections it has not accepted, and its listener is closed by the second dial.
		resp, err = loopbackClient.Do(req) // #nosec G107 -- loopback or a test server
	}
	if err != nil {
		// A timeout means something accepted the connection and said nothing.
		if ctx.Err() != nil {
			return Result{Kind: Foreign, TimedOut: true}
		}
		if dialFailed(err) {
			return Result{Kind: None}
		}
		return Result{Kind: Foreign}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return Result{Kind: Foreign}
	}
	var id struct {
		Daemon         string `json:"daemon"`
		AgtkVersion    string `json:"agtk_version"`
		PID            int    `json:"pid"`
		KeyID          string `json:"key_id"`
		Destination    string `json:"destination"`
		OutboxMaxBytes *int64 `json:"outbox_max_bytes"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&id); err != nil || id.Daemon != IdentityName {
		return Result{Kind: Foreign, TimedOut: ctx.Err() != nil}
	}
	return Result{Kind: Daemon, Version: id.AgtkVersion, PID: id.PID, KeyID: id.KeyID, Destination: id.Destination, OutboxMaxBytes: id.OutboxMaxBytes}
}

// dialFailed reports whether err means that no connection was opened.
func dialFailed(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}
