package cli

import (
	"path"
	"path/filepath"
	"strings"

	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

// Three paths follow from how a command was invoked, and each has its own
// function: the manifest to parse (configFilePath), the project root every
// path the entry manifest names resolves from (stackDir), and the lockfile
// (lockfilePath). Rendered output always lands in WorkDir.
//
//   - default:  manifest at <WorkDir>/.agentic-toolkit/manifest.yaml, project
//     root WorkDir, lockfile <WorkDir>/.agentic-toolkit/lock.yaml.
//   - --config: manifest at the given path. Inside a directory named
//     .agentic-toolkit, the project root is that directory's parent and the
//     lockfile is lock.yaml beside the manifest. Anywhere else, the project
//     root is the manifest's own directory and the lockfile is
//     <stem>.lock.yaml beside it (ci.yaml → ci.lock.yaml), so two manifests
//     in one directory never share a lockfile.
//   - --source: apply from the toolkit tree at SourceDir exactly as if agtk
//     were run there — the manifest is <SourceDir>/.agentic-toolkit/
//     manifest.yaml (the entry manifest) by default, or the named stack file
//     at <SourceDir>/.agentic-toolkit/catalog/stacks/<stack>.yaml when --stack is given (there is no
//     entry manifest in that mode). Project root SourceDir (so bare-name
//     definitions resolve against the source's catalog); lockfile at
//     <WorkDir>/.agentic-toolkit/lock.yaml, keeping the shared/read-only
//     source tree clean.
//
// --source and --config are mutually exclusive (ManifestFlags.Group).

// configFilePath returns the absolute path to the manifest on disk: the
// entry manifest normally, or the named stack file under --source --stack.
// Used by `agtk init` to write, and by loadResolveInput to parse.
func configFilePath(env *Env) string {
	if env.SourceDir != "" {
		return filepath.Join(env.SourceDir, filepath.FromSlash(entryRelPath(env)))
	}
	if env.ConfigPath != "" {
		return env.ConfigPath
	}
	return filepath.Join(env.WorkDir, filepath.FromSlash(ConfigFileName))
}

// inNamespace reports whether manifest sits directly inside a directory
// named NamespaceDir, which makes that directory's parent its project root.
func inNamespace(manifest string) bool {
	return filepath.Base(filepath.Dir(manifest)) == NamespaceDir
}

// stackDir returns the project root: the directory rooting the resolver's
// fs.FS, from which every path the entry manifest names — `root:`,
// `context:`, `memory.root`, local stack refs, path entries, the catalog —
// resolves. In --source mode this is the source toolkit directory; under
// --config it is the parent of the manifest's .agentic-toolkit directory, or
// the manifest's own directory when it sits outside one.
func stackDir(env *Env) string {
	if env.SourceDir != "" {
		return env.SourceDir
	}
	if env.ConfigPath != "" {
		dir := filepath.Dir(env.ConfigPath)
		if inNamespace(env.ConfigPath) {
			return filepath.Dir(dir)
		}
		return dir
	}
	return env.WorkDir
}

// writeRoot returns the directory a command's manifest or lockfile has to stay
// inside: the apply directory under --source, whose lockfile lands there, and
// the project root otherwise.
func writeRoot(env *Env) string {
	if env.SourceDir != "" {
		return env.WorkDir
	}
	return stackDir(env)
}

// entryRelPath returns the manifest's slash-separated path relative to
// stackDir, i.e. where it sits within the resolver's fs.FS: `<stack.StacksDir>/<stack>
// .yaml` under --source --stack, ConfigFileName under --source or by
// default, and the --config file's path from its project root otherwise.
func entryRelPath(env *Env) string {
	if env.SourceDir != "" {
		if env.StackName != "" {
			return path.Join(stack.StacksDir, env.StackName+".yaml")
		}
		return ConfigFileName
	}
	if env.ConfigPath != "" {
		rel, err := filepath.Rel(stackDir(env), env.ConfigPath)
		if err != nil {
			return filepath.Base(env.ConfigPath)
		}
		return filepath.ToSlash(rel)
	}
	return ConfigFileName
}

// lockfilePath returns the absolute path the lockfile is read from and
// written to. In --source mode it lands in the apply directory (WorkDir) so
// the shared source tree is never written to; see the table above for the
// other modes. A writer creates its parent directory first, since the
// Toolkit namespace need not exist yet.
func lockfilePath(env *Env) string {
	if env.SourceDir != "" {
		return filepath.Join(env.WorkDir, filepath.FromSlash(LockFileName))
	}
	if env.ConfigPath != "" {
		if inNamespace(env.ConfigPath) {
			return filepath.Join(filepath.Dir(env.ConfigPath), path.Base(LockFileName))
		}
		base := filepath.Base(env.ConfigPath)
		stem := strings.TrimSuffix(base, filepath.Ext(base))
		return filepath.Join(filepath.Dir(env.ConfigPath), stem+".lock.yaml")
	}
	return filepath.Join(env.WorkDir, filepath.FromSlash(LockFileName))
}
