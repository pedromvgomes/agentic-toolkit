package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
)

const syncLong = "Convenience wrapper around `agtk lock`, `agtk fetch`, and\n" +
	"`agtk render`. If " + LockFileName + " is missing, or " + ConfigFileName + "\n" +
	"or a local stack it composes has changed since it was locked, agtk\n" +
	"re-locks against the network. Then it hydrates the cache from the\n" +
	"lockfile and renders the resolved plan to disk under the chosen\n" +
	"scope. --dry-run writes neither the lockfile nor the\n" +
	"render; it still resolves refs and fills the cache.\n" +
	"\n" +
	"In a git repository, a local definition, context file or stack is read only\n" +
	"when git tracks it: `git add` a new one before rendering it.\n" +
	"\n" +
	"Use the individual subcommands (lock / fetch / render) when you\n" +
	"need to run them separately, e.g. in CI where lock and fetch run\n" +
	"in different jobs."

func newSyncSpec() *spec.Command {
	manifest := NewManifestFlags()
	cache := spec.StringFlag("cache", cacheFlagUsage)
	scope := spec.StringFlag("scope", scopeFlagUsage, spec.Default("project"))
	dryRun := spec.BoolFlag("dry-run", dryRunFlagUsage)
	force := spec.BoolFlag("force", forceFlagUsage)
	return &spec.Command{
		Name:        "sync",
		Summary:     "Lock-if-stale, fetch, and render in one shot",
		Description: syncLong,
		Flags:       append(manifest.Flags(), cache, scope, dryRun, force),
		FlagGroups:  []spec.FlagGroup{manifest.Group()},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			env, err := manifest.Env(inv)
			if err != nil {
				return err
			}
			return runSync(ctx, env, cache.Get(inv), scope.Get(inv), dryRun.Get(inv), force.Get(inv))
		},
	}
}

func runSync(ctx context.Context, env *Env, cacheRoot, scopeFlag string, dryRun, force bool) error {
	scope, err := parseScope(scopeFlag)
	if err != nil {
		return err
	}
	target, err := loadResolveInput(env)
	if err != nil {
		return err
	}
	cache, err := buildCache(ctx, cacheRoot)
	if err != nil {
		return err
	}

	digest := target.digest()
	lock, err := freshLock(digest, lockfilePath(env))
	if err != nil {
		return err
	}
	if lock == nil {
		if lock, err = relock(ctx, env, target, cache, digest, dryRun); err != nil {
			return err
		}
	}

	provider := sourcestore.NewFrozenProvider(cache, lock)
	if err := provider.Hydrate(); err != nil {
		return fmt.Errorf("fetch: %w", err)
	}
	plan, err := target.resolve(provider)
	if err != nil {
		return fmt.Errorf("resolve: %w", err)
	}

	return renderPlatforms(ctx, plan, env, scope, dryRun, force)
}

// relock resolves every ref against the network and returns the lockfile that
// pins them, writing it unless dryRun.
func relock(ctx context.Context, env *Env, target *resolveInput, cache *sourcestore.Cache, digest string, dryRun bool) (*lockfile.Lockfile, error) {
	fmt.Fprintln(env.Stdout, "sync: locking against the network")
	plan, err := target.resolve(sourcestore.NewLiveProvider(cache))
	if err != nil {
		return nil, fmt.Errorf("lock: %w", err)
	}
	for _, d := range plan.Diagnostics {
		fmt.Fprintln(env.Stderr, "diag:", d.Message)
	}
	lock, err := plan.Lockfile()
	if err != nil {
		return nil, err
	}
	data, err := marshalLock(lock, digest)
	if err != nil {
		return nil, err
	}
	path := lockfilePath(env)
	if dryRun {
		fmt.Fprintln(env.Stdout, "would write", path)
		return lock, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return lock, writeProjectFile(path, data)
}

// freshLock returns the lockfile when it records digest, that of the manifest
// and local stacks on disk, and nil when it is stale and has to be locked again
// against the network: it is missing, records no digest, or records another.
// Errors that aren't fs.ErrNotExist propagate.
//
// The comparison is over content, because the alternative — which of the two
// files has the later mtime — answers a different question and gets this one
// wrong in both directions. A checkout that writes the manifest after the
// lockfile makes an untouched pair look stale, and re-locking reaches the
// network, so an offline runner fails on a repo whose committed lockfile was
// usable. An edit that preserves timestamps makes a mismatched pair look
// fresh, and sync then renders from pins that no longer describe the manifest
// without printing anything about it.
func freshLock(digest, lockPath string) (*lockfile.Lockfile, error) {
	lock, err := lockfile.ParseFile(lockPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, os.ErrNotExist) ||
			lockfile.IsKind(err, lockfile.ErrIO) {
			return nil, nil
		}
		return nil, err
	}
	// A lockfile recording no digest predates the field. Calling it fresh
	// would carry the mtime era's ambiguity forward for as long as nobody
	// re-locks; calling it stale costs one re-lock and then converges.
	if lock.ConfigDigest != digest {
		return nil, nil
	}
	return lock, nil
}
