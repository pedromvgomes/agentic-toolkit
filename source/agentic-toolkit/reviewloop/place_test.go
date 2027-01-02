package reviewloop

import "testing"

func TestOnlyALedgersPathIsAStatePath(t *testing.T) {
	if got := StatePath("feat/x"); got != "loops/feat/x/pr.json" || !IsStatePath(got) {
		t.Errorf("the ledger of feat/x is at %s", got)
	}
	for _, path := range []string{"README.md", "loops/feat/x/other.json", "other/feat/pr.json"} {
		if IsStatePath(path) {
			t.Errorf("%s is taken for a ledger", path)
		}
	}
}
