// Package config declares agtk's user configuration: config.yaml in agtk's
// configuration directory, ${XDG_CONFIG_HOME:-~/.config}/agentic-toolkit on
// every operating system.
//
//	auto_update:
//	  enabled: true
//	  check_interval: 24h
//
// The file is optional: a missing, empty or comment-only file leaves every key
// at its default. A key the schema does not hold is an error naming it and its
// line, so a misspelling is reported rather than silently leaving a feature at
// its default.
package config

import (
	"fmt"
	"time"

	vconfig "go.vipengele.org/config"
)

// MinCheckInterval is the shortest auto_update.check_interval accepted: the
// update library refuses to check more often.
const MinCheckInterval = time.Hour

// Config holds the user's agtk preferences.
type Config struct {
	AutoUpdate AutoUpdate `config:"auto_update" doc:"The background check for a newer agtk release."`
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
	}
}

// Validate rejects a check interval under MinCheckInterval, naming the key so
// the load error points at the line that set it.
func (c Config) Validate() error {
	if c.AutoUpdate.CheckInterval < MinCheckInterval {
		return &vconfig.FieldError{
			Key: "auto_update.check_interval",
			Err: fmt.Errorf("must be at least %v", MinCheckInterval),
		}
	}
	return nil
}
