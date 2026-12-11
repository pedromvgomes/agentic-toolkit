package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	vconfig "go.vipengele.org/config"
)

func TestValidateAcceptsACheckIntervalOfExactlyTheMinimum(t *testing.T) {
	c := Default()
	c.AutoUpdate.CheckInterval = MinCheckInterval
	if err := c.Validate(); err != nil {
		t.Errorf("a check interval of %v was refused: %v", MinCheckInterval, err)
	}
}

func TestValidateRejectsACheckIntervalUnderTheMinimumNamingTheKey(t *testing.T) {
	c := Default()
	c.AutoUpdate.CheckInterval = MinCheckInterval - time.Second
	var fe *vconfig.FieldError
	if err := c.Validate(); !errors.As(err, &fe) || fe.Key != "auto_update.check_interval" {
		t.Errorf("a check interval of %v gave %v, want a field error on auto_update.check_interval", c.AutoUpdate.CheckInterval, err)
	}
}

func validAccount(root string) Account {
	return Account{
		Harness:          HarnessClaudeCode,
		Root:             root,
		AccountUUID:      "a",
		OrganizationUUID: "o",
		UserEmail:        "me@example.com",
	}
}

func accountsKey(t *testing.T, accounts ...Account) string {
	t.Helper()
	c := Default()
	c.Usage.Accounts = accounts
	var fe *vconfig.FieldError
	if err := c.Validate(); err != nil {
		t.Fatalf("Validate rejected usage accounts: %v", err)
	}
	if err := c.Usage.CheckRoots(os.UserHomeDir); !errors.As(err, &fe) {
		t.Fatalf("got %v, want a field error", err)
	}
	return fe.Key
}

func TestCheckRootsRejectsAnAccountWithAnUnknownHarnessNamingTheKey(t *testing.T) {
	a := validAccount("/x")
	a.Harness = "codex"
	if got := accountsKey(t, a); got != "usage.accounts.0.harness" {
		t.Errorf("key = %q", got)
	}
}

func TestCheckRootsRejectsAnAccountRootThatIsNotAbsoluteNamingTheKey(t *testing.T) {
	if got := accountsKey(t, validAccount("/x"), validAccount("relative/dir")); got != "usage.accounts.1.root" {
		t.Errorf("key = %q", got)
	}
}

func TestCheckRootsRejectsTwoAccountsForOneRootAfterTildeExpansion(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if got := accountsKey(t, validAccount("~/.claude"), validAccount(home+"/.claude")); got != "usage.accounts.1.root" {
		t.Errorf("key = %q", got)
	}
}

func TestValidateAcceptsAccountsOnDistinctAbsoluteRoots(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	c := Default()
	c.Usage.Accounts = []Account{validAccount("~/.claude"), validAccount("/work/.claude")}
	if err := c.Validate(); err != nil {
		t.Errorf("valid accounts refused: %v", err)
	}
	if err := c.Usage.CheckRoots(os.UserHomeDir); err != nil {
		t.Errorf("valid accounts refused by CheckRoots: %v", err)
	}
}

func TestAccountsRoundTripThroughTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	body := "usage:\n  accounts:\n    - harness: claude-code\n      root: ~/.claude\n      account_uuid: a\n      organization_uuid: o\n      user_email: me@example.com\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := vconfig.Load(Default(), vconfig.File(path))
	if err != nil {
		t.Fatal(err)
	}
	want := validAccount("~/.claude")
	if got := res.Value().Usage.Accounts; len(got) != 1 || got[0] != want {
		t.Errorf("accounts = %+v, want [%+v]", got, want)
	}
}

func TestValidateLoadsATildeRootWhenHomeCannotBeDetermined(t *testing.T) {
	t.Setenv("HOME", "")
	c := Default()
	c.Usage.Accounts = []Account{validAccount("~/.claude-work"), validAccount("/work/.claude")}
	if err := c.Validate(); err != nil {
		t.Errorf("a ~ root failed the load without HOME: %v", err)
	}
	if err := c.Usage.CheckRoots(os.UserHomeDir); err == nil {
		t.Error("CheckRoots with an unresolvable home accepted a ~ root")
	}
}

func TestCheckRootsRejectsRootsThatCollideUnderTheGivenHome(t *testing.T) {
	u := Usage{Accounts: []Account{validAccount("~/.claude"), validAccount("/h/.claude")}}
	home := func() (string, error) { return "/h", nil }
	if err := u.CheckRoots(home); err == nil {
		t.Error("two roots for /h/.claude accepted")
	}
}

func TestTheDefaultRequestTimeoutIsTenSeconds(t *testing.T) {
	if got := Default().Usage.RequestTimeout; got != 10*time.Second {
		t.Errorf("default request timeout = %v, want 10s", got)
	}
	if err := Default().Validate(); err != nil {
		t.Errorf("the default configuration is invalid: %v", err)
	}
}

func TestValidateRejectsARequestTimeoutThatIsNotPositiveNamingTheKey(t *testing.T) {
	for _, d := range []time.Duration{0, -time.Second} {
		c := Default()
		c.Usage.RequestTimeout = d
		var fe *vconfig.FieldError
		if err := c.Validate(); !errors.As(err, &fe) || fe.Key != "usage.request_timeout" {
			t.Errorf("a request timeout of %v gave %v, want a field error on usage.request_timeout", d, err)
		}
	}
}

func TestARequestTimeoutRoundTripsThroughTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("usage:\n  request_timeout: 200ms\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := vconfig.Load(Default(), vconfig.File(path))
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Value().Usage.RequestTimeout; got != 200*time.Millisecond {
		t.Errorf("request timeout = %v, want 200ms", got)
	}
}
