package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"go.vipengele.org/cli/spec"
)

// ManifestFlags are the --config, --source and --stack flags that choose the
// entry manifest a command reads. The App's root takes no flags of its own, so
// every top-level command that reads a manifest declares them, inherited by its
// subcommands, and every runnable command among them lists Group.
type ManifestFlags struct {
	config *spec.FlagOf[string]
	source *spec.FlagOf[string]
	stack  *spec.FlagOf[string]
}

// ManifestPaths are the manifest flags as a command acts on them: ConfigPath
// and SourceDir absolute, or empty when the flag is not given.
type ManifestPaths struct {
	// ConfigPath is the entry manifest to read; render output still goes to
	// the working directory. Empty means <WorkDir>/.agentic-toolkit/
	// manifest.yaml. paths.go derives the project root and lockfile from it.
	ConfigPath string
	// SourceDir is a toolkit source tree to apply from as if agtk were run
	// there; the lockfile and render output land in the working directory.
	SourceDir string
	// StackName names a stack under SourceDir/stacks to apply instead of the
	// source's own entry manifest.
	StackName string
}

// NewManifestFlags returns the manifest flags, each inherited by the
// subcommands of the command that declares them.
func NewManifestFlags() *ManifestFlags {
	return &ManifestFlags{
		config: spec.StringFlag("config",
			"path to the entry manifest (default: ./"+ConfigFileName+"). Inside a "+NamespaceDir+"/ directory, paths resolve from that directory's parent and the lockfile is "+LockFileName+" there; anywhere else, paths resolve from the file's own directory and the lockfile is <name>.lock.yaml beside it. Render output still goes to the working directory.",
			spec.Inherited(), spec.Complete(spec.CompleteFiles())),
		source: spec.StringFlag("source",
			"path to a toolkit source tree (with .agentic-toolkit/catalog/) to apply from, as if agtk were run there. Output and lockfile go to the working directory. Mutually exclusive with --config.",
			spec.Inherited(), spec.Complete(spec.CompleteDirs())),
		stack: spec.StringFlag("stack",
			"optional named stack to apply from --source (resolves to <source>/.agentic-toolkit/catalog/stacks/<stack>.yaml instead of the source's "+ConfigFileName+").",
			spec.Inherited()),
	}
}

// Flags are the flags to declare on the command that owns them.
func (m *ManifestFlags) Flags() []spec.Flag {
	return []spec.Flag{m.config, m.source, m.stack}
}

// Group refuses --config beside --source: the one names a manifest, the other
// a tree the manifest is found in, and nothing reconciles the two.
func (m *ManifestFlags) Group() spec.FlagGroup {
	return spec.FlagGroup{Kind: spec.MutuallyExclusive, Flags: []string{"config", "source"}}
}

// Resolve reads the flags inv was given. --stack without --source is a usage
// error, since a stack is named within a source tree. A relative --config or
// --source resolves against the invocation's working directory, so a command
// downstream never depends on where the process happens to run.
func (m *ManifestFlags) Resolve(inv *spec.Invocation) (ManifestPaths, error) {
	p := ManifestPaths{
		ConfigPath: m.config.Get(inv),
		SourceDir:  m.source.Get(inv),
		StackName:  m.stack.Get(inv),
	}
	if p.StackName != "" && p.SourceDir == "" {
		return ManifestPaths{}, &flagUsageError{msg: "--stack requires --source <dir>"}
	}
	config, err := absAgainst(inv.Env.WorkDir, p.ConfigPath)
	if err != nil {
		return ManifestPaths{}, fmt.Errorf("resolve --config %q: %w", p.ConfigPath, err)
	}
	source, err := absAgainst(inv.Env.WorkDir, p.SourceDir)
	if err != nil {
		return ManifestPaths{}, fmt.Errorf("resolve --source %q: %w", p.SourceDir, err)
	}
	p.ConfigPath, p.SourceDir = config, source
	return p, nil
}

// Env builds the Env a command body runs against: the invocation's streams and
// working directory with the manifest flags it was given resolved onto it.
// Without --config or --source it refuses a working tree holding agtk's
// configuration or content outside the Toolkit namespace (refuseLegacyLayout),
// so every command that reads the manifest names the move instead of acting
// as though the repo had none.
func (m *ManifestFlags) Env(inv *spec.Invocation) (*Env, error) {
	p, err := m.Resolve(inv)
	if err != nil {
		return nil, err
	}
	if p.ConfigPath == "" && p.SourceDir == "" {
		workDir := inv.Env.WorkDir
		if workDir == "" {
			if workDir, err = os.Getwd(); err != nil {
				return nil, fmt.Errorf("locate the working directory: %w", err)
			}
		}
		if err := refuseLegacyLayout(workDir); err != nil {
			return nil, err
		}
	}
	return &Env{
		Stdin:      inv.Env.Stdin,
		Stdout:     inv.Env.Stdout,
		Stderr:     inv.Env.Stderr,
		WorkDir:    inv.Env.WorkDir,
		ConfigPath: p.ConfigPath,
		SourceDir:  p.SourceDir,
		StackName:  p.StackName,
	}, nil
}

// absAgainst returns path absolute, a relative one joined to workDir. An empty
// path stays empty, and an empty workDir is the process's own, as spec.Env
// defines it.
func absAgainst(workDir, path string) (string, error) {
	if path == "" || filepath.IsAbs(path) {
		return path, nil
	}
	if workDir != "" {
		path = filepath.Join(workDir, path)
	}
	return filepath.Abs(path)
}

// flagUsageError is a combination of flags a FlagGroup cannot express. It
// prints as its own message and unwraps to a spec.UsageError, which is what
// makes the App exit 2 for it; the UsageError's own text, which is about
// interactive input, is never printed, because the message does not end with
// it.
type flagUsageError struct {
	msg string
}

func (e *flagUsageError) Error() string { return e.msg }

func (e *flagUsageError) Unwrap() error { return &spec.UsageError{Question: e.msg} }
