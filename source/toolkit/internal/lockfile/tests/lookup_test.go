package tests

import (
	"errors"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
)

func TestLookupChoosesTheRowThatAnswersAReference(t *testing.T) {
	const one, two, marked = "https://h/o/one.git", "https://h/o/two.git", "https://h/o/marked.git"
	lock := &lockfile.Lockfile{Sources: []lockfile.ResolvedSource{
		{URL: one, Ref: "main", SHA: "1"},
		{URL: two, Ref: "v1", SHA: "2"},
		{URL: two, Ref: "v2", SHA: "3"},
		{URL: marked, Ref: "v1", SHA: "4"},
		{URL: marked, Ref: "main", SHA: "5", Default: true},
		{URL: marked, Ref: "v2", SHA: "6"},
	}}
	for name, tc := range map[string]struct {
		url, ref string
		wantSHA  string
		wantErr  error
	}{
		"no ref, only row":            {url: one, wantSHA: "1"},
		"no ref, two unmarked rows":   {url: two, wantErr: lockfile.ErrSeveralRefs},
		"no ref, marked row":          {url: marked, wantSHA: "5"},
		"exact ref":                   {url: two, ref: "v2", wantSHA: "3"},
		"exact ref beside the mark":   {url: marked, ref: "v2", wantSHA: "6"},
		"ref no row holds":            {url: one, ref: "v9", wantErr: lockfile.ErrNotPinned},
		"ref no row of several holds": {url: marked, ref: "v9", wantErr: lockfile.ErrNotPinned},
		"url no row holds":            {url: "https://h/o/none.git", wantErr: lockfile.ErrNotPinned},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := lock.Lookup(tc.url, tc.ref)
			if !errors.Is(err, tc.wantErr) || got.SHA != tc.wantSHA || (err == nil) != (tc.wantErr == nil) {
				t.Errorf("Lookup(%q, %q) = %+v, %v; want sha %q, error %v", tc.url, tc.ref, got, err, tc.wantSHA, tc.wantErr)
			}
			if err != nil && got != (lockfile.ResolvedSource{}) {
				t.Errorf("Lookup returned %+v beside an error", got)
			}
		})
	}
}

func TestLookupInNoLockfileIsNotPinned(t *testing.T) {
	var lock *lockfile.Lockfile
	if got, err := lock.Lookup("https://h/o/r.git", ""); !errors.Is(err, lockfile.ErrNotPinned) || got != (lockfile.ResolvedSource{}) {
		t.Errorf("Lookup = %+v, %v; want nothing and ErrNotPinned", got, err)
	}
}
