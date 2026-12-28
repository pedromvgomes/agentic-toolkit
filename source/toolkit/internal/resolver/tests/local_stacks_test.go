package tests

import (
	"maps"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

func TestLocalStacksFollowsExtendsBetweenLocalFiles(t *testing.T) {
	files := map[string]string{
		"stacks/a.yaml":      "extends: [./deep/b.yaml, https://example.com/o/r.git/s.yaml@v1, ./broken.yaml]\n",
		"stacks/deep/b.yaml": "extends: [./../a.yaml, ./c.yaml]\n",
		"stacks/deep/c.yaml": "skills: [c]\n",
		"stacks/broken.yaml": "nonsense: true\n",
	}
	fsys := fstest.MapFS{"stacks/unused.yaml": {Data: []byte("skills: [u]\n")}}
	for name, body := range files {
		fsys[name] = &fstest.MapFile{Data: []byte(body)}
	}
	for _, tc := range []struct{ from, ref string }{{"", "./stacks/a.yaml"}, {"stacks/entry.yaml", "./a.yaml"}} {
		got := resolver.LocalStacks([]stack.ExtendsRef{
			{Kind: stack.RefPath, Path: "./absent.yaml"},
			{Kind: stack.RefPath, Path: tc.ref},
		}, tc.from, fsys)
		if len(got) != len(files) {
			t.Errorf("from %q: found %v, want %v", tc.from, slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(files)))
		}
		for name, body := range files {
			if string(got[name]) != body {
				t.Errorf("from %q: %s = %q, want %q", tc.from, name, got[name], body)
			}
		}
	}
}
