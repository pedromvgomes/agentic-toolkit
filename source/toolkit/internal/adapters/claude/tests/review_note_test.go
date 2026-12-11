package tests

import (
	"bytes"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/adapters/claude"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
)

func withReviewNote(defs []resolver.PlannedDefinition) []resolver.PlannedDefinition {
	return append(append([]resolver.PlannedDefinition{}, defs...), pdReviewNote("plan-approval", "Plans are approved.\n", "default"))
}

// A review note is read by a Review, never by Claude Code: it adds no file,
// managed key or manifest entry, and every other category renders exactly as
// it does without it.
func TestRender_ReviewNoteWritesNothing(t *testing.T) {
	without := t.TempDir()
	with := t.TempDir()

	if err := claude.Render(makePlan(everyRenderingCategory(), "default"), projectOpts(without)); err != nil {
		t.Fatalf("Render without note: %v", err)
	}
	if err := claude.Render(makePlan(withReviewNote(everyRenderingCategory()), "default"), projectOpts(with)); err != nil {
		t.Fatalf("Render with note: %v", err)
	}
	assertSameTree(t, snapshotTree(t, without), snapshotTree(t, with))
}

func TestRender_ReviewNoteAloneRendersLikeAnEmptyPlan(t *testing.T) {
	empty := t.TempDir()
	only := t.TempDir()

	if err := claude.Render(makePlan(nil, "default"), projectOpts(empty)); err != nil {
		t.Fatalf("Render empty: %v", err)
	}
	if err := claude.Render(makePlan(withReviewNote(nil), "default"), projectOpts(only)); err != nil {
		t.Fatalf("Render note only: %v", err)
	}
	assertSameTree(t, snapshotTree(t, empty), snapshotTree(t, only))
}

func TestRender_DryRunReportsNothingForAReviewNote(t *testing.T) {
	opts := projectOpts(t.TempDir())
	opts.DryRun = true

	var without, with bytes.Buffer
	opts.Stdout = &without
	if err := claude.Render(makePlan(everyRenderingCategory(), "default"), opts); err != nil {
		t.Fatalf("dry run without note: %v", err)
	}
	opts.Stdout = &with
	if err := claude.Render(makePlan(withReviewNote(everyRenderingCategory()), "default"), opts); err != nil {
		t.Fatalf("dry run with note: %v", err)
	}
	if without.String() != with.String() {
		t.Errorf("dry run output differs:\nwithout %q\nwith    %q", without.String(), with.String())
	}
}

// A review note alone touches no managed file, so it reports no drift and no
// managed-file hint; beside the other categories it changes neither.
func TestDiff_ReviewNoteIsNoDrift(t *testing.T) {
	tmp := t.TempDir()
	base := makePlan(everyRenderingCategory(), "default")
	if err := claude.Render(base, projectOpts(tmp)); err != nil {
		t.Fatalf("Render: %v", err)
	}
	baseDrift, err := claude.Diff(base, projectOpts(tmp))
	if err != nil {
		t.Fatalf("Diff base: %v", err)
	}
	d, err := claude.Diff(makePlan(withReviewNote(everyRenderingCategory()), "default"), projectOpts(tmp))
	if err != nil {
		t.Fatalf("Diff with note: %v", err)
	}
	if !d.Clean() || d.HasInstructions != baseDrift.HasInstructions || d.HasSettings != baseDrift.HasSettings {
		t.Errorf("a review note changed the diff: base %+v, with %+v", baseDrift, d)
	}

	alone, err := claude.Diff(makePlan(withReviewNote(nil), "default"), projectOpts(t.TempDir()))
	if err != nil {
		t.Fatalf("Diff note only: %v", err)
	}
	if !alone.Clean() || alone.HasInstructions || alone.HasSettings {
		t.Errorf("a review note alone reported %+v", alone)
	}
}
