package tests

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/adapters/codex"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
)

func withReviewNote(defs []resolver.PlannedDefinition) []resolver.PlannedDefinition {
	return append(append([]resolver.PlannedDefinition{}, defs...), pdReviewNote("plan-approval", "Plans are approved.\n", "default"))
}

// A review note is read by a Review, never by Codex: it adds no file,
// config.toml key, AGENTS.md entry or manifest entry, and every other
// category renders exactly as it does without it.
func TestRender_ReviewNoteWritesNothing(t *testing.T) {
	without := t.TempDir()
	with := t.TempDir()

	if err := codex.Render(makePlan(everyRenderingCategory(), "default"), projectOpts(without)); err != nil {
		t.Fatalf("Render without note: %v", err)
	}
	if err := codex.Render(makePlan(withReviewNote(everyRenderingCategory()), "default"), projectOpts(with)); err != nil {
		t.Fatalf("Render with note: %v", err)
	}
	assertSameTree(t, snapshotTree(t, without), snapshotTree(t, with))
}

func TestRender_ReviewNoteAloneRendersLikeAnEmptyPlan(t *testing.T) {
	empty := t.TempDir()
	only := t.TempDir()

	if err := codex.Render(makePlan(nil, "default"), projectOpts(empty)); err != nil {
		t.Fatalf("Render empty: %v", err)
	}
	if err := codex.Render(makePlan(withReviewNote(nil), "default"), projectOpts(only)); err != nil {
		t.Fatalf("Render note only: %v", err)
	}
	assertSameTree(t, snapshotTree(t, empty), snapshotTree(t, only))
	for _, p := range []string{"AGENTS.md", ".codex/config.toml"} {
		if _, err := os.Stat(filepath.Join(only, p)); !os.IsNotExist(err) {
			t.Errorf("%s exists after rendering only a review note (stat err %v)", p, err)
		}
	}
}

func TestRender_DryRunReportsNothingForAReviewNote(t *testing.T) {
	opts := projectOpts(t.TempDir())
	opts.DryRun = true

	var without, with bytes.Buffer
	opts.Stdout = &without
	if err := codex.Render(makePlan(everyRenderingCategory(), "default"), opts); err != nil {
		t.Fatalf("dry run without note: %v", err)
	}
	opts.Stdout = &with
	if err := codex.Render(makePlan(withReviewNote(everyRenderingCategory()), "default"), opts); err != nil {
		t.Fatalf("dry run with note: %v", err)
	}
	if without.String() != with.String() {
		t.Errorf("dry run output differs:\nwithout %q\nwith    %q", without.String(), with.String())
	}
}
