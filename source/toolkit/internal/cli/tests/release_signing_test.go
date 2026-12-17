package tests

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
)

type toleoModule struct {
	Path         string `yaml:"path"`
	Language     string `yaml:"language"`
	TagPrefix    string `yaml:"tag_prefix"`
	Distribution string `yaml:"distribution"`
}

type toleoConfig struct {
	Modules []toleoModule `yaml:"modules"`
}

type goreleaserSigns struct {
	Signs []map[string]any `yaml:"signs"`
}

func loadToleoConfig(t *testing.T) toleoConfig {
	t.Helper()
	raw := readFile(t, filepath.Join(repoRoot(t), ".toleo.yaml"))
	var cfg toleoConfig
	if err := yaml.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatalf("unmarshal .toleo.yaml: %v", err)
	}
	return cfg
}

func TestToleo_ReleasesTheToolkitModuleAsAssetsUnderBareVersionTags(t *testing.T) {
	cfg := loadToleoConfig(t)
	if len(cfg.Modules) != 1 {
		t.Fatalf(".toleo.yaml lists %d modules, want 1: %+v", len(cfg.Modules), cfg.Modules)
	}
	want := toleoModule{Path: "source/toolkit", Language: "go", TagPrefix: "", Distribution: "assets"}
	if got := cfg.Modules[0]; got != want {
		t.Errorf("module = %+v, want %+v", got, want)
	}
}

func TestToleoBuild_RunsGoreleaserWithoutPublishingFromTheModuleDirectory(t *testing.T) {
	raw := readFile(t, filepath.Join(repoRoot(t), ".github", "workflows", "toleo-build.yml"))
	for _, want := range []string{
		"goreleaser/goreleaser-action@",
		"args: release --clean --skip=publish",
		"workdir: source/toolkit",
		"go-version-file: source/toolkit/go.mod",
		"dist=source/toolkit/dist",
		"${dist}/checksums.txt",
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("toleo-build.yml does not contain %q", want)
		}
	}
}

// The checksum signature is made by the ship stage, so a goreleaser `signs` block would
// sign a second time and attach a file the release already has.
func TestGoreleaser_HasNoSignsBlock(t *testing.T) {
	raw := readFile(t, filepath.Join(repoRoot(t), "source", "toolkit", ".goreleaser.yaml"))
	var cfg goreleaserSigns
	if err := yaml.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatalf("unmarshal .goreleaser.yaml: %v", err)
	}
	if len(cfg.Signs) != 0 {
		t.Errorf(".goreleaser.yaml has a signs block: %+v", cfg.Signs)
	}
}
