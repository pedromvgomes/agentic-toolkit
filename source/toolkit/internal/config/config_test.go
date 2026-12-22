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

func TestValidateRejectsARequestTimeoutAboveTheCeilingAndAcceptsItAtTheCeiling(t *testing.T) {
	c := Default()
	c.Usage.RequestTimeout = MaxRequestTimeout
	if err := c.Validate(); err != nil {
		t.Errorf("a request timeout of %v: %v", MaxRequestTimeout, err)
	}
	for _, d := range []time.Duration{MaxRequestTimeout + 1, time.Duration(1<<63 - 1)} {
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

func TestTheDefaultOutboxBoundIs32MiB(t *testing.T) {
	if got := Default().Usage.OutboxMaxBytes; got != 32<<20 {
		t.Errorf("default outbox bound = %d, want %d", got, 32<<20)
	}
}

func TestValidateAcceptsAnOutboxBoundOfZero(t *testing.T) {
	c := Default()
	c.Usage.OutboxMaxBytes = 0
	if err := c.Validate(); err != nil {
		t.Errorf("an outbox bound of 0 was refused: %v", err)
	}
}

func TestValidateRejectsANegativeOutboxBoundNamingTheKey(t *testing.T) {
	c := Default()
	c.Usage.OutboxMaxBytes = -1
	var fe *vconfig.FieldError
	if err := c.Validate(); !errors.As(err, &fe) || fe.Key != "usage.outbox_max_bytes" {
		t.Errorf("an outbox bound of -1 gave %v, want a field error on usage.outbox_max_bytes", err)
	}
}

func TestAnOutboxBoundRoundTripsThroughTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("usage:\n  outbox_max_bytes: 4096\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := vconfig.Load(Default(), vconfig.File(path))
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Value().Usage.OutboxMaxBytes; got != 4096 {
		t.Errorf("outbox bound = %d, want 4096", got)
	}
}

func TestTheDefaultCollectorPortIs43180(t *testing.T) {
	if got := Default().Usage.CollectorPort; got != 43180 {
		t.Errorf("default collector port = %d, want 43180", got)
	}
}

func TestValidateAcceptsTheCollectorPortBounds(t *testing.T) {
	for _, port := range []int{1, 65535} {
		c := Default()
		c.Usage.CollectorPort = port
		if err := c.Validate(); err != nil {
			t.Errorf("collector port %d was refused: %v", port, err)
		}
	}
}

func TestValidateRejectsACollectorPortOutOfRangeNamingTheKey(t *testing.T) {
	for _, port := range []int{0, 65536, -1} {
		c := Default()
		c.Usage.CollectorPort = port
		var fe *vconfig.FieldError
		if err := c.Validate(); !errors.As(err, &fe) || fe.Key != "usage.collector_port" {
			t.Errorf("collector port %d gave %v, want a field error on usage.collector_port", port, err)
		}
	}
}
