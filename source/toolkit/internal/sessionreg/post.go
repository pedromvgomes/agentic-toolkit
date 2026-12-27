package sessionreg

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// postTimeout bounds a post, apart from the probe before it. It must stay above
// resolveTimeout in internal/collector, or the client gives up on a
// registration's slow identity lookup and the Daemon stores nothing. A variable
// so a test can shorten it.
var postTimeout = 5 * time.Second

var (
	// ErrNoCollector: nothing listens on the port, or what does answers as
	// something else.
	ErrNoCollector = errors.New("no collector is listening on the port")
	// ErrRejected is the Daemon answering 400: it does not accept what the body
	// says.
	ErrRejected = errors.New("the daemon answered 400")
)

// Register registers a session with the Daemon on the loopback port. It returns
// nil only when the Daemon stored it. ctx bounds the whole call, the probe
// included. A listener that does not identify itself in time may be a slow
// Daemon, so that is not ErrNoCollector. Neither is sent body. It does not
// retry.
func Register(ctx context.Context, port int, body RegistrationBody) error {
	return post(ctx, baseURL(port), "/v1/sessions", body)
}

// ReportPrompt reports a submitted prompt to the Daemon, as Register does a session.
// The Daemon answers a session nobody registered the same as a registered one.
func ReportPrompt(ctx context.Context, port int, body PromptBody) error {
	return post(ctx, baseURL(port), "/v1/prompts", body)
}

func baseURL(port int) string {
	return fmt.Sprintf("http://127.0.0.1:%d", port)
}

func post(ctx context.Context, base, path string, body any) error {
	switch probe := ProbeAt(ctx, base); {
	case probe.TimedOut:
		return errors.New("the listener on the port did not identify itself in time")
	case probe.Kind != Daemon:
		return ErrNoCollector
	}
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, postTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := loopbackClient.Do(req) // #nosec G107 -- loopback or a test server
	if err != nil {
		return err
	}
	// The response body is never read: a reason carries the status code only.
	_ = resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent:
		return nil
	case http.StatusBadRequest:
		return ErrRejected
	default:
		return fmt.Errorf("the daemon answered %d", resp.StatusCode)
	}
}
