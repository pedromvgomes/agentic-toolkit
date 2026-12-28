package codex

import (
	"errors"

	"github.com/pedromvgomes/agentic-toolkit/internal/adapters/fsops"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
)

// Diff compares the whole-owned files a render of plan under opts would write
// with the sidecar manifest and the disk. Paths are relative to the project
// root. config.toml is not compared: agtk owns keys in it, not the file.
func Diff(plan *resolver.Plan, opts Options) (fsops.Drift, error) {
	if plan == nil {
		return fsops.Drift{}, errors.New("codex: nil plan")
	}
	rts, err := resolveRoots(opts)
	if err != nil {
		return fsops.Drift{}, err
	}
	manifest, err := readManifest(rts)
	if err != nil {
		return fsops.Drift{}, err
	}
	ops, err := planWholeOwned(plan, rts, nil)
	if err != nil {
		return fsops.Drift{}, err
	}
	paths := fsops.Paths{Followed: []string{configPath(rts)}, Ops: ops, Manifest: manifest}
	if err := preflight(rts, paths); err != nil {
		return fsops.Drift{}, err
	}
	return fsops.Compare(rts.ProjectRoot, ops, manifest), nil
}

// Ephemeral returns the display paths of the ephemeral stacks the last
// render under opts composed, as the Codex sidecar manifest recorded them.
// Their definitions can sit in config.toml or AGENTS.md, which no
// whole-owned hash covers, so the marker is the only drift such a stack
// leaves. A root with no sidecar yet reports none.
func Ephemeral(opts Options) ([]string, error) {
	rts, err := resolveRoots(opts)
	if err != nil {
		return nil, err
	}
	manifest, err := readManifest(rts)
	if err != nil {
		return nil, err
	}
	return manifest.Ephemeral, nil
}

// unionEphemeral returns current followed by each entry of previous that
// current lacks.
func unionEphemeral(current, previous []string) []string {
	seen := make(map[string]bool, len(current))
	for _, e := range current {
		seen[e] = true
	}
	for _, e := range previous {
		if !seen[e] {
			seen[e] = true
			current = append(current, e)
		}
	}
	return current
}
