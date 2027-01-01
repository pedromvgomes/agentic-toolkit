package tests

import (
	"strings"
	"testing"

	"go.pedromvgomes.dev/agentic-toolkit/backlog"
)

func TestParseItemReadsARepositoryAndANumber(t *testing.T) {
	repo, number, err := backlog.ParseItem("octo-org/wid.gets_2#70")
	if repo != "octo-org/wid.gets_2" || number != 70 || err != nil {
		t.Errorf("ParseItem = %q, %d, %v", repo, number, err)
	}
}

func TestParseItemRefusesWhatNamesNoItem(t *testing.T) {
	for _, s := range []string{
		"", "o/r", "o#7", "/r#7", "o/#7", "o/r/x#7", "o/.#7", "o/..#7", "-o/r#7", "o-/r#7", "o/r?x#7", "o/r%2f#7", "o/r\n#7",
		"o/r#", "o/r#0", "o/r#07", "o/r#-7", "o/r#+7", "o/r#7 ", "o/r#7#8", "o/r#99999999999999999999",
	} {
		if repo, number, err := backlog.ParseItem(s); err == nil || repo != "" || number != 0 {
			t.Errorf("ParseItem(%q) = %q, %d, %v, want a refusal and no item", s, repo, number, err)
		}
	}
}

func TestParseRepoRefusesWithNoRepository(t *testing.T) {
	if repo, err := backlog.ParseRepo("o"); err == nil || repo != "" {
		t.Errorf("ParseRepo = %q, %v, want a refusal and no repository", repo, err)
	}
}

func TestCheckAppSlugAcceptsOnlyASlug(t *testing.T) {
	for s, ok := range map[string]bool{
		"factory": true, "My-App2": true, "a": true,
		"": false, "factory[bot]": false, "-a": false, "a-": false, "a/b": false, "a b": false, "a\n": false,
	} {
		if err := backlog.CheckAppSlug(s); (err == nil) != ok {
			t.Errorf("CheckAppSlug(%q) = %v, want accepted %t", s, err, ok)
		}
	}
}

func TestCheckSHA256AcceptsOnly64LowerCaseHexDigits(t *testing.T) {
	hash := hashOf(trustedBody)
	for s, ok := range map[string]bool{
		hash: true, "": false, hash[1:]: false, hash + "0": false, strings.ToUpper(hash): false, hash + "\n": false,
	} {
		if err := backlog.CheckSHA256(s); (err == nil) != ok {
			t.Errorf("CheckSHA256(%q) = %v, want accepted %t", s, err, ok)
		}
	}
}
