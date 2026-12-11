// Package config declares agtk's user configuration: config.yaml in agtk's
// configuration directory, ${XDG_CONFIG_HOME:-~/.config}/agentic-toolkit on
// every operating system.
//
//	auto_update:
//	  enabled: true
//	  check_interval: 24h
//	usage:
//	  request_timeout: 10s
//	  accounts:
//	    - harness: claude-code
//	      root: ~/.claude-work
//	      account_uuid: 00000000-0000-0000-0000-000000000000
//	      organization_uuid: 00000000-0000-0000-0000-000000000001
//	      user_email: me@example.com
//
// The file is optional: a missing, empty or comment-only file leaves every key
// at its default. A key the schema does not hold is an error naming it and its
// line, so a misspelling is reported rather than silently leaving a feature at
// its default.
package config

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	vconfig "go.vipengele.org/config"
)

// MinCheckInterval is the shortest auto_update.check_interval accepted: the
// update library refuses to check more often.
const MinCheckInterval = time.Hour

// DefaultRequestTimeout bounds one ingest request when usage.request_timeout
// is not set.
const DefaultRequestTimeout = 10 * time.Second

// Config holds the user's agtk preferences.
type Config struct {
	AutoUpdate AutoUpdate `config:"auto_update" doc:"The background check for a newer agtk release."`
	Usage      Usage      `config:"usage" doc:"Token-usage collection."`
}

// HarnessClaudeCode is the one harness an Account may name.
const HarnessClaudeCode = "claude-code"

// Usage configures token-usage collection.
type Usage struct {
	// Accounts maps a harness configuration root to the account that signs in
	// there. A collection has no environment variable, so it is set in the file.
	Accounts []Account `config:"accounts" doc:"The account each harness configuration root signs in to."`
	// RequestTimeout bounds one ingest request, reading its response
	// included. Default: DefaultRequestTimeout. Zero or negative is invalid.
	RequestTimeout time.Duration `config:"request_timeout" doc:"How long one ingest request may take, its response included."`
}

// Account names the account behind one harness configuration root.
type Account struct {
	Harness          string `config:"harness" doc:"The harness the root belongs to: claude-code."`
	Root             string `config:"root" doc:"The harness configuration directory: absolute, with a leading ~ expanded."`
	AccountUUID      string `config:"account_uuid" doc:"The account's UUID."`
	OrganizationUUID string `config:"organization_uuid" doc:"The organization's UUID."`
	UserEmail        string `config:"user_email" doc:"The signed-in user's email address."`
}

// ExpandedRoot returns Root with a leading ~ replaced by the directory home
// returns. The caller supplies home so ~ expands against the same directory
// the rest of the invocation resolves paths from.
func (a Account) ExpandedRoot(home func() (string, error)) (string, error) {
	if a.Root != "~" && !strings.HasPrefix(a.Root, "~/") {
		return a.Root, nil
	}
	dir, err := home()
	if err != nil {
		return "", err // [lydite:exclude_from_mutation][callers read the root only when err is nil]
	}
	return filepath.Join(dir, strings.TrimPrefix(a.Root, "~")), nil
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
		},
	}
}

// Validate rejects a check interval under MinCheckInterval and a request
// timeout that is not positive. The usage
// accounts are not checked here: every command loads the configuration, and
// only the usage commands read them, so they run CheckRoots with the
// invocation's home. The error is a field error naming the key, so the load
// error points at the entry that set it.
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
	return nil
}

// CheckRoots rejects an account with an unknown harness, a root that is not
// absolute once ~ is expanded against home (a home that cannot be resolved is
// an error for a ~ root), and two accounts for one root after expansion and
// cleaning. Roots are compared literally, so paths that differ only in case
// are two roots even on a case-insensitive filesystem.
func (u Usage) CheckRoots(home func() (string, error)) error {
	seen := map[string]bool{}
	for i, a := range u.Accounts {
		if a.Harness != HarnessClaudeCode {
			return &vconfig.FieldError{
				Key: fmt.Sprintf("usage.accounts.%d.harness", i),
				Err: fmt.Errorf("unknown harness %q, want %q", a.Harness, HarnessClaudeCode),
			}
		}
		key := fmt.Sprintf("usage.accounts.%d.root", i)
		root, err := a.ExpandedRoot(home)
		if err != nil {
			return &vconfig.FieldError{Key: key, Err: err}
		}
		if !filepath.IsAbs(root) {
			return &vconfig.FieldError{
				Key: key,
				Err: fmt.Errorf("%q must be an absolute path", a.Root),
			}
		}
		root = filepath.Clean(root)
		if seen[root] {
			return &vconfig.FieldError{
				Key: key,
				Err: fmt.Errorf("more than one account for %q", root),
			}
		}
		seen[root] = true
	}
	return nil
}
