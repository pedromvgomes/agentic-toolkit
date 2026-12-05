package cli

import (
	"strings"
	"testing"

	"go.vipengele.org/cli/spec"
)

func envWith(vars map[string]string) *spec.Env {
	return &spec.Env{
		LookupEnv: func(k string) (string, bool) {
			v, ok := vars[k]
			return v, ok
		},
	}
}

func TestHomeOfReturnsTheHomeTheEnvironmentNames(t *testing.T) {
	home, err := homeOf(envWith(map[string]string{"HOME": "/home/someone"}))()
	if err != nil || home != "/home/someone" {
		t.Errorf("homeOf = %q, %v; want /home/someone", home, err)
	}
}

func TestHomeOfFailsForAnUnsetOrEmptyHome(t *testing.T) {
	for name, vars := range map[string]map[string]string{
		"unset": {},
		"empty": {"HOME": ""},
	} {
		home, err := homeOf(envWith(vars))()
		if err == nil || !strings.Contains(err.Error(), "HOME") || home != "" {
			t.Errorf("%s HOME: homeOf = %q, %v; want an error naming HOME", name, home, err)
		}
	}
}
