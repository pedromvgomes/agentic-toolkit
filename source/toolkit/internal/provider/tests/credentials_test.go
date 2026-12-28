package tests

import (
	"os"
	"slices"
	"testing"

	agentic "go.pedromvgomes.dev/agentic-driver"

	"github.com/pedromvgomes/agentic-toolkit/internal/cloudinit"
	"github.com/pedromvgomes/agentic-toolkit/internal/provider"
)

func TestWithheldCredentialsAreGone(t *testing.T) {
	names := []string{"GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN", cloudinit.EnvSigningKey, "AGTK_CODE_REVIEW_RELAY"}
	for _, name := range names {
		t.Setenv(name, "decoy")
	}
	t.Setenv("ANTHROPIC_API_KEY", "decoy")

	provider.WithholdCredentials()
	for _, name := range names {
		if _, set := os.LookupEnv(name); set {
			t.Errorf("%s is still set", name)
		}
	}
	if os.Getenv("ANTHROPIC_API_KEY") == "" {
		t.Error("the provider's own credential was withheld from it")
	}
}

// codex hands its commands its whole environment, credentials included, unless
// all three are set: either of the last two alone brings the rest back.
func TestACodexRunHidesItsEnvironmentFromItsCommands(t *testing.T) {
	p, err := provider.New("codex", provider.Session{})
	if err != nil {
		t.Fatal(err)
	}
	inv, err := p.StreamCommand(agentic.Request{Prompt: "x"})
	if err != nil {
		t.Fatal(err)
	}
	for _, setting := range []string{`shell_environment_policy.inherit="core"`, "features.shell_snapshot=false", "allow_login_shell=false"} {
		if i := slices.Index(inv.Args, setting); i < 1 || inv.Args[i-1] != "-c" {
			t.Errorf("the run is not started with -c %s: %q", setting, inv.Args)
		}
	}
}
