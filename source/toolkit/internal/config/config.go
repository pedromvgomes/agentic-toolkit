// Package config declares agtk's user configuration: config.yaml in agtk's
// configuration directory, ${XDG_CONFIG_HOME:-~/.config}/agentic-toolkit on
// every operating system.
//
//	auto_update:
//	  enabled: true
//	  check_interval: 24h
//	usage:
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
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	vconfig "go.vipengele.org/config"
)

// MinCheckInterval is the shortest auto_update.check_interval accepted: the
// update library refuses to check more often.
const MinCheckInterval = time.Hour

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
		return "", err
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
	}
}

// Validate rejects a check interval under MinCheckInterval and an account with
// an unknown harness. It then runs CheckRoots against the process's home. When
// that home cannot be determined, a root written with a leading ~ is not
// checked here, so a process started without HOME still loads its
// configuration; the consumer that knows the invocation's home runs CheckRoots
// with it. Each error is a field error naming the key, so the load error points
// at the entry that set it.
func (c Config) Validate() error {
	if c.AutoUpdate.CheckInterval < MinCheckInterval {
		return &vconfig.FieldError{
			Key: "auto_update.check_interval",
			Err: fmt.Errorf("must be at least %v", MinCheckInterval),
		}
	}
	for i, a := range c.Usage.Accounts {
		if a.Harness != HarnessClaudeCode {
			return &vconfig.FieldError{
				Key: fmt.Sprintf("usage.accounts.%d.harness", i),
				Err: fmt.Errorf("unknown harness %q, want %q", a.Harness, HarnessClaudeCode),
			}
		}
	}
	return c.Usage.CheckRoots(os.UserHomeDir, true)
}

// CheckRoots rejects a root that is not absolute once ~ is expanded against
// home, and two accounts for one root after expansion and cleaning. With
// skipUnresolvedHome set, a ~ root is skipped when home fails; otherwise that
// failure is an error.
func (u Usage) CheckRoots(home func() (string, error), skipUnresolvedHome bool) error {
	seen := map[string]bool{}
	for i, a := range u.Accounts {
		key := fmt.Sprintf("usage.accounts.%d.root", i)
		root, err := a.ExpandedRoot(home)
		if err != nil {
			if skipUnresolvedHome {
				continue
			}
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
