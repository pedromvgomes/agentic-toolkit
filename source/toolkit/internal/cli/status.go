package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/adapters/claude"
	"github.com/pedromvgomes/agentic-toolkit/internal/adapters/codex"
	"github.com/pedromvgomes/agentic-toolkit/internal/adapters/fsops"
	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
	"github.com/pedromvgomes/agentic-toolkit/internal/termsafe"
)

const statusLong = "Compares three pairs and surfaces any drift:\n" +
	"  - config vs lockfile     — sources in " + ConfigFileName + " missing or\n" +
	"                             changed in " + LockFileName + "\n" +
	"  - lockfile vs cache      — pinned SHAs missing locally (run `agtk fetch`)\n" +
	"  - rendered state vs plan — files agtk would create/modify/remove on next\n" +
	"                             `agtk render` (manifest-tracked files only;\n" +
	"                             settings.json/CLAUDE.md drift is summarized,\n" +
	"                             not byte-diffed, and .codex/config.toml is\n" +
	"                             not compared)\n" +
	"\n" +
	"A Codex line opens with `codex:` and its path is relative to the project\n" +
	"root, the home directory under --scope user. A Claude path is relative to\n" +
	".claude/.\n" +
	"\n" +
	"A stack rendered with `agtk render --with` is reported as live until the\n" +
	"next `agtk render` without it, even when it changed no tracked file. Status\n" +
	"reads that record from the Claude and the Codex sidecar manifests, whether\n" +
	"or not platforms: still names the platform.\n" +
	"\n" +
	"Exits 0 when all three buckets are clean; non-zero otherwise."

func newStatusSpec() *spec.Command {
	manifest := NewManifestFlags()
	cache := spec.StringFlag("cache", cacheFlagUsage)
	scope := spec.StringFlag("scope", scopeFlagUsage, spec.Default("project"))
	jsonOut := spec.BoolFlag("json", jsonFlagUsage)
	return &spec.Command{
		Name:        "status",
		Summary:     "Report drift between config, lockfile, cache, and rendered state",
		Description: statusLong,
		Flags:       append(manifest.Flags(), cache, scope, jsonOut),
		FlagGroups:  []spec.FlagGroup{manifest.Group()},
		Run: func(_ context.Context, inv *spec.Invocation) error {
			env, err := manifest.Env(inv)
			if err != nil {
				return err
			}
			err = runStatus(env, cache.Get(inv), scope.Get(inv), jsonOut.Get(inv))
			if errors.Is(err, errStatusDrift) {
				// The bucket report is already printed; the error only sets the exit code.
				return spec.Coded(1, spec.Reported(err))
			}
			return err
		},
	}
}

func runStatus(env *Env, cacheRoot, scopeFlag string, jsonOut bool) error {
	scope, err := parseScope(scopeFlag)
	if err != nil {
		return err
	}

	target, err := loadResolveInput(env)
	if err != nil {
		return err
	}
	lock, lockErr := loadLockfileIfPresent(env)
	cache, err := buildCache(cacheRoot)
	if err != nil {
		return err
	}

	bucket1 := diffSourcesVsLockfile(target.refs, lock, lockErr)

	var (
		bucket2 []string
		bucket3 []string
		render  *claude.Drift
	)

	// Bucket 2 + 3 require a lockfile to compute. If absent, surface
	// that fact in bucket 1 and skip the rest.
	if lock != nil {
		bucket2 = diffLockfileVsCache(lock, cache)

		// Re-resolve from the cache to drive the render-state diff.
		// Resolver errors are non-fatal here — we surface them as drift
		// rather than aborting the status report.
		plan, rerr := target.resolve(sourcestore.NewFrozenProvider(cache, lock))
		if rerr != nil {
			bucket3 = []string{fmt.Sprintf("resolve: %v", rerr)}
		} else {
			var (
				d      claude.Drift
				cx     fsops.Drift
				failed []string
			)
			diffFailed := func(err error) {
				if err != nil {
					failed = append(failed, termsafe.Visible(fmt.Sprintf("diff: %v", err)))
				}
			}
			// A Claude diff of a plan that does not target Claude reports
			// every whole-owned file as one it would write.
			if slices.Contains(plan.EffectivePlatforms(), definitions.PlatformClaude) {
				scopeRoot, projectRoot := renderRoots(env.WorkDir, scope)
				var err error
				d, err = claude.Diff(narrowToPlatform(plan, definitions.PlatformClaude), claude.Options{
					Scope:       scope,
					ScopeRoot:   scopeRoot,
					ProjectRoot: projectRoot,
				})
				diffFailed(err)
			}
			if slices.Contains(plan.EffectivePlatforms(), definitions.PlatformCodex) {
				var err error
				cx, err = codex.Diff(narrowToPlatform(plan, definitions.PlatformCodex), codexOptions(env.WorkDir, scope))
				diffFailed(err)
				d.Ephemeral = unionStacks(d.Ephemeral, cx.Ephemeral)
			}
			render = &d
			left, err := ephemeralOnDroppedPlatforms(plan, env.WorkDir, scope)
			diffFailed(err)
			bucket3 = slices.Concat(formatRenderDrift(d.Drift, cx), left, failed)
		}
	}

	clean := len(bucket1) == 0 && len(bucket2) == 0 && len(bucket3) == 0

	if jsonOut {
		out := statusJSON{
			Version: jsonVersion,
			Clean:   clean,
			Drift: driftJSON{
				ConfigVsLockfile: nilToEmpty(bucket1),
				LockfileVsCache:  nilToEmpty(bucket2),
				Render:           nilToEmpty(bucket3),
			},
		}
		if err := writeJSON(env, out); err != nil {
			return err
		}
		if !clean {
			return errStatusDrift
		}
		return nil
	}

	printStatusBuckets(env, bucket1, bucket2, bucket3, render)
	if !clean {
		return errStatusDrift
	}
	fmt.Fprintln(env.Stdout, "ok")
	return nil
}

// errStatusDrift is the sentinel returned when status finds drift. The
// bucket lists already explain the drift, so the command reports it as
// already printed and the App prints no `agtk:` error line for it.
var errStatusDrift = errors.New("status: drift detected")

// loadLockfileIfPresent is a softer variant of loadLockfile: a missing
// file returns (nil, fs.ErrNotExist). Other parse errors propagate.
func loadLockfileIfPresent(env *Env) (*lockfile.Lockfile, error) {
	path := lockfilePath(env)
	lock, err := lockfile.ParseFile(path)
	if err == nil {
		return lock, nil
	}
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, os.ErrNotExist) {
		return nil, fs.ErrNotExist
	}
	return nil, fmt.Errorf("read %s: %w", path, err)
}

// diffSourcesVsLockfile flags every URL among the top-level refs — the entry
// manifest's `stacks:`, or the named stack's own external sources — that is
// missing or has a divergent ref in the lockfile. Sources in the lockfile but
// not among those refs are not flagged here — they are normal artifacts of
// recursive extends resolution recorded at lock time.
//
// Local-path stacks don't reach the network and don't appear in the
// lockfile, so they are skipped. Recursive extends inside imported stacks
// are also skipped: status only inspects the top level, so a missing pin for
// a transitive import will surface in the next bucket (lockfile vs cache) as
// a fetch error instead.
func diffSourcesVsLockfile(refs []stack.ExtendsRef, lock *lockfile.Lockfile, lockErr error) []string {
	if lock == nil {
		if errors.Is(lockErr, fs.ErrNotExist) {
			return []string{LockFileName + " missing — run `agtk lock`"}
		}
		return []string{fmt.Sprintf("lockfile: %v", lockErr)}
	}
	byKey := map[string]string{} // url@ref -> sha
	for _, s := range lock.Sources {
		byKey[s.URL+"@"+s.Ref] = s.SHA
	}
	byURL := map[string][]string{}
	for _, s := range lock.Sources {
		byURL[s.URL] = append(byURL[s.URL], s.Ref)
	}

	var drift []string
	check := func(url, ref string) {
		if url == "" {
			return
		}
		if _, ok := byKey[url+"@"+ref]; ok {
			return
		}
		if ref == "" {
			if pins := byURL[url]; len(pins) == 1 {
				return
			}
		}
		drift = append(drift, fmt.Sprintf("source %s@%s not pinned in lockfile", url, displayRef(ref)))
	}

	for _, ref := range refs {
		if !ref.IsExternal() {
			continue
		}
		repoURL, _ := splitGitURLForStatus(ref.URL)
		check(repoURL, ref.Ref)
	}

	return drift
}

// splitGitURLForStatus mirrors resolver.splitGitURL — local copy to
// avoid an import cycle.
func splitGitURLForStatus(u string) (repoURL, inRepoPath string) {
	const sep = ".git/"
	for i := 0; i+len(sep) <= len(u); i++ {
		if u[i:i+len(sep)] == sep {
			return u[:i+len(".git")], u[i+len(sep):]
		}
	}
	return u, ""
}

// diffLockfileVsCache reports each pinned source whose worktree is
// absent from the cache.
func diffLockfileVsCache(lock *lockfile.Lockfile, cache *sourcestore.Cache) []string {
	var drift []string
	for _, s := range lock.Sources {
		if !cache.HasSource(s.URL, s.SHA) {
			drift = append(drift, fmt.Sprintf("source %s@%s (%s) missing from cache — run `agtk fetch`", s.URL, s.Ref, shortSHA(s.SHA)))
		}
	}
	return drift
}

// unionStacks returns a followed by each stack of b that a lacks. A stack
// whose definitions reach only config.toml or AGENTS.md leaves no mark in the
// Claude sidecar, and one rendered for both platforms is named once.
func unionStacks(a, b []string) []string {
	out := slices.Clone(a)
	for _, e := range b {
		if !slices.Contains(out, e) {
			out = append(out, e)
		}
	}
	return out
}

// codexOptions points the Codex adapter at the roots a render of workDir under
// scope writes.
func codexOptions(workDir string, scope claude.Scope) codex.Options {
	opts := codex.Options{Scope: codexScope(scope)}
	if scope == claude.ScopeProject {
		opts.ProjectRoot = workDir
	}
	return opts
}

// ephemeralOnDroppedPlatforms returns one drift line for each platform the
// plan does not target whose sidecar still records an ephemeral stack. Its
// hooks and MCP servers stay configured until a render includes the platform.
// The line gives no manifest edit: a plan of --stack alone read no manifest,
// and naming one platform in an absent `platforms:` drops the default one.
func ephemeralOnDroppedPlatforms(plan *resolver.Plan, workDir string, scope claude.Scope) ([]string, error) {
	var out []string
	for _, p := range []definitions.Platform{definitions.PlatformClaude, definitions.PlatformCodex} {
		if slices.Contains(plan.EffectivePlatforms(), p) {
			continue
		}
		var (
			recorded []string
			err      error
		)
		if p == definitions.PlatformClaude {
			scopeRoot, projectRoot := renderRoots(workDir, scope)
			recorded, err = claude.Ephemeral(claude.Options{Scope: scope, ScopeRoot: scopeRoot, ProjectRoot: projectRoot})
		} else {
			recorded, err = codex.Ephemeral(codexOptions(workDir, scope))
		}
		// No render of this project wrote a sidecar that lies outside it.
		if errors.Is(err, fsops.ErrOutsideProject) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if len(recorded) > 0 {
			out = append(out, fmt.Sprintf("ephemeral stack live on %s: %s — stays until an `agtk render` that includes %s", p, showEphemeral(recorded), p))
		}
	}
	return out, nil
}

// showEphemeral lists ephemeral stacks on one line, safe for a terminal.
func showEphemeral(stacks []string) string {
	shown := make([]string, len(stacks))
	for i, e := range stacks {
		shown[i] = oneLine(e)
	}
	return termsafe.Visible(strings.Join(shown, ", "))
}

// formatRenderDrift turns the two adapters' drift into one human-readable line
// per affected file, Claude's first. A Codex line says so, since its path is
// relative to a different root. The stacks of claudeDrift are the live ones of
// both.
func formatRenderDrift(claudeDrift, codexDrift fsops.Drift) []string {
	out := append(driftLines("", claudeDrift), driftLines("codex: ", codexDrift)...)
	if len(claudeDrift.Ephemeral) > 0 {
		out = append(out, "ephemeral stack live: "+showEphemeral(claudeDrift.Ephemeral)+" — `agtk render` removes it")
	}
	return out
}

// driftLines returns the sorted lines of d's files, each opened with prefix. A
// path comes from a sidecar a repository can commit, so it is shown on one line
// and safe for a terminal.
func driftLines(prefix string, d fsops.Drift) []string {
	var out []string
	for _, group := range []struct {
		what  string
		paths []string
	}{
		{"would write ", d.New},
		{"would update ", d.Modified},
		{"tracked file missing on disk: ", d.Missing},
		{"would remove ", d.Stale},
	} {
		for _, p := range group.paths {
			out = append(out, prefix+group.what+termsafe.Visible(oneLine(p)))
		}
	}
	sort.Strings(out)
	return out
}

func printStatusBuckets(env *Env, b1, b2, b3 []string, render *claude.Drift) {
	printBucket(env, "config vs lockfile", b1)
	printBucket(env, "lockfile vs cache", b2)
	printBucket(env, "rendered state", b3)
	if render != nil {
		if render.HasInstructions {
			fmt.Fprintln(env.Stdout, "  CLAUDE.md: managed region present in plan")
		}
		if render.HasSettings {
			fmt.Fprintln(env.Stdout, "  settings.json: managed top-level keys present in plan")
		}
	}
}

func printBucket(env *Env, name string, lines []string) {
	fmt.Fprintf(env.Stdout, "%s:\n", name)
	if len(lines) == 0 {
		fmt.Fprintln(env.Stdout, "  clean")
		return
	}
	for _, l := range lines {
		fmt.Fprintf(env.Stdout, "  - %s\n", l)
	}
}

// renderRoots derives the same scope roots the renderer uses so status
// reads the right manifest.
func renderRoots(workDir string, scope claude.Scope) (scopeRoot, projectRoot string) {
	switch scope {
	case claude.ScopeProject:
		return filepath.Join(workDir, ".claude"), workDir
	case claude.ScopeUser:
		// Return empty strings so resolveRoots falls back to ~/.claude.
		return "", ""
	}
	return "", ""
}

func displayRef(ref string) string {
	if ref == "" {
		return "<default>"
	}
	return ref
}

func nilToEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
