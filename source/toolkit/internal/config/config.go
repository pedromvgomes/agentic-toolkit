// Package config declares agtk's user configuration: config.yaml in agtk's
// configuration directory, ${XDG_CONFIG_HOME:-~/.config}/agentic-toolkit on
// every operating system.
//
//	auto_update:
//	  enabled: true
//	  check_interval: 24h
//	usage:
//	  request_timeout: 10s
//	  outbox_max_bytes: 33554432
//	  collector_port: 43180
//
// The file is optional: a missing, empty or comment-only file leaves every key
// at its default. A key the schema does not hold is an error naming it and its
// line, so a misspelling is reported rather than silently leaving a feature at
// its default.
package config

import (
	"errors"
	"fmt"
	"time"

	vconfig "go.vipengele.org/config"
)

// MinCheckInterval is the shortest auto_update.check_interval accepted: the
// update library refuses to check more often.
const MinCheckInterval = time.Hour

// DefaultRequestTimeout bounds one ingest request when usage.request_timeout
// is not set.
const DefaultRequestTimeout = 10 * time.Second

// MaxRequestTimeout is the largest usage.request_timeout Validate accepts. The
// monitor's shutdown, stop and lock bounds are multiples of it, so a larger
// value would overflow a duration.
const MaxRequestTimeout = time.Hour

// DefaultOutboxMaxBytes bounds the Outbox when usage.outbox_max_bytes is not
// set.
const DefaultOutboxMaxBytes int64 = 32 << 20

// DefaultCollectorPort is the loopback port the Collector listens on when
// usage.collector_port is not set. It is not the OTLP default, 4318, which a
// real OpenTelemetry collector on the same machine would hold.
const DefaultCollectorPort = 43180

// Config holds the user's agtk preferences.
type Config struct {
	AutoUpdate AutoUpdate `config:"auto_update" doc:"The background check for a newer agtk release."`
	Usage      Usage      `config:"usage" doc:"Token-usage collection."`
}

// Usage configures token-usage collection.
type Usage struct {
	// RequestTimeout bounds one ingest request, reading its response
	// included. Default: DefaultRequestTimeout. Zero, negative or above MaxRequestTimeout is invalid.
	RequestTimeout time.Duration `config:"request_timeout" doc:"How long one ingest request may take, its response included."`
	// OutboxMaxBytes bounds the serialised batches the Outbox holds together.
	// Default: DefaultOutboxMaxBytes. Zero holds nothing; negative is invalid.
	OutboxMaxBytes int64 `config:"outbox_max_bytes" doc:"The most bytes of batches the Outbox holds while Ingest is unreachable; 0 holds none."`
	// CollectorPort is the loopback TCP port the Collector listens on.
	// Default: DefaultCollectorPort. Outside 1-65535 is invalid.
	CollectorPort int `config:"collector_port" doc:"The loopback port the Collector listens on, 1-65535."`
}

// AutoUpdate gates the background update check that runs around a command.
// `agtk update`, run explicitly, checks whatever it says.
type AutoUpdate struct {
	// Enabled turns the background check on. Default: true.
	Enabled bool `config:"enabled" doc:"Check for a newer release in the background while a command runs."`
	// CheckInterval is the minimum time between two background checks.
	// Default: 24h. Under MinCheckInterval is invalid.
	CheckInterval time.Duration `config:"check_interval" doc:"The minimum time between two background checks, at least 1h."`
}

// Default returns the configuration that applies when config.yaml sets nothing.
func Default() Config {
	return Config{
		AutoUpdate: AutoUpdate{
			Enabled:       true,
			CheckInterval: 24 * time.Hour,
		},
		Usage: Usage{
			RequestTimeout: DefaultRequestTimeout,
			OutboxMaxBytes: DefaultOutboxMaxBytes,
			CollectorPort:  DefaultCollectorPort,
		},
	}
}

// Validate rejects a check interval under MinCheckInterval, a request timeout
// that is not positive or is above MaxRequestTimeout and a negative Outbox bound and a Collector port outside 1-65535. The error is a field error
// naming the key, so the load error points at the entry that set it.
func (c Config) Validate() error {
	if c.AutoUpdate.CheckInterval < MinCheckInterval {
		return &vconfig.FieldError{
			Key: "auto_update.check_interval",
			Err: fmt.Errorf("must be at least %v", MinCheckInterval),
		}
	}
	if c.Usage.RequestTimeout <= 0 {
		return &vconfig.FieldError{
			Key: "usage.request_timeout",
			Err: errors.New("must be positive"),
		}
	}
	if c.Usage.RequestTimeout > MaxRequestTimeout {
		return &vconfig.FieldError{
			Key: "usage.request_timeout",
			Err: fmt.Errorf("must be at most %v", MaxRequestTimeout),
		}
	}
	if c.Usage.OutboxMaxBytes < 0 {
		return &vconfig.FieldError{
			Key: "usage.outbox_max_bytes",
			Err: errors.New("must not be negative"),
		}
	}
	if c.Usage.CollectorPort < 1 || c.Usage.CollectorPort > 65535 {
		return &vconfig.FieldError{
			Key: "usage.collector_port",
			Err: errors.New("must be between 1 and 65535"),
		}
	}
	return nil
}
