package tests

import (
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

func TestMergeBlock(t *testing.T) {
	const ok = "merge:\n  ceiling: medium\n  review_app: my-review-app\n"
	full := ok + "  dangerous_paths: [\".toleo.yaml\"]\n  assessment:\n    provider: claude\n    model: sonnet\n    prompt: ./merge-prompt.md\n"

	m, err := stack.ParseEntryManifestBytes("t.yaml", []byte(full))
	if err != nil {
		t.Fatal(err)
	}
	c, err := stack.ParseMergeBytes("t.yaml", []byte("unknown: 1\n"+full))
	if err != nil {
		t.Fatal(err)
	}
	for _, got := range []*stack.MergeConfig{m.Merge, c} {
		if got.Ceiling != "medium" || got.ReviewApp != "my-review-app" || len(got.DangerousPaths) != 1 || got.Assessment.Prompt != "./merge-prompt.md" {
			t.Errorf("merge = %+v", got)
		}
	}

	for _, body := range []string{"", "description: x\n", "merge:\n"} {
		if c, err := stack.ParseMergeBytes("t.yaml", []byte(body)); c != nil || err != nil {
			t.Errorf("%q: got %+v, %v; want no block", body, c, err)
		}
	}

	for body, kind := range map[string]stack.ErrorKind{
		ok + "  extra: 1\n":                              stack.ErrUnknownField,
		ok + "  assessment:\n    extra: 1\n":             stack.ErrUnknownField,
		"merge: {}\n":                                    stack.ErrMissingRequired,
		"merge:\n  ceiling: low\n":                       stack.ErrMissingRequired,
		"merge:\n  ceiling: high\n  review_app: a\n":     stack.ErrInvalidEntry,
		"merge:\n  ceiling: low\n  review_app: a[bot]\n": stack.ErrInvalidEntry,
		"merge: 3\n":                                     stack.ErrYAMLSyntax,
		"merge: [\n":                                     stack.ErrYAMLSyntax,
	} {
		if _, err := stack.ParseEntryManifestBytes("t.yaml", []byte(body)); err == nil {
			t.Errorf("%q: entry manifest accepted", body)
		}
		if _, err := stack.ParseMergeBytes("t.yaml", []byte(body)); !stack.IsKind(err, kind) {
			t.Errorf("%q: got %v, want %s", body, err, kind)
		}
	}

	if _, err := stack.ParseBytes("s.yaml", []byte(ok)); !stack.IsKind(err, stack.ErrRepoOnlyField) {
		t.Errorf("stack with merge: got %v", err)
	}
}
