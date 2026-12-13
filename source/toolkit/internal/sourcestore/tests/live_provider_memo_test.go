package tests

import (
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/sourceref"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
)

// One provider resolves a ref once: a branch that moves between two Provide
// calls of the same ref, through the whole repository or a sub-path of it,
// still reads at the commit the first call saw.
func TestLiveProvider_ARefMovedMidRunKeepsItsFirstCommit(t *testing.T) {
	url, first := fixtureRepo(t, map[string]string{"skills/foo/SKILL.md": "first foo"})
	provider := sourcestore.NewLiveProvider(sourcestore.NewCache(t.TempDir()))

	if _, rr, err := provider.Provide(sourceref.Source{URL: url, Ref: "main"}); err != nil || rr.SHA != first {
		t.Fatalf("first Provide = %+v, %v; want SHA %s", rr, err, first)
	}
	moved := commitSecond(t, strings.TrimPrefix(url, "file://"), map[string]string{"skills/foo/SKILL.md": "moved foo"})
	if moved == first {
		t.Fatal("fixture did not move main")
	}

	for _, s := range []sourceref.Source{
		{URL: url, Ref: "main"},
		{URL: url + "/skills/foo", Ref: "main"},
		{URL: url},
	} {
		fsys, rr, err := provider.Provide(s)
		if err != nil {
			t.Fatalf("Provide %+v: %v", s, err)
		}
		if rr.SHA != first || rr.Ref != "main" {
			t.Errorf("Provide %+v = %+v, want main at %s", s, rr, first)
		}
		name := "skills/foo/SKILL.md"
		if strings.HasSuffix(s.URL, "/skills/foo") {
			name = "SKILL.md"
		}
		if got := readFSFile(t, fsys, name); got != "first foo" {
			t.Errorf("Provide %+v read %q, want the first commit's content", s, got)
		}
	}

	fresh := sourcestore.NewLiveProvider(sourcestore.NewCache(t.TempDir()))
	if _, rr, err := fresh.Provide(sourceref.Source{URL: url, Ref: "main"}); err != nil || rr.SHA != moved {
		t.Errorf("a new provider = %+v, %v; want the moved commit %s", rr, err, moved)
	}
}

// ProvideLive on a lock-first provider resolves one ref once in a run too.
func TestLockFirstProvider_ProvideLiveKeepsItsFirstCommitInARun(t *testing.T) {
	provider, url, _, head := lockFirstFixture(t)

	if _, rr, err := provider.ProvideLive(sourceref.Source{URL: url, Ref: "main"}); err != nil || rr.SHA != head || !rr.Live {
		t.Fatalf("first ProvideLive = %+v, %v; want live at %s", rr, err, head)
	}
	commitSecond(t, strings.TrimPrefix(url, "file://"), map[string]string{"skills/foo/SKILL.md": "third foo"})
	if _, rr, err := provider.ProvideLive(sourceref.Source{URL: url, Ref: "main"}); err != nil || rr.SHA != head || !rr.Live {
		t.Errorf("second ProvideLive = %+v, %v; want live at %s", rr, err, head)
	}
}
