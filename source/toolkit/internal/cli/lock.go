package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"

	"github.com/goccy/go-yaml"
	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

const (
	lockLong = "Reads " + ConfigFileName + ", resolves every source ref to its current\n" +
		"commit SHA via the network, hydrates the source cache, and writes\n" +
		LockFileName + ". Run this whenever the config changes or you want\n" +
		"to advance pinned refs to their current heads.\n" +
		"\n" +
		"With --frozen, agtk re-resolves but refuses to write: it compares the\n" +
		"would-be lockfile against the on-disk one and exits non-zero on any\n" +
		"difference. Intended as a CI guard alongside `agtk fetch`."
	lockFrozenUsage = "fail if the lockfile would change instead of writing it"
)

func newLockSpec() *spec.Command {
	manifest := NewManifestFlags()
	cache := spec.StringFlag("cache", cacheFlagUsage)
	frozen := spec.BoolFlag("frozen", lockFrozenUsage)
	jsonOut := spec.BoolFlag("json", jsonFlagUsage)
	return &spec.Command{
		Name:        "lock",
		Summary:     "Resolve sources to commit SHAs and write " + LockFileName,
		Description: lockLong,
		Flags:       append(manifest.Flags(), cache, frozen, jsonOut),
		FlagGroups:  []spec.FlagGroup{manifest.Group()},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			env, err := manifest.Env(inv)
			if err != nil {
				return err
			}
			return runLock(ctx, env, cache.Get(inv), frozen.Get(inv), jsonOut.Get(inv))
		},
	}
}

func runLock(ctx context.Context, env *Env, cacheRoot string, frozen, jsonOut bool) error {
	target, err := loadResolveInput(env)
	if err != nil {
		return err
	}
	cache, err := buildCache(ctx, cacheRoot)
	if err != nil {
		return err
	}
	plan, err := target.resolve(sourcestore.NewLiveProvider(cache))
	if err != nil {
		return fmt.Errorf("resolve: %w", err)
	}
	if !jsonOut {
		for _, d := range plan.Diagnostics {
			fmt.Fprintln(env.Stderr, "diag:", d.Message)
		}
	}
	resolved, err := plan.Lockfile()
	if err != nil {
		return err
	}
	data, err := marshalLock(resolved, target.digest())
	if err != nil {
		return err
	}
	path := lockfilePath(env)

	if frozen {
		return runLockFrozen(env, path, data, resolved, jsonOut)
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	if err := writeProjectFile(path, data); err != nil {
		return err
	}
	if jsonOut {
		return writeLockJSON(env, lockJSON{
			Version:  jsonVersion,
			Action:   "wrote",
			Path:     path,
			Lockfile: lockfileJSON(resolved),
		})
	}
	fmt.Fprintln(env.Stdout, "wrote", path)
	return nil
}

// runLockFrozen compares the freshly-resolved lockfile bytes with the
// on-disk one. Equal → success. Different (or missing on-disk file) →
// non-zero exit with a drift report.
func runLockFrozen(env *Env, path string, resolved []byte, lock *lockfile.Lockfile, jsonOut bool) error {
	existing, readErr := os.ReadFile(path) // #nosec G304 -- reads the existing lockfile at the path the invoker named
	switch {
	case errors.Is(readErr, fs.ErrNotExist):
		if jsonOut {
			_ = writeLockJSON(env, lockJSON{
				Version: jsonVersion,
				Action:  "drift",
				Path:    path,
				Drift:   "lockfile missing — run `agtk lock` to create it",
			})
		}
		return fmt.Errorf("--frozen: %s does not exist; run `agtk lock` to create it", path)
	case readErr != nil:
		return fmt.Errorf("read %s: %w", path, readErr)
	}
	if bytes.Equal(existing, resolved) {
		if jsonOut {
			return writeLockJSON(env, lockJSON{
				Version:  jsonVersion,
				Action:   "unchanged",
				Path:     path,
				Lockfile: lockfileJSON(lock),
			})
		}
		fmt.Fprintln(env.Stdout, "lockfile up to date")
		return nil
	}
	if jsonOut {
		_ = writeLockJSON(env, lockJSON{
			Version:  jsonVersion,
			Action:   "drift",
			Path:     path,
			Lockfile: lockfileJSON(lock),
			Drift:    "lockfile would change; run `agtk lock` to update",
		})
	}
	return fmt.Errorf("--frozen: %s would change; run `agtk lock` to update", path)
}

// resolveInput is what one command run resolves against: either a real
// entry manifest or a single named stack (--source --stack). Exactly one
// of manifest/single is set.
type resolveInput struct {
	fsys     fs.FS
	name     string // entry path within fsys
	raw      []byte // the entry file's content
	manifest *stack.EntryManifest
	single   *stack.Stack
	refs     []stack.ExtendsRef // manifest.Stacks, or the named stack's own external sources — for status's diff
}

// loadResolveInput reads whatever this invocation resolves against: a real
// entry manifest by default, or --source --stack's single named stack. The
// returned fs.FS is rooted at the project root, so every path an entry
// manifest names resolves from there, and a stack file's own refs resolve
// from the stack file — see stackDir/entryRelPath.
//
// A *stack.ParseError's Error() includes the path; it is propagated as-is to
// avoid duplicating the path in the rendered message.
func loadResolveInput(env *Env) (*resolveInput, error) {
	// The tree is whatever branch is checked out, so what it may have read
	// is limited to the project's own files.
	fsys, err := projectTree(stackDir(env))
	if err != nil {
		return nil, err
	}
	name := entryRelPath(env)
	configPath := configFilePath(env)
	raw, err := os.ReadFile(configPath) // #nosec G304 -- reads the entry manifest at the path the invoker named
	if err != nil {
		return nil, &stack.ParseError{Path: configPath, Kind: stack.ErrIO, Message: err.Error(), Wrapped: err}
	}
	if env.StackName != "" {
		st, err := stack.ParseInFS(fsys, name)
		if err != nil {
			return nil, err
		}
		return &resolveInput{fsys: fsys, name: name, raw: raw, single: st, refs: externalRefsOf(st)}, nil
	}
	m, err := stack.ParseEntryManifestBytes(configPath, raw)
	if err != nil {
		return nil, err
	}
	return &resolveInput{fsys: fsys, name: name, raw: raw, manifest: m, refs: m.Stacks}, nil
}

// externalRefsOf flattens the external sources a stack composes: its
// `extends:` targets plus every per-category URL entry. A stack rendered on
// its own is the top level, so what a manifest's `stacks:` answers for is
// answered here by the stack's own composition — the path to it is local and
// never pinned, so checking that instead reports clean whatever drifted.
func externalRefsOf(st *stack.Stack) []stack.ExtendsRef {
	var refs []stack.ExtendsRef
	for _, ext := range st.Extends {
		if ext.IsExternal() {
			refs = append(refs, ext)
		}
	}
	for _, cat := range definitions.AllCategories {
		for _, entry := range st.EntriesFor(cat) {
			if !entry.IsExternal() {
				continue
			}
			refs = append(refs, stack.ExtendsRef{
				Raw:  entry.Raw,
				Kind: stack.RefURL,
				URL:  entry.URL,
				Ref:  entry.Ref,
			})
		}
	}
	return refs
}

// resolve dispatches to whichever resolver entry point matches what this
// target holds. with is the ephemeral stacks resolved over an entry manifest;
// a single named stack is resolved on its own and takes none.
func (t *resolveInput) resolve(provider resolver.SourceProvider, with ...resolver.EphemeralStack) (*resolver.Plan, error) {
	if t.manifest != nil {
		return resolver.ResolveWith(t.manifest, t.fsys, provider, with)
	}
	if len(with) > 0 {
		return nil, errors.New("ephemeral stacks resolve over an entry manifest, not over a single named stack")
	}
	return resolver.ResolveStack(t.single, t.fsys, t.name, provider)
}

// buildCache resolves the cache root: explicit override wins, otherwise
// XDG-default location. Every git call made through the cache ends with ctx.
func buildCache(ctx context.Context, override string) (*sourcestore.Cache, error) {
	if override != "" {
		return sourcestore.NewCache(override).Under(ctx), nil
	}
	cache, err := sourcestore.DefaultCache()
	if err != nil {
		return nil, err
	}
	return cache.Under(ctx), nil
}

// digest is what a lockfile records of the files its pins were resolved from:
// the entry manifest and the local stacks it composes, the only files here
// that can name a remote ref. With no local stack it is the digest of the
// manifest alone.
//
// It is taken here rather than in the resolver because it is over the
// manifest's bytes on disk, and the resolver is handed a parsed manifest.
func (t *resolveInput) digest() string {
	var stacks map[string][]byte
	if t.manifest != nil {
		stacks = resolver.LocalStacks(t.manifest.Stacks, "", t.fsys)
	} else {
		stacks = resolver.LocalStacks(t.single.Extends, t.name, t.fsys)
	}
	raw := slices.Clip(t.raw)
	for _, name := range slices.Sorted(maps.Keys(stacks)) {
		raw = fmt.Appendf(raw, "\n%q %s", name, lockfile.Digest(stacks[name]))
	}
	return lockfile.Digest(raw)
}

// marshalLock stamps digest onto lock and renders it.
//
// Every writer goes through here. A lockfile written without the digest is
// indistinguishable from one predating the field, so the next run re-locks
// against the network, writes another digest-less lockfile, and the run after
// that does it again — an unbounded loop that looks exactly like the mtime
// behaviour this replaces.
func marshalLock(lock *lockfile.Lockfile, digest string) ([]byte, error) {
	lock.ConfigDigest = digest
	data, err := yaml.Marshal(lock)
	if err != nil {
		return nil, fmt.Errorf("marshal lockfile: %w", err)
	}
	return data, nil
}
