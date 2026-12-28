package curator

import (
	"slices"
	"testing"

	"go.pedromvgomes.dev/agentic-driver"

	"github.com/pedromvgomes/agentic-toolkit/internal/provider"
	"github.com/pedromvgomes/agentic-toolkit/internal/usagetoken"
)

// withoutDeny hides the wrapped provider's Disallower: embedding the interface
// exposes only what agentic.Provider itself declares.
type withoutDeny struct{ agentic.Provider }

func TestDisallowRefusesARealRunOnAProviderThatCannotDeny(t *testing.T) {
	p, err := newProvider("claudecode", provider.Session{})
	if err != nil {
		t.Fatalf("newProvider: %v", err)
	}

	if _, ok := p.(agentic.Disallower); !ok {
		t.Fatal("the fixture provider can deny tools, so it proves nothing about one that cannot")
	}
	if _, err := disallow(withoutDeny{p}, false); err == nil {
		t.Error("a real run on a provider that cannot deny tools was allowed")
	}
	if got, err := disallow(withoutDeny{p}, true); err != nil || got != nil {
		t.Errorf("disallow(dry run) = %v, %v; a preview proceeds without a deny list", got, err)
	}
	files, err := usagetoken.DenyTools()
	if err != nil {
		t.Fatal(err)
	}
	want := append(slices.Clone(disallowedDelegationTools), files...)
	if got, err := disallow(p, false); err != nil || !slices.Equal(got, want) {
		t.Errorf("disallow = %v, %v; want the delegation tools and the usage state directory %v", got, err, want)
	}
}

func TestDisallowFailsWhenTheUsageStateDirectoryCannotBeLocated(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", "")
	p, err := newProvider("claudecode", provider.Session{})
	if err != nil {
		t.Fatalf("newProvider: %v", err)
	}
	if got, err := disallow(p, false); err == nil {
		t.Errorf("disallow = %v, want an error: a run denied nothing would leave the token file readable", got)
	}
}
