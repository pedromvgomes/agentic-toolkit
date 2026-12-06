package bump

import (
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
)

func TestOriginOfReadsTheHostTheWayGitDoes(t *testing.T) {
	for _, tc := range []struct {
		url    string
		want   string
		wantOK bool
	}{
		{"ssh://git@github.com/o/r.git", "ssh://github.com", true},
		{"git@github.com:o/r.git", "ssh://github.com", true},
		{"https://GitHub.com:443/o/r.git", "https://github.com", true},
		{"github.com/o/r.git", "https://github.com", true},
		{"github.com:8443/o/r.git", "https://github.com", true},
		{"file:///tmp/r", "file:///tmp/r", true},
		{"evil.example:x@github.com/o/r.git/stacks/s.yaml", "ssh://evil.example", true},
		{"https://evil.example#@github.com/o/r.git", "", false},
		{"https://evil.example?@github.com/o/r.git", "", false},
		{"https://evil.example\\@github.com/o/r.git", "", false},
		{"https://evil.example @github.com/o/r.git", "", false},
		{" git@github.com:o/r.git", "", false},
		{"https://@github.com/o/r.git", "https://github.com", true},
		{"git@github.com:repo", "ssh://github.com", true},
		{"https://[::1]:8443/o/r.git", "https://::1", true},
		{"https://%zz/o/r.git", "", false},
		{"https://a%2Eb/o/r.git", "", false},
		{"https://host:port/o/r.git", "", false},
		{"git@github.com/o/r.git", "", false},
		{"a@:x", "", false},
	} {
		got, ok := originOf(tc.url)
		if got != tc.want || ok != tc.wantOK {
			t.Errorf("originOf(%q) = %q, %v; want %q, %v", tc.url, got, ok, tc.want, tc.wantOK)
		}
	}
}

func TestPinnedOriginIsTheRepositoryOfALockRow(t *testing.T) {
	p := &Provider{rows: map[srcKey]lockfile.ResolvedSource{
		{URL: "ssh://github.com/o/r.git", Ref: "v1"}:   {URL: "ssh://github.com/o/r.git"},
		{URL: "https://github.com/o/r.git", Ref: "v1"}: {URL: "https://github.com/o/r.git"},
	}}
	for _, u := range []string{
		"evil.example:x@github.com/o/r.git/stacks/s.yaml",
		"https://evil.example#@github.com/o/r.git",
	} {
		if p.pinnedOrigin(u) {
			t.Errorf("pinnedOrigin(%q) = true, want false", u)
		}
	}
	if p.pinnedOrigin("git@github.com:o/other.git") {
		t.Error("another repository on a pinned host is pinned")
	}
	if !p.pinnedOrigin("https://github.com/o/r.git") {
		t.Error("the repository of a lock row is not pinned")
	}
}

func TestPinnedOriginRefusesAnHTTPSURLWhenOnlyAnSSHRowIsPinned(t *testing.T) {
	p := &Provider{rows: map[srcKey]lockfile.ResolvedSource{
		{URL: "ssh://github.com/o/r.git", Ref: "v1"}: {URL: "ssh://github.com/o/r.git"},
	}}
	if p.pinnedOrigin("github.com:8443/o/r.git") {
		t.Error("a scheme-less host:port url, fetched over https, is pinned by an ssh row")
	}
}
