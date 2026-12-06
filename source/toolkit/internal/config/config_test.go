package config

import (
	"errors"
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
