package tests

import (
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
)

func TestRemoteRefsLookupFollowsGitsOrder(t *testing.T) {
	refs := sourcestore.RemoteRefs{
		Tags:  []sourcestore.RemoteRef{{Name: "both"}, {Name: "tags/lit"}, {Name: "shadowed"}, {Name: "tags/shadowed"}},
		Heads: []sourcestore.RemoteRef{{Name: "both"}, {Name: "heads/lit"}, {Name: "main"}},
	}
	for _, tc := range []struct {
		ref, name  string
		branch, ok bool
	}{
		{"both", "both", false, true},
		{"refs/heads/both", "both", true, true},
		{"heads/both", "both", true, true},
		{"refs/tags/both", "both", false, true},
		{"tags/both", "both", false, true},
		{"main", "main", true, true},
		{"heads/lit", "heads/lit", true, true},
		{"tags/lit", "tags/lit", false, true},
		{"tags/shadowed", "shadowed", false, true},
		{"refs/heads/absent", "", false, false},
		{"refs/tags/main", "", false, false},
	} {
		name, branch, ok := refs.Lookup(tc.ref)
		if name != tc.name || branch != tc.branch || ok != tc.ok {
			t.Errorf("Lookup(%q) = %q, %v, %v; want %q, %v, %v", tc.ref, name, branch, ok, tc.name, tc.branch, tc.ok)
		}
	}
}
