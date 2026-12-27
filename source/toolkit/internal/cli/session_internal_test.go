package cli

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"go.vipengele.org/cli/spec"
)

func TestCollectorPortIsZeroBesideAConfigThatDoesNotLoad(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "agentic-toolkit", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(config), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte("usage: ["), 0o600); err != nil {
		t.Fatal(err)
	}
	inv := &spec.Invocation{Env: envWith(map[string]string{"HOME": dir, "XDG_CONFIG_HOME": dir})}

	port, err := collectorPort(context.Background(), inv)
	if err == nil || port != 0 {
		t.Errorf("collectorPort = %d, %v; want 0 and an error", port, err)
	}
}
