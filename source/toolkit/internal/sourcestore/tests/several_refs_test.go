package tests

import (
	"errors"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourceref"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
)

func TestAReferenceNamingNoRefToSeveralPinsSaysSo(t *testing.T) {
	sha := strings.Repeat("a", 40)
	lock := &lockfile.Lockfile{Sources: []lockfile.ResolvedSource{
		{URL: "https://h/o/r.git", Ref: "main", SHA: sha}, {URL: "https://h/o/r.git", Ref: "v1", SHA: sha},
	}}
	cache := sourcestore.NewCache(t.TempDir())
	src := sourceref.Source{URL: "https://h/o/r.git"}
	const want = "the repository is pinned at several refs and the reference names none (run `agtk lock`): https://h/o/r.git@"

	for name, provide := range map[string]func() error{
		"frozen": func() error { _, _, err := sourcestore.NewFrozenProvider(cache, lock).Provide(src); return err },
		"cache only": func() error {
			_, _, err := sourcestore.NewCacheOnlyProvider(cache, lock).Provide(src)
			return err
		},
	} {
		if err := provide(); !errors.Is(err, lockfile.ErrSeveralRefs) || err.Error() != want {
			t.Errorf("%s: Provide = %v, want %q", name, err, want)
		}
	}
}
