package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
)

const syncLong = "Convenience wrapper around `agtk lock`, `agtk fetch`, and\n" +
	"`agtk render`. If " + LockFileName + " is missing, was locked from\n" +
	"a different " + ConfigFileName + ", or lacks a pin a local stack asks\n" +
	"for, agtk re-locks against the network. Then it hydrates the cache\n" +
	"from the lockfile and renders the resolved plan to disk under the\n" +
	"chosen scope. --dry-run writes neither the lockfile nor the\n" +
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
		Run: func(_ context.Context, inv *spec.Invocation) error {
			env, err := manifest.Env(inv)
			if err != nil {
				return err
			}
			return runSync(env, cache.Get(inv), scope.Get(inv), dryRun.Get(inv), force.Get(inv))
		},
	}
}

func runSync(env *Env, cacheRoot, scopeFlag string, dryRun, force bool) error {
	scope, err := parseScope(scopeFlag)
	if err != nil {
		return err
	}
	target, err := loadResolveInput(env)
	if err != nil {
		return err
	}
	cache, err := buildCache(cacheRoot)
	if err != nil {
		return err
	}

	lock, err := freshLock(configFilePath(env), lockfilePath(env))
	if err != nil {
		return err
	}
	var plan *resolver.Plan
	if lock != nil {
		// The manifest's digest says nothing about the local stack files it
		// composes, so a ref one of them gained shows only as a missing pin.
		plan, err = resolveFrozen(target, cache, lock)
		if err != nil && !errors.Is(err, sourcestore.ErrPinNotFound) {
			return err
		}
	}
	if plan == nil {
		if lock, err = relock(env, target, cache, dryRun); err != nil {
			return err
		}
		if plan, err = resolveFrozen(target, cache, lock); err != nil {
			return err
		}
	}

	return renderPlatforms(plan, env, scope, dryRun, force)
}

// relock resolves every ref against the network and returns the lockfile that
// pins them, writing it unless dryRun.
func relock(env *Env, target *resolveInput, cache *sourcestore.Cache, dryRun bool) (*lockfile.Lockfile, error) {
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
	data, err := marshalLock(lock, configFilePath(env))
	if err != nil {
		return nil, err
	}
	path := lockfilePath(env)
	if dryRun {
		fmt.Fprintln(env.Stdout, "would write", path)
		return lock, nil
	}
	return lock, writeProjectFile(path, data)
}

// resolveFrozen fetches what lock pins and resolves target against those pins
// alone.
func resolveFrozen(target *resolveInput, cache *sourcestore.Cache, lock *lockfile.Lockfile) (*resolver.Plan, error) {
	provider := sourcestore.NewFrozenProvider(cache, lock)
	if err := provider.Hydrate(); err != nil {
		return nil, fmt.Errorf("fetch: %w", err)
	}
	plan, err := target.resolve(provider)
	if err != nil {
		return nil, fmt.Errorf("resolve: %w", err)
	}
	return plan, nil
}

// freshLock returns the lockfile when it describes the manifest on disk, and
// nil when it is stale and has to be locked again against the network: it is
// missing, records no manifest digest, or records one that does not match.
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
func freshLock(configPath, lockPath string) (*lockfile.Lockfile, error) {
	cfg, err := os.ReadFile(configPath) // #nosec G304 -- reads the entry manifest at the path the invoker named
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", configPath, err)
	}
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
	if lock.ConfigDigest != lockfileConfigDigest(cfg) {
		return nil, nil
	}
	return lock, nil
}

// lockfileConfigDigest is the digest recorded in a lockfile for the entry
// manifest that produced it.
func lockfileConfigDigest(config []byte) string { return lockfile.Digest(config) }
