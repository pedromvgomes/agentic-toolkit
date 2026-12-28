package cli

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/adapters/claude"
	"github.com/pedromvgomes/agentic-toolkit/internal/adapters/codex"
	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
)

const renderLong = "Reads " + ConfigFileName + " and " + LockFileName + ", resolves the plan\n" +
	"against the cache (frozen-lockfile mode), and writes each platform\n" +
	"named in the manifest's platforms: (Claude Code only, when omitted) its\n" +
	"expected layout under the chosen scope:\n" +
	"  - project (default): <workdir>/.claude/ + <workdir>/CLAUDE.md, and\n" +
	"    (when codex is opted in) <workdir>/.agents/ + <workdir>/.codex/\n" +
	"    agents/ + <workdir>/AGENTS.md\n" +
	"  - user:              the same layouts under the home directory\n" +
	"\n" +
	"In a git repository, a local definition, context file or stack is read only\n" +
	"when git tracks it: `git add` a new one before rendering it.\n" +
	"\n" +
	"Whole-owned files (skills, agents, commands, rules) are tracked in a\n" +
	"sidecar .agtk-manifest.json per platform. Existing files not in the\n" +
	"manifest cause a refusal — pass --force to overwrite. In CLAUDE.md agtk\n" +
	"owns the region between its markers and keeps the rest. In\n" +
	".claude/settings.json, .mcp.json and .codex/config.toml it owns each\n" +
	"key it renders, as a whole: a render replaces what you wrote under\n" +
	"that key, or removes the key when it has nothing to put there, and\n" +
	"keeps the keys no render has claimed. A platform taken out of\n" +
	"platforms: is not rendered, so its files are left as they are.\n" +
	"\n" +
	"--with renders a stack over everything else for this run only: its\n" +
	"definitions beat the manifest's stacks and the repo's own content, and a\n" +
	"later --with beats an earlier one. It takes a path, or URL[@ref] naming\n" +
	"a stack file in a repository as <repo>.git/<path>[@<ref>] or\n" +
	"<repo>.git#<name>[@<ref>]. A URL is fetched live and its commit printed;\n" +
	"a ref only a --with stack reaches resolves live too, and one the\n" +
	"lockfile pins keeps its pin. Code fetched live (hooks, MCP servers,\n" +
	"settings, anything carrying hooks:) is listed with its commit and\n" +
	"confirmed with Proceed? [y/N] before anything is written; --yes skips\n" +
	"the question, and without a terminal and without --yes the render fails.\n" +
	"--dry-run lists it and asks nothing. Neither " + ConfigFileName + " nor\n" +
	LockFileName + " is written, and the next render without --with removes\n" +
	"everything it added on the platforms it renders. Project scope only;\n" +
	"refused beside --source and --stack."

func newRenderSpec() *spec.Command {
	manifest := NewManifestFlags()
	cache := spec.StringFlag("cache", cacheFlagUsage)
	scope := spec.StringFlag("scope", scopeFlagUsage, spec.Default("project"))
	dryRun := spec.BoolFlag("dry-run", dryRunFlagUsage)
	force := spec.BoolFlag("force", forceFlagUsage)
	with := spec.StringSliceFlag("with", withFlagUsage, spec.Complete(spec.CompleteFiles()))
	yes := spec.BoolFlag("yes", yesFlagUsage)
	return &spec.Command{
		Name:        "render",
		Summary:     "Render the resolved plan to disk under .claude/",
		Description: renderLong,
		Flags:       append(manifest.Flags(), cache, scope, dryRun, force, with, yes),
		FlagGroups:  []spec.FlagGroup{manifest.Group()},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			if err := checkWithUsage(inv.Env.WorkDir, with.Get(inv), yes.Get(inv), scope.Get(inv),
				manifest.source.Get(inv), manifest.stack.Get(inv)); err != nil {
				return err
			}
			env, err := manifest.Env(inv)
			if err != nil {
				return err
			}
			env.StdinIsTerminal = func() bool { return inv.Env.IsTerminal(spec.Stdin) }
			return codedExit(runRender(ctx, env, cache.Get(inv), scope.Get(inv), dryRun.Get(inv), force.Get(inv), yes.Get(inv), with.Get(inv)))
		},
	}
}

// runRender renders the plan the lockfile pins. Each argument in with is an
// ephemeral stack resolved over the entry manifest; its refs resolve at their
// lockfile pins or, where none matches, live, and the entry manifest's
// through the lockfile alone. Such a plan holds sources no colleague's or
// CI's render composes, so nothing here writes the manifest or the lockfile.
// Executable content resolved live is confirmed, or yes given, before the
// first write.
func runRender(ctx context.Context, env *Env, cacheRoot, scopeFlag string, dryRun, force, yes bool, with []string) error {
	scope, err := parseScope(scopeFlag)
	if err != nil {
		return err
	}
	target, err := loadResolveInput(env)
	if err != nil {
		return err
	}
	lock, err := loadLockfile(env)
	if err != nil {
		return err
	}
	cache, err := buildCache(ctx, cacheRoot)
	if err != nil {
		return err
	}
	ephemeral, err := loadEphemeralStacks(env, cache, lock, with)
	if err != nil {
		return err
	}
	plan, err := target.resolve(sourcestore.NewFrozenProvider(cache, lock), ephemeral...)
	if err != nil {
		return fmt.Errorf("resolve: %w", err)
	}
	if err := gateLiveContent(ctx, env, plan, dryRun, yes); err != nil {
		return err
	}
	if err := reportEphemeral(env.Stderr, plan); err != nil {
		return err
	}
	return renderPlatforms(ctx, plan, env, scope, dryRun, force)
}

// renderPlatforms dispatches plan to the adapter of each platform the entry
// manifest names, joining every failure the way each adapter already joins
// its own internal ones. A platform with no adapter here is a clear error,
// not a silent no-op — it may be a perfectly valid narrowing value on a
// definition's own platforms: allowlist, just not one this render dispatch
// recognizes as a target.
//
// Nothing is written once ctx is done; a render that has started writing runs to
// its end, so an interrupt leaves no half-rendered tree.
//
// Claude renders before Codex whatever order the manifest has: where CLAUDE.md
// is a link to AGENTS.md, Claude writes its region into the file Codex owns
// whole, and Codex has to have the last word on it.
func renderPlatforms(ctx context.Context, plan *resolver.Plan, env *Env, scope claude.Scope, dryRun, force bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var errs []error
	for _, p := range slices.Sorted(slices.Values(plan.EffectivePlatforms())) {
		plan := narrowToPlatform(plan, p)
		switch p {
		case definitions.PlatformClaude:
			opts := claude.Options{
				Scope:  scope,
				DryRun: dryRun,
				Force:  force,
				Stdout: env.Stdout,
			}
			if scope == claude.ScopeProject {
				// Pin the render to the consumer's working directory
				// rather than the renderer's os.Getwd(). Tests inject
				// env.WorkDir to a temp tree.
				opts.ScopeRoot = filepath.Join(env.WorkDir, ".claude")
				opts.ProjectRoot = env.WorkDir
			}
			if err := claude.Render(plan, opts); err != nil {
				errs = append(errs, fmt.Errorf("render (claude): %w", err))
			}
		case definitions.PlatformCodex:
			opts := codex.Options{
				Scope:  codexScope(scope),
				DryRun: dryRun,
				Force:  force,
				Stdout: env.Stdout,
			}
			if scope == claude.ScopeProject {
				opts.ProjectRoot = env.WorkDir
			}
			if err := codex.Render(plan, opts); err != nil {
				errs = append(errs, fmt.Errorf("render (codex): %w", err))
			}
		default:
			errs = append(errs, fmt.Errorf("render: no adapter for platform %q", p))
		}
	}
	return errors.Join(errs...)
}

// narrowToPlatform drops the definitions that declare a platforms:
// allowlist p is not on, so each adapter renders only what was meant for
// it. A definition without the field targets every platform. A dropped
// winner that displaced a definition targeting p is replaced by that
// definition, its fallback for p, so the platform keeps what it had.
//
// This runs per platform rather than inside an adapter because the
// allowlist is a property of the definition, not of any one platform's
// layout: a Claude-only settings fragment is Claude-only whichever
// adapter is asking. With a single render target the field never
// decided anything; with two it is the only thing standing between a
// platform and a neighbour's vocabulary — Claude's permissions block
// written into Codex's config.toml is accepted by nothing and rejected
// by no one.
func narrowToPlatform(plan *resolver.Plan, p definitions.Platform) *resolver.Plan {
	kept := make([]resolver.PlannedDefinition, 0, len(plan.Definitions))
	changed := false
	for _, d := range plan.Definitions {
		if targetsPlatform(d.Definition, p) {
			kept = append(kept, d)
			continue
		}
		changed = true
		if fb, ok := d.Fallbacks[p]; ok {
			kept = append(kept, fb)
		}
	}
	if !changed {
		return plan
	}
	narrowed := *plan
	narrowed.Definitions = kept
	return &narrowed
}

// targetsPlatform reports whether def is meant for p. An empty allowlist
// means every platform, which is what the schema asks authors to leave
// it as unless they are deliberately narrowing.
func targetsPlatform(def definitions.Definition, p definitions.Platform) bool {
	allowed := def.GetCommon().Platforms
	if len(allowed) == 0 {
		return true
	}
	for _, a := range allowed {
		if a == p {
			return true
		}
	}
	return false
}

// codexScope converts the flag-derived claude.Scope into codex's own
// Scope type. The two enums are isomorphic (project/user); parseScope
// stays the single place --scope's string value is validated.
func codexScope(s claude.Scope) codex.Scope {
	if s == claude.ScopeUser {
		return codex.ScopeUser
	}
	return codex.ScopeProject
}

func parseScope(s string) (claude.Scope, error) {
	switch s {
	case "project", "":
		return claude.ScopeProject, nil
	case "user":
		return claude.ScopeUser, nil
	}
	return 0, fmt.Errorf("invalid --scope %q (want project or user)", s)
}
