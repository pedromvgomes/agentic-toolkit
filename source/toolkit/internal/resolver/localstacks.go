package resolver

import (
	"io/fs"

	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

// LocalStacks returns the content of every stack file in fsys that refs
// reach, directly or through a local stack's own `extends:`, by its path.
// Paths in refs are relative to the file fileInFS, or to the root of fsys when
// it is empty. A file that cannot be read is left out and one that does not
// parse is followed no further: resolving the same refs reports both.
func LocalStacks(refs []stack.ExtendsRef, fileInFS string, fsys fs.FS) map[string][]byte {
	found := map[string][]byte{}
	addLocalStacks(found, refs, fileInFS, fsys)
	return found
}

func addLocalStacks(found map[string][]byte, refs []stack.ExtendsRef, fileInFS string, fsys fs.FS) {
	for _, ref := range refs {
		if ref.Kind != stack.RefPath {
			continue
		}
		name := joinFromFile(fileInFS, ref.Path)
		if _, seen := found[name]; seen {
			continue
		}
		raw, err := fs.ReadFile(fsys, name)
		if err != nil {
			continue
		}
		found[name] = raw
		if st, err := stack.ParseBytes(name, raw); err == nil {
			addLocalStacks(found, st.Extends, name, fsys)
		}
	}
}
