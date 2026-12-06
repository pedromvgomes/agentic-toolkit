package selfupdate_test

import (
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/selfupdate"
)

func TestReleaseVersionPrefixesOnlyABareSemver(t *testing.T) {
	for in, want := range map[string]string{
		"":                        "",
		"dev":                     "dev",
		"v1.2.3":                  "v1.2.3",
		"1.2.3":                   "v1.2.3",
		"1.2.3-rc.1":              "v1.2.3-rc.1",
		"v1.2.3-rc.1":             "v1.2.3-rc.1",
		"v0.7.0-3-gabc1234":       "dev",
		"v0.7.0-3-gabc1234-dirty": "dev",
		"v0.7.0-dirty":            "dev",
		"1a2b3c4":                 "dev",
		"1a2b3c4-dirty":           "dev",
		"1.2.3-dirty+x":           "dev",
	} {
		if got := selfupdate.ReleaseVersion(in); got != want {
			t.Errorf("ReleaseVersion(%q) = %q, want %q", in, got, want)
		}
	}
}
