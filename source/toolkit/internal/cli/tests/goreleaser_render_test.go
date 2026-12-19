package tests

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/goccy/go-yaml"
	"go.vipengele.org/update/goreleaser"

	"github.com/pedromvgomes/agentic-toolkit/internal/selfupdate"
)

// loadGoreleaserConfig parses a GoReleaser config into a generic map.
func loadGoreleaserConfig(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := yaml.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal GoReleaser config: %v", err)
	}
	return m
}

func TestGoreleaserBuildsWhatTheUpdaterSelects(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), "source", "toolkit", ".goreleaser.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	got := loadGoreleaserConfig(t, raw)

	out, err := goreleaser.Render(selfupdate.Config("v0.0.0"), goreleaser.Options{Main: "./cmd/agtk"})
	if err != nil {
		t.Fatal(err)
	}
	want := loadGoreleaserConfig(t, out)

	for _, key := range []string{"version", "project_name", "archives", "checksum"} {
		if !reflect.DeepEqual(got[key], want[key]) {
			t.Errorf(".goreleaser.yaml %s = %v, rendered %v", key, got[key], want[key])
		}
	}
	gotBuilds, _ := got["builds"].([]any)
	wantBuilds, _ := want["builds"].([]any)
	if len(gotBuilds) != 1 || len(wantBuilds) != 1 {
		t.Fatalf(".goreleaser.yaml has %d builds, rendered %d", len(gotBuilds), len(wantBuilds))
	}
	gotBuild, _ := gotBuilds[0].(map[string]any)
	wantBuild, _ := wantBuilds[0].(map[string]any)
	for key, value := range wantBuild {
		if !reflect.DeepEqual(gotBuild[key], value) {
			t.Errorf(".goreleaser.yaml builds[0].%s = %v, rendered %v", key, gotBuild[key], value)
		}
	}
	if _, ok := got["signs"]; ok {
		t.Error(".goreleaser.yaml signs; the release signs checksums.txt itself")
	}
}
