package cli

import (
	"strings"
	"testing"
)

// The scaffold opens by naming the file it is, so a reader who finds it
// without context knows it is the entry manifest.
func TestTheScaffoldNamesItselfAsTheEntryManifest(t *testing.T) {
	for _, stackURL := range []string{"", "github.com/o/r.git/stacks/default.yaml@main"} {
		got := scaffold(stackURL)
		if want := "# " + ConfigFileName + " — entry manifest for this repo.\n"; !strings.HasPrefix(got, want) {
			t.Errorf("scaffold(%q) does not open with %q:\n%s", stackURL, want, got)
		}
	}
}
