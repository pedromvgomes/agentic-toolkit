package sourceref

import (
	"testing"

	yaml "github.com/goccy/go-yaml"
)

// A source is written in short, with its ref after the last '@', or as a mapping, and
// both read alike.
func TestASourceReadsAlikeInShortAndAsAMapping(t *testing.T) {
	for src, want := range map[string]Source{
		"github.com/o/r@main":              {URL: "github.com/o/r", Ref: "main"},
		"github.com/o/r":                   {URL: "github.com/o/r"},
		"git@github.com:o/r@v1":            {URL: "git@github.com:o/r", Ref: "v1"},
		"{url: github.com/o/r, ref: main}": {URL: "github.com/o/r", Ref: "main"},
	} {
		var got Source
		if err := yaml.Unmarshal([]byte(src), &got); err != nil || got != want {
			t.Errorf("%s reads as %+v, %v; want %+v", src, got, err, want)
		}
	}
}

func TestASourceWithNoURLIsRefused(t *testing.T) {
	for _, src := range []string{`"@main"`, `""`, "[a, b]"} {
		var got Source
		if err := yaml.Unmarshal([]byte(src), &got); err == nil {
			t.Errorf("%s reads as %+v", src, got)
		}
	}
}
