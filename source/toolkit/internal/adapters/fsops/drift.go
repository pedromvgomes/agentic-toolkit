package fsops

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
)

// Drift is how an adapter's whole-owned files on disk diverge from its plan.
// Every path is a manifest key, relative to the tracked root.
type Drift struct {
	// Missing lists tracked files that no longer exist on disk.
	Missing []string

	// Modified lists tracked files a render would rewrite: the on-disk content
	// hash differs from the manifest record (manual edit or external
	// rewrite), or the planned content differs from what is on disk, or the
	// planned execute bit from the one the manifest records, or a link holds
	// the name.
	Modified []string

	// New lists files the plan would create that are not tracked. Includes
	// both pristine new renders and existing-but-unmanaged collisions; status
	// callers pair this with --force awareness to interpret intent.
	New []string

	// Stale lists files in the manifest that are no longer in the plan (would
	// be removed on next render).
	Stale []string

	// Ephemeral lists the display paths of the ephemeral stacks the last
	// render composed, as its manifest recorded them. Their definitions can
	// sit in files that are not byte-compared, so the marker is the only drift
	// such a stack leaves.
	Ephemeral []string
}

// Clean reports whether the drift is empty in every bucket.
func (d Drift) Clean() bool {
	return len(d.Missing) == 0 && len(d.Modified) == 0 && len(d.New) == 0 && len(d.Stale) == 0 && len(d.Ephemeral) == 0
}

// Compare holds ops, the files a render would write under root, against
// manifest, the record of the render before it, and against the disk. It only
// reads; a project caller runs Preflight first.
func Compare(root string, ops []WholeOp, manifest ManifestState) Drift {
	planned := make(map[string]WholeOp, len(ops))
	for _, op := range ops {
		planned[op.RelPath] = op
	}

	d := Drift{Ephemeral: manifest.Ephemeral}

	// Tracked files: missing or modified relative to the manifest, and stale
	// when the plan no longer covers them.
	for _, rel := range slices.Sorted(maps.Keys(manifest.Files)) {
		d.compareTracked(filepath.Join(root, filepath.FromSlash(rel)), rel, manifest.Files[rel])
		if _, ok := planned[rel]; !ok {
			d.Stale = append(d.Stale, rel)
		}
	}

	for _, rel := range slices.Sorted(maps.Keys(planned)) {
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
	return d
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
	case !info.Mode().IsRegular() || ContentHash(raw) != recorded:
		d.Modified = append(d.Modified, rel)
	}
}
