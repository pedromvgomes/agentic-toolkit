package tests

import (
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
)

func TestParse_Full(t *testing.T) {
	lf, err := lockfile.ParseFile("testdata/valid/full.yaml")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if lf.Version != lockfile.Version {
		t.Errorf("version = %d, want %d", lf.Version, lockfile.Version)
	}
	if len(lf.Sources) != 2 {
		t.Fatalf("sources = %d, want 2", len(lf.Sources))
	}
	if lf.Sources[0].URL != "github.com/pedromvgomes/agentic-toolkit" {
		t.Errorf("sources[0].url = %q", lf.Sources[0].URL)
	}
	if lf.Sources[1].SHA == "" {
		t.Errorf("sources[1].sha is empty")
	}
}

func TestParse_EmptySources(t *testing.T) {
	lf, err := lockfile.ParseFile("testdata/valid/empty-sources.yaml")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(lf.Sources) != 0 {
		t.Errorf("sources len = %d, want 0", len(lf.Sources))
	}
}

func TestParse_InvalidCases(t *testing.T) {
	cases := []struct {
		name string
		path string
		want lockfile.ErrorKind
	}{
		{"missing-version", "testdata/invalid/missing-version.yaml", lockfile.ErrMissingRequired},
		{"unsupported-version", "testdata/invalid/unsupported-version.yaml", lockfile.ErrUnsupportedVersion},
		{"missing-sha", "testdata/invalid/missing-sha.yaml", lockfile.ErrMissingRequired},
		{"missing-ref", "testdata/invalid/missing-ref.yaml", lockfile.ErrMissingRequired},
		{"unknown-field", "testdata/invalid/unknown-field.yaml", lockfile.ErrUnknownField},
		{"option-shaped-sha", "testdata/invalid/option-sha.yaml", lockfile.ErrInvalidValue},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := lockfile.ParseFile(tc.path)
			if err == nil {
				t.Fatalf("expected error of kind %s, got nil", tc.want)
			}
			if !lockfile.IsKind(err, tc.want) {
				t.Errorf("got error kind != %s\n  err: %v", tc.want, err)
			}
		})
	}
}

func TestIsCommitSHAAcceptsOnlyFullLowerCaseHex(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want bool
	}{
		{strings.Repeat("a", 40), true},
		{strings.Repeat("0", 64), true},
		{strings.Repeat("a", 39), false},
		{strings.Repeat("a", 41), false},
		{strings.Repeat("a", 63), false},
		{"", false},
		{strings.Repeat("A", 40), false},
		{strings.Repeat("g", 40), false},
		{"-" + strings.Repeat("a", 39), false},
	} {
		if got := lockfile.IsCommitSHA(tc.in); got != tc.want {
			t.Errorf("IsCommitSHA(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}
