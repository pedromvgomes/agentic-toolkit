package gitenv

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestWithoutDropsWhatLocatesARepositoryAndKeepsSettings(t *testing.T) {
	in := []string{
		"PATH=/bin", "GIT_DIR=/r/.git", "GIT_WORK_TREE=/r", "GIT_INDEX_FILE=/r/i",
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=a.b", "GIT_CONFIG_VALUE_0=c", "GIT_CONFIG_PARAMETERS='a.b=c'",
		"GIT_DIRECTORY=kept",
	}
	want := []string{
		"PATH=/bin",
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=a.b", "GIT_CONFIG_VALUE_0=c", "GIT_CONFIG_PARAMETERS='a.b=c'",
		"GIT_DIRECTORY=kept",
	}
	given := slices.Clone(in)
	if got := Without(in); !slices.Equal(got, want) {
		t.Errorf("Without = %q, want %q", got, want)
	}
	if !slices.Equal(in, given) {
		t.Errorf("Without changed its argument to %q", in)
	}
}

func TestUnsetRemovesEveryLocatingVariable(t *testing.T) {
	for _, name := range Locating {
		t.Setenv(name, "x")
	}
	t.Setenv("GIT_CONFIG_COUNT", "0")

	Unset()

	for _, name := range Locating {
		if v, ok := os.LookupEnv(name); ok {
			t.Errorf("%s = %q, want unset", name, v)
		}
	}
	if v := os.Getenv("GIT_CONFIG_COUNT"); v != "0" {
		t.Errorf("GIT_CONFIG_COUNT = %q, want it kept", v)
	}
}

// Every variable git calls local to a repository is located here, or is one of
// the two that carry settings.
func TestLocatingCoversGitsLocalVariables(t *testing.T) {
	out, err := exec.Command("git", "rev-parse", "--local-env-vars").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range strings.Fields(string(out)) {
		carriesSettings := name == "GIT_CONFIG_COUNT" || name == "GIT_CONFIG_PARAMETERS"
		if slices.Contains(Locating, name) == carriesSettings {
			t.Errorf("%s is wrongly listed or left out", name)
		}
	}
}
