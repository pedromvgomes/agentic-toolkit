package claude

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"

	"github.com/pedromvgomes/agentic-toolkit/internal/adapters/fsops"
	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
)

// Drift reports the per-bucket render-state divergence between a Plan
// and the on-disk render under a given Scope/Root. It is the structured
// surface consumed by `agtk status`. Equivalent to a Render(DryRun)
// summary, minus the human-readable formatting.
type Drift struct {
	// Missing lists tracked file paths (manifest-relative to ScopeRoot)
	// that no longer exist on disk.
	Missing []string

	// Modified lists tracked file paths a render would rewrite: the
	// on-disk content hash differs from the manifest record (manual edit
	// or external rewrite), or the planned content differs from what is on
	// disk, or a planned script lacks its execute bit there.
	Modified []string

	// New lists file paths the plan would create that are not currently
	// tracked. Includes both pristine new renders and existing-but-
	// unmanaged collisions; status callers pair this with --force
	// awareness to interpret intent.
	New []string

	// Stale lists file paths in the manifest that are no longer in the
	// plan (would be removed on next render).
	Stale []string

	// HasInstructions / HasSettings record whether the plan contains
	// definitions that touch CLAUDE.md or settings.json. Status uses
	// these to decide whether to show "managed region present" hints.
	// These two paths are not whole-owned, so byte-level diffs are out
	// of scope here.
	HasInstructions bool
	HasSettings     bool

	// Ephemeral lists the display paths of the ephemeral stacks the last
	// render composed, as its manifest recorded them. Their definitions
	// can sit in files Diff does not byte-compare, so the marker is the
	// only drift such a stack leaves.
	Ephemeral []string
}

// Clean reports whether the drift is empty in every bucket.
func (d Drift) Clean() bool {
	return len(d.Missing) == 0 && len(d.Modified) == 0 && len(d.New) == 0 && len(d.Stale) == 0 && len(d.Ephemeral) == 0
}

// Ephemeral returns the display paths of the ephemeral stacks the last
// render under opts composed, as the manifest recorded them. It needs no
// plan, so it answers for a scope the plan does not render.
func Ephemeral(opts Options) ([]string, error) {
	roots, err := resolveRoots(opts)
	if err != nil {
		return nil, err
	}
	manifest, err := wholeOps.ReadManifest(roots.ScopeRoot)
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
	manifest, err := wholeOps.ReadManifest(roots.ScopeRoot)
	if err != nil {
		return Drift{}, err
	}
	ops, err := planWholeOwned(plan, roots)
	if err != nil {
		return Drift{}, err
	}

	planned := make(map[string]string, len(ops))
	for _, op := range ops {
		planned[op.RelPath] = fsops.ContentHash(op.Content)
	}

	d := Drift{Ephemeral: manifest.Ephemeral}

	// Tracked files: missing or modified relative to the manifest.
	trackedKeys := make([]string, 0, len(manifest.Files))
	for k := range manifest.Files {
		trackedKeys = append(trackedKeys, k)
	}
	sort.Strings(trackedKeys)
	for _, rel := range trackedKeys {
		recordedHash := manifest.Files[rel]
		abs := absPath(roots.ScopeRoot, rel)
		raw, err := os.ReadFile(abs) // #nosec G304 -- reads the file agtk is diffing, at the path the invoker named
		if err != nil {
			d.Missing = append(d.Missing, rel)
			continue
		}
		if fsops.ContentHash(raw) != recordedHash {
			d.Modified = append(d.Modified, rel)
		}
	}

	// Files the plan would create that aren't tracked.
	plannedKeys := make([]string, 0, len(planned))
	for k := range planned {
		plannedKeys = append(plannedKeys, k)
	}
	sort.Strings(plannedKeys)
	for _, rel := range plannedKeys {
		if _, ok := manifest.Files[rel]; !ok {
			d.New = append(d.New, rel)
			continue
		}
		// Tracked but content has shifted in the plan: a re-render
		// would write different bytes. Surface as Modified too only
		// when on-disk content matches the manifest (otherwise the
		// user-modification signal already covers it).
		if recorded := manifest.Files[rel]; recorded != planned[rel] {
			abs := absPath(roots.ScopeRoot, rel)
			if raw, err := os.ReadFile(abs); err == nil && fsops.ContentHash(raw) == recorded { // #nosec G304 -- reads the file agtk is diffing, at the path the invoker named
				if !slices.Contains(d.Modified, rel) {
					d.Modified = append(d.Modified, rel)
				}
			}
		}
	}

	d.Modified = withMissingExecuteBits(d.Modified, ops, manifest)

	// Manifest entries the plan no longer covers.
	for _, rel := range trackedKeys {
		if _, ok := planned[rel]; !ok {
			d.Stale = append(d.Stale, rel)
		}
	}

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

// withMissingExecuteBits adds to modified each tracked, planned file to which a
// render would add the execute bit.
func withMissingExecuteBits(modified []string, ops []fsops.WholeOp, manifest fsops.ManifestState) []string {
	for _, op := range ops {
		if _, tracked := manifest.Files[op.RelPath]; tracked && op.LacksExecuteBit() && !slices.Contains(modified, op.RelPath) {
			modified = append(modified, op.RelPath)
		}
	}
	return modified
}

func absPath(scopeRoot, rel string) string {
	return filepath.Join(scopeRoot, filepath.FromSlash(rel))
}
