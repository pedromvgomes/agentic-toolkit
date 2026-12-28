package sourcestore

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestScratchDirOfAnUnusableRootReturnsNoDirectory(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	dir, err := NewCache(file).scratchDir()
	if err == nil || dir != "" {
		t.Errorf("scratchDir = %q, %v; want no directory and an error", dir, err)
	}
}

func TestGitResolveRefOfAnOptionShapedURLReturnsNothing(t *testing.T) {
	sha, ref, name, err := gitResolveRef(t.Context(), "--upload-pack=x", "")
	if err == nil || sha != "" || ref != "" || name != "" {
		t.Errorf("gitResolveRef = %q, %q, %q, %v; want nothing and an error", sha, ref, name, err)
	}
}

func TestGitDeadlinesTakeOnlyPositiveDurations(t *testing.T) {
	for name, tc := range map[string]struct {
		env  string
		read func() time.Duration
		def  time.Duration
	}{
		"probe": {GitTimeoutEnv, gitTimeout, defaultGitTimeout},
		"fetch": {GitFetchTimeoutEnv, gitFetchTimeout, defaultGitFetchTimeout},
	} {
		for env, want := range map[string]time.Duration{"1ns": time.Nanosecond, "0s": tc.def, "-1s": tc.def, "soon": tc.def, "": tc.def} {
			t.Setenv(tc.env, env)
			if got := tc.read(); got != want {
				t.Errorf("%s deadline with %q = %v, want %v", name, env, got, want)
			}
		}
	}
}

func TestParseRemoteRefsSortsByName(t *testing.T) {
	var lines []string
	var wantTags, wantHeads []string
	for i := 30; i > 0; i-- {
		sha := fmt.Sprintf("%040d", i)
		lines = append(lines,
			sha+"\trefs/tags/v"+fmt.Sprintf("%02d", i),
			sha+"\trefs/heads/b"+fmt.Sprintf("%02d", i))
		wantTags = append(wantTags, "v"+fmt.Sprintf("%02d", i))
		wantHeads = append(wantHeads, "b"+fmt.Sprintf("%02d", i))
	}
	slices.Sort(wantTags)
	slices.Sort(wantHeads)

	refs := parseRemoteRefs(strings.Join(lines, "\n"))
	var tags, heads []string
	for _, r := range refs.Tags {
		tags = append(tags, r.Name)
	}
	for _, r := range refs.Heads {
		heads = append(heads, r.Name)
	}
	if !slices.Equal(tags, wantTags) || !slices.Equal(heads, wantHeads) {
		t.Errorf("tags = %v, heads = %v; want both sorted by name", tags, heads)
	}
}
