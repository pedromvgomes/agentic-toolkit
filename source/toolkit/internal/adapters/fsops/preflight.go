package fsops

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pedromvgomes/agentic-toolkit/internal/linkfs"
)

// Paths is what a project render or status reads, writes or deletes.
type Paths struct {
	// Project is the directory every path has to stay inside. It may itself
	// be reached through a link.
	Project string
	// Root is the tracked root Manifest's keys are relative to.
	Root string
	// Followed are read or written through whatever link holds their name.
	Followed []string
	// Ops and Manifest name the whole-owned files. A link at one of those
	// names is replaced or unlinked, never followed.
	Ops      []WholeOp
	Manifest ManifestState
}

// ErrOutsideProject marks a path Preflight refuses for where it leads.
var ErrOutsideProject = errors.New("leads outside the project or into a .git directory")

// Preflight refuses the paths unless each one, with its links resolved, lies
// inside the project and in no .git directory: a committed link would
// otherwise carry a read, a write or a removal to files no branch can commit,
// such as git's hooks or the user's own settings. A component that does not
// exist is judged as it is spelled, so the answer does not depend on what an
// earlier render left on disk. It runs before anything it names is touched.
//
// The answer describes the tree as it is when asked; a process that changes a
// link during the render is not guarded against.
func (o Ops) Preflight(p Paths) error {
	project := follow(p.Project)
	var errs []error
	check := func(name, resolved string) {
		if !inProject(project, resolved) {
			errs = append(errs, fmt.Errorf("%s: %s %w; remove the symbolic link on that path, or the .git folder from the definition that has it", o.Prefix, name, ErrOutsideProject))
		}
	}
	for _, name := range p.Followed {
		check(name, follow(name))
	}
	var names []string
	for _, op := range p.Ops {
		names = append(names, op.AbsPath)
	}
	for _, key := range slices.Sorted(maps.Keys(p.Manifest.Files)) {
		// An entry spelled into .git is the sidecar's fault: blaming the
		// path would point at the repository's own .git.
		if !localKey(key) || linkfs.InGitDir(path.Clean(key)) {
			errs = append(errs, fmt.Errorf("%s: %s: entry %q leaves %s or names a .git directory; delete the entry", o.Prefix, filepath.Join(p.Root, ManifestFileName), key, p.Root))
			continue
		}
		names = append(names, filepath.Join(p.Root, filepath.FromSlash(key)))
	}
	slices.Sort(names)
	for _, name := range slices.Compact(names) {
		check(name, filepath.Join(follow(filepath.Dir(name)), filepath.Base(name)))
	}
	return errors.Join(errs...)
}

// maxLinks bounds the links one path is resolved through.
const maxLinks = 40

// follow returns name with every link on it resolved, the last component's
// included, keeping the components that do not exist, so a dangling link
// answers with where it points. It returns "" when the links do not end.
func follow(name string) string {
	abs, _ := filepath.Abs(name)
	done := string(filepath.Separator)
	rest := strings.Split(abs, done)
	for links := 0; len(rest) > 0; {
		next := filepath.Join(done, rest[0])
		rest = rest[1:]
		target, err := os.Readlink(next)
		if err != nil {
			done = next
			continue
		}
		if links++; links > maxLinks {
			return "" // [lydite:exclude_from_mutation][any relative answer is refused as outside the project]
		}
		if filepath.IsAbs(target) {
			done = string(filepath.Separator)
		}
		rest = append(strings.Split(target, string(filepath.Separator)), rest...)
	}
	return done
}

// inProject reports whether resolved lies inside project, outside any .git
// directory.
func inProject(project, resolved string) bool {
	rel, err := filepath.Rel(project, resolved)
	return err == nil && filepath.IsLocal(rel) && !linkfs.InGitDir(filepath.ToSlash(rel))
}

// localKey reports whether a manifest key names something below its root. The
// manifest is committed, so a key is input: without this, `..` in one turns a
// render into a delete of any file the invoking user can write.
func localKey(key string) bool {
	return filepath.IsLocal(filepath.FromSlash(key)) && path.Clean(key) != "."
}
