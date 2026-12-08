package stack_test

import (
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

func TestBumpCatalogIsAForwardSlashRelativePath(t *testing.T) {
	cases := []struct {
		name    string
		catalog string
		ok      bool
	}{
		{"nested relative", "source/catalog", true},
		{"backslash separator", `source\\catalog`, false},
		{"parent escape", "../x", false},
		{"absolute", "/abs", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte("bump:\n  catalog: '" + tc.catalog + "'\n")
			_, err := stack.ParseEntryManifestBytes(".agentic-toolkit/manifest.yaml", raw)
			if tc.ok && err != nil {
				t.Fatalf("catalog %q rejected: %v", tc.catalog, err)
			}
			if !tc.ok && err == nil {
				t.Fatalf("catalog %q accepted", tc.catalog)
			}
		})
	}
}
