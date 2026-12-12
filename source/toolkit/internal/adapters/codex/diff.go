package codex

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
	manifest, err := wholeOps.ReadManifest(rts.AgentsRoot)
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
