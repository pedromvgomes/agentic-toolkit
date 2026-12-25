package tests

import (
	"os"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/cloudinit"
	"github.com/pedromvgomes/agentic-toolkit/internal/provider"
)

func TestWithheldCredentialsComeBackAsTheyWere(t *testing.T) {
	names := []string{"GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN", cloudinit.EnvSigningKey}
	for _, name := range names {
		t.Setenv(name, "decoy-"+name)
	}
	t.Setenv("ANTHROPIC_API_KEY", "decoy")

	restore := provider.WithholdCredentials()
	for _, name := range names {
		if _, set := os.LookupEnv(name); set {
			t.Errorf("%s is still set", name)
		}
	}
	if os.Getenv("ANTHROPIC_API_KEY") == "" {
		t.Error("the provider's own credential was withheld from it")
	}
	restore()
	for _, name := range names {
		if got := os.Getenv(name); got != "decoy-"+name {
			t.Errorf("%s came back as %q", name, got)
		}
	}
}

func TestAnUnsetCredentialStaysUnset(t *testing.T) {
	t.Setenv("GH_TOKEN", "")
	_ = os.Unsetenv("GH_TOKEN")
	provider.WithholdCredentials()()
	if _, set := os.LookupEnv("GH_TOKEN"); set {
		t.Error("a variable nobody set came back set")
	}
}
