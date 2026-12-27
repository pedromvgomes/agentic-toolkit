package monitor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/collector"
)

// registerTimeout bounds the registration request, apart from the probe before
// it. It must stay above resolveTimeout in internal/collector, or the client
// gives up on a slow identity lookup and the Daemon stores nothing. A variable
// so a test can shorten it.
var registerTimeout = 5 * time.Second

// ErrRegistrationRejected is the Daemon answering 400: it does not accept what
// the registration says.
var ErrRegistrationRejected = errors.New("the daemon answered 400")

// Register registers a session with the Daemon on the loopback port. It reports
// true when the Daemon stored it, and false with no error when nothing listens
// there or the listener answers as something else. A listener that does not
// identify itself in time may be a slow Daemon, so that is an error. In neither
// case is body sent. It does not retry.
func Register(ctx context.Context, port int, body collector.RegistrationBody) (bool, error) {
	return registerAt(ctx, fmt.Sprintf("http://127.0.0.1:%d", port), body)
}

// registerAt is Register against baseURL.
func registerAt(ctx context.Context, baseURL string, body collector.RegistrationBody) (bool, error) {
	switch probe := ProbeAt(ctx, baseURL); {
	case probe.TimedOut:
		return false, errors.New("the listener on the port did not identify itself in time")
	case probe.Kind != Daemon:
		return false, nil
	}
	data, err := json.Marshal(body)
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(ctx, registerTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/v1/sessions", bytes.NewReader(data))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := loopbackClient.Do(req) // #nosec G107 -- loopback or a test server
	if err != nil {
		return false, err
	}
	// The response body is never read: a reason carries the status code only.
	_ = resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent:
		return true, nil
	case http.StatusBadRequest:
		return false, ErrRegistrationRejected
	default:
		return false, fmt.Errorf("the daemon answered %d", resp.StatusCode)
	}
}
