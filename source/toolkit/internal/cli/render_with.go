package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

const withFlagUsage = "path to a stack to render over everything else for this run only (repeatable; a later one wins). " +
	"Resolved against the working directory, through the lockfile like every other ref. " +
	"Neither " + ConfigFileName + " nor " + LockFileName + " is written, so the next render without it removes what it added. " +
	"Project scope only; refused beside --source and --stack."

// checkWithUsage refuses the --with combinations render cannot honour, from
// the flag values alone so nothing is read first. In user scope an ephemeral
// stack's hooks and MCP servers would land in the home directory with no
// later render of this project to remove them; --source and --stack replace
// the entry manifest an ephemeral stack is rendered over. The same path given
// twice is refused rather than applied twice.
func checkWithUsage(workDir string, with []string, scope, source, stackName string) error {
	if len(with) == 0 {
		return nil
	}
	if scope == "user" {
		return &flagUsageError{msg: "--with renders in project scope only; drop --scope user"}
	}
	if stackName != "" {
		return &flagUsageError{msg: "--with adds to the entry manifest; it cannot be combined with --stack"}
	}
	if source != "" {
		return &flagUsageError{msg: "--with adds to the entry manifest; it cannot be combined with --source"}
	}
	seen := map[string]string{}
	for _, p := range with {
		abs, err := absAgainst(workDir, p)
		if err != nil {
			return fmt.Errorf("resolve --with %q: %w", p, err)
		}
		abs = filepath.Clean(abs)
		if first, ok := seen[abs]; ok {
			return &flagUsageError{msg: fmt.Sprintf("--with %s names the same file as --with %s", p, first)}
		}
		seen[abs] = p
	}
	return nil
}

// loadEphemeralStacks turns each --with path into the stack the resolver
// walks over the entry manifest, in the order given. A path resolves against
// the working directory. Its filesystem is rooted at the nearest directory
// above the file that holds a Toolkit namespace, so a stack in a toolkit
// checkout reaches that checkout's catalog, and at the file's own directory
// when there is none.
//
// A file that is not there, is a directory, or is an entry manifest rather
// than a stack fails here, naming the path as given.
func loadEphemeralStacks(env *Env, with []string) ([]resolver.EphemeralStack, error) {
	out := make([]resolver.EphemeralStack, 0, len(with))
	for _, p := range with {
		abs, err := absAgainst(env.WorkDir, p)
		if err != nil {
			return nil, fmt.Errorf("resolve --with %q: %w", p, err)
		}
		abs = filepath.Clean(abs)
		info, err := os.Stat(abs)
		if err != nil {
			return nil, fmt.Errorf("--with %s: %w", p, err)
		}
		if info.IsDir() {
			return nil, fmt.Errorf("--with %s: is a directory, not a stack file", p)
		}
		if isEntryManifest(abs) {
			return nil, fmt.Errorf("--with %s: is an entry manifest, not a stack; name a stack file instead", p)
		}
		root := ephemeralStackRoot(abs)
		rel, err := filepath.Rel(root, abs)
		if err != nil {
			return nil, fmt.Errorf("--with %s: %w", p, err)
		}
		out = append(out, resolver.EphemeralStack{
			FS:      os.DirFS(root),
			Path:    filepath.ToSlash(rel),
			Display: p,
		})
	}
	return out, nil
}

// isEntryManifest reports whether the file at abs is an entry manifest: it
// sits where an entry manifest is found, or it fails to parse as a stack and
// parses as an entry manifest. An entry manifest scans its root by convention
// and names its stacks under `stacks:`, neither of which a stack does, so one
// passed as a stack would render something other than what it describes.
func isEntryManifest(abs string) bool {
	if inNamespace(abs) && filepath.Base(abs) == filepath.Base(ConfigFileName) {
		return true
	}
	if _, err := stack.ParseFile(abs); err == nil {
		return false
	}
	_, err := stack.ParseEntryManifestFile(abs)
	return err == nil
}

// ephemeralStackRoot is the directory an ephemeral stack's filesystem is
// rooted at: the nearest ancestor of the file holding a Toolkit namespace
// directory, or the file's own directory when no ancestor does.
func ephemeralStackRoot(abs string) string {
	own := filepath.Dir(abs)
	for dir := own; ; {
		if info, err := os.Stat(filepath.Join(dir, NamespaceDir)); err == nil && info.IsDir() {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return own
		}
		dir = parent
	}
}
