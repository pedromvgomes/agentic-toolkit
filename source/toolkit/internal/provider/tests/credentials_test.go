package tests

import (
	"os"
	"testing"

	agentic "go.pedromvgomes.dev/agentic-driver"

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

func TestARunGetsNoOtherProvidersCredential(t *testing.T) {
	own := map[string][]string{
		"claudecode": {"CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_CUSTOM_HEADERS"},
		"codex":      {"OPENAI_API_KEY", "CODEX_API_KEY", "CODEX_ACCESS_TOKEN"},
	}
	for _, name := range provider.Names {
		t.Run(name, func(t *testing.T) {
			p, err := provider.New(name)
			if err != nil {
				t.Fatal(err)
			}
			inv, err := p.StreamCommand(agentic.Request{Prompt: "x"})
			if err != nil {
				t.Fatal(err)
			}
			for _, other := range provider.Names {
				for _, variable := range own[other] {
					value, set := inv.Env[variable]
					if blanked := set && value == ""; blanked != (other != name) {
						t.Errorf("%s: blanked = %v in a %s run", variable, blanked, name)
					}
				}
			}
		})
	}
}
