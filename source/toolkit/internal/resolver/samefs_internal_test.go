package resolver

import (
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
)

type comparableFS struct{ id int }

func (comparableFS) Open(string) (fs.File, error) { return nil, fs.ErrNotExist }

type uncomparableFS struct{ s []int }

func (uncomparableFS) Open(string) (fs.File, error) { return nil, fs.ErrNotExist }

// otherFS has a comparable type whose dynamic field can hold an
// uncomparable value, so comparing two of them panics.
type otherFS struct{ v any }

func (otherFS) Open(string) (fs.File, error) { return nil, fs.ErrNotExist }

func TestSameFSIsIdentityForReferencesAndEqualityForComparableValues(t *testing.T) {
	m := fstest.MapFS{}
	for name, tc := range map[string]struct {
		a, b fs.FS
		want bool
	}{
		"the same map":                    {m, m, true},
		"two maps":                        {m, fstest.MapFS{}, false},
		"equal comparable values":         {comparableFS{1}, comparableFS{1}, true},
		"different comparable values":     {comparableFS{1}, comparableFS{2}, false},
		"a nil filesystem":                {nil, m, false},
		"another nil filesystem":          {m, nil, false},
		"different types":                 {comparableFS{1}, m, false},
		"an uncomparable value":           {uncomparableFS{}, uncomparableFS{}, false},
		"a comparison that would panic":   {otherFS{[]int{1}}, otherFS{[]int{1}}, false},
		"equal values of a dynamic field": {otherFS{1}, otherFS{1}, true},
	} {
		if got := sameFS(tc.a, tc.b); got != tc.want {
			t.Errorf("%s: sameFS = %v, want %v", name, got, tc.want)
		}
	}
}

// A definition the parser left nil carries no platforms: allowlist, so it
// targets every platform.
func TestANilDefinitionTargetsEveryPlatform(t *testing.T) {
	for _, p := range definitions.AllPlatforms {
		if !targetsPlatform(nil, p) {
			t.Errorf("a nil definition does not target %s", p)
		}
	}
}
