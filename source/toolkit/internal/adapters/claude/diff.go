package claude

import (
	"errors"

	"github.com/pedromvgomes/agentic-toolkit/internal/adapters/fsops"
	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
)

// Drift reports the per-bucket render-state divergence between a Plan
// and the on-disk render under a given Scope/Root. It is the structured
// surface consumed by `agtk status`. Equivalent to a Render(DryRun)
// summary, minus the human-readable formatting. Its paths are relative to
// ScopeRoot.
type Drift struct {
	fsops.Drift

	// HasInstructions / HasSettings record whether the plan contains
	// definitions that touch CLAUDE.md or settings.json. Status uses
	// these to decide whether to show "managed region present" hints.
	// These two paths are not whole-owned, so byte-level diffs are out
	// of scope here.
	HasInstructions bool
	HasSettings     bool
}

// Ephemeral returns the display paths of the ephemeral stacks the last
// render under opts composed, as the manifest recorded them. It needs no
// plan, so it answers for a scope the plan does not render.
func Ephemeral(opts Options) ([]string, error) {
	roots, err := resolveRoots(opts)
	if err != nil {
		return nil, err
	}
	manifest, err := readManifest(roots)
	if err != nil {
		return nil, err
	}
	return manifest.Ephemeral, nil
}

// Diff computes the render-state drift for plan against opts. opts is
// interpreted exactly as Render does: ScopeRoot/ProjectRoot resolution,
// Scope-derived defaults, and the manifest at <ScopeRoot>/.agtk-manifest.json.
//
// Diff does not touch the filesystem beyond reading the manifest and
// stat'ing each tracked file. It does not consult settings.json or
// CLAUDE.md content (managed-region byte-equality is intentionally out
// of scope — see HasInstructions/HasSettings).
func Diff(plan *resolver.Plan, opts Options) (Drift, error) {
	if plan == nil {
		return Drift{}, errors.New("claude: nil plan")
	}
	roots, err := resolveRoots(opts)
	if err != nil {
		return Drift{}, err
	}
	manifest, err := readManifest(roots)
	if err != nil {
		return Drift{}, err
	}
	ops, err := planWholeOwned(plan, roots)
	if err != nil {
		return Drift{}, err
	}

	if err := preflightRender(roots, ops, manifest); err != nil {
		return Drift{}, err
	}

	d := Drift{Drift: fsops.Compare(roots.ScopeRoot, ops, manifest)}

	for _, def := range plan.Definitions {
		switch def.Category {
		case definitions.CategoryInstruction:
			d.HasInstructions = true
		case definitions.CategoryHook, definitions.CategorySetting:
			d.HasSettings = true
		case definitions.CategoryMCP, definitions.CategoryWorkflow, definitions.CategoryReviewNote:
			// Touches neither file: an MCP server renders to .mcp.json, and a
			// workflow (ADR 0031) or a review note (ADR 0050) renders nothing.
		}
	}
	return d, nil
}
