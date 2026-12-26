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
	// disk, or the planned execute bit from the one the manifest records,
	// or a link holds the name.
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

	planned := make(map[string]fsops.WholeOp, len(ops))
	for _, op := range ops {
		planned[op.RelPath] = op
	}

	d := Drift{Ephemeral: manifest.Ephemeral}

	// Tracked files: missing or modified relative to the manifest.
	trackedKeys := make([]string, 0, len(manifest.Files))
	for k := range manifest.Files {
		trackedKeys = append(trackedKeys, k)
	}
	sort.Strings(trackedKeys)
	for _, rel := range trackedKeys {
		d.compareTracked(absPath(roots.ScopeRoot, rel), rel, manifest.Files[rel])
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
		// Tracked, and a render would replace it: the planned content or
		// execute bit differs from what was rendered, or a link holds the
		// name. A hand edit or a missing file is already listed.
		if planned[rel].NeedsWrite(manifest) && !slices.Contains(d.Modified, rel) && !slices.Contains(d.Missing, rel) {
			d.Modified = append(d.Modified, rel)
		}
	}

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

// compareTracked lists rel when what holds its name is not the file recorded.
// A link, or anything else that is not a regular file, is modified and never
// read: what it leads to is not what agtk rendered.
func (d *Drift) compareTracked(abs, rel, recorded string) {
	info, err := os.Lstat(abs)
	var raw []byte
	if err == nil && info.Mode().IsRegular() {
		raw, err = os.ReadFile(abs) // #nosec G304 -- reads the file agtk is diffing, at the path the invoker named
	}
	switch {
	case err != nil:
		d.Missing = append(d.Missing, rel)
	case !info.Mode().IsRegular() || fsops.ContentHash(raw) != recorded:
		d.Modified = append(d.Modified, rel)
	}
}

func absPath(scopeRoot, rel string) string {
	return filepath.Join(scopeRoot, filepath.FromSlash(rel))
}
