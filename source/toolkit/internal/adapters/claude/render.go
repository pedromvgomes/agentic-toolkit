// Package claude renders a resolved resolver.Plan to disk in Claude
// Code's expected layout.
//
// Three ownership models coexist under a single scope-root:
//
//  1. Whole-owned files (skill, agent, command, rule). agtk owns the
//     entire file. A sidecar manifest at <scope-root>/.agtk-manifest.json
//     records which paths were written, their content hashes and which of
//     them are executable; on re-render, files in the manifest can be overwritten freely, files
//     present on disk but absent from the manifest trigger a collision
//     refusal unless Options.Force is set. The write/track machinery
//     behind this model is shared with every other platform adapter via
//     internal/adapters/fsops — this package supplies only the category-
//     to-directory mapping and the per-category frontmatter shape.
//  2. Managed-region files (CLAUDE.md). agtk owns only the region between
//     <!-- BEGIN AGTK MANAGED --> and <!-- END AGTK MANAGED -->; content
//     outside the markers is preserved verbatim. When CLAUDE.md does not
//     exist, project-scope renders create it with just the managed
//     block — CLAUDE.md never reads or references AGENTS.md, which (when
//     a stack also renders for the codex platform) is a wholly separate,
//     independently-generated file.
//  3. Mixed-ownership JSON (settings.json, .mcp.json). agtk owns only
//     the top-level keys it has rendered in each file, recorded in
//     `_meta.agtk.managed`. Each such key is owned as a whole, entries
//     the user wrote under it included; other keys are preserved. MCP
//     servers render to project-scope .mcp.json exclusively — Claude Code does not
//     read project MCP servers from settings.json.
//
// A Workflow Definition renders nothing here: no file, no managed key,
// no manifest entry. The Factory reads its source through
// `agtk workflow show`, which resolves stack layering, so a copy under
// .claude/ would be a second source nothing reads (ADR 0031). A review
// note renders nothing either: it is read by a Review, not by Claude Code
// (ADR 0050).
//
// Bundle companion files (skills/agents) are copied verbatim, execute bit
// included, from PlannedDefinition.SourceFS, walking path.Dir(EntryPath) and skipping
// the entry file itself (which is reconstructed from the parsed
// Definition).
package claude

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/pedromvgomes/agentic-toolkit/internal/adapters/fsops"
	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
)

// Scope picks the render root. Project scope writes under the consumer's
// working directory; user scope writes under ~/.claude.
type Scope int

const (
	// ScopeProject renders into <workdir>/.claude (and <workdir>/CLAUDE.md
	// for instructions).
	ScopeProject Scope = iota
	// ScopeUser renders into ~/.claude (and ~/.claude/CLAUDE.md for
	// instructions).
	ScopeUser
)

// Options configures a render run.
type Options struct {
	// Scope picks the render root. Required.
	Scope Scope

	// ScopeRoot overrides the scope-derived root directory. Empty =
	// derive from Scope. Tests use this to render into a temp dir.
	ScopeRoot string

	// ProjectRoot overrides the project root CLAUDE.md is written to
	// under project scope. Empty = parent of ScopeRoot. Ignored under
	// user scope (CLAUDE.md always lives inside ScopeRoot).
	ProjectRoot string

	// DryRun reports what would change without touching the filesystem.
	// Errors that depend on filesystem state (collision refusal,
	// directory creation, manifest read) are still surfaced.
	DryRun bool

	// Force overrides the whole-owned-file collision refusal: existing
	// files not tracked in the manifest will be overwritten.
	Force bool

	// Stdout receives a per-action summary line for each write/skip.
	// Nil silences output.
	Stdout io.Writer
}

// Render writes plan to disk per opts. Returns errors.Join of all
// failures; partial writes are not rolled back, but collision refusals
// happen up front before any write.
func Render(plan *resolver.Plan, opts Options) error {
	if plan == nil {
		return errors.New("claude: nil plan")
	}
	roots, err := resolveRoots(opts)
	if err != nil {
		return err
	}

	// Plan all whole-owned-file writes first so collisions are surfaced
	// before any filesystem mutation. Settings/CLAUDE.md follow.
	ops, err := planWholeOwned(plan, roots)
	if err != nil {
		return err
	}

	manifest, err := wholeOps.ReadManifest(roots.ScopeRoot)
	if err != nil {
		return err
	}

	if err := wholeOps.CheckContainment(roots.ScopeRoot, ops); err != nil {
		return err
	}
	if !opts.Force {
		if cerrs := wholeOps.DetectCollisions(ops, manifest); len(cerrs) > 0 {
			return errors.Join(cerrs...)
		}
	}

	if opts.DryRun {
		return reportDryRun(opts.Stdout, plan, ops, roots, manifest)
	}

	if err := os.MkdirAll(roots.ScopeRoot, 0o755); err != nil { // #nosec G301 -- 0755: the scope root in the user's repo, meant to be committed
		return fmt.Errorf("claude: mkdir %s: %w", roots.ScopeRoot, err)
	}

	var errs []error
	newManifest := fsops.NewManifestState()
	for _, e := range plan.Ephemeral {
		newManifest.Ephemeral = append(newManifest.Ephemeral, e.Display)
	}
	for _, op := range ops {
		if err := wholeOps.ApplyWholeOp(op, manifest, newManifest, opts.Stdout); err != nil {
			errs = append(errs, err)
		}
	}

	// Stale-cleanup: paths that were tracked last time but are not in
	// this render. Remove only files we own (manifest tracked).
	errs = append(errs, wholeOps.RemoveStale(roots.ScopeRoot, manifest, newManifest, opts.Stdout)...)

	if err := renderInstructions(plan, roots, opts); err != nil {
		errs = append(errs, err)
	}

	if err := renderSettings(plan, roots, opts); err != nil {
		errs = append(errs, err)
	}

	if err := renderMCP(plan, roots, opts); err != nil {
		errs = append(errs, err)
	}

	// A failed step can leave ephemeral content on disk — an unremoved
	// file, a .mcp.json or settings.json still carrying a server or hook —
	// so the previous render's ephemeral stacks stay recorded until a
	// render completes cleanly. Without that, status reads no marker
	// while the content is still live.
	if len(errs) > 0 {
		newManifest.Ephemeral = unionEphemeral(newManifest.Ephemeral, manifest.Ephemeral)
	}

	if err := wholeOps.WriteManifest(roots.ScopeRoot, newManifest); err != nil {
		errs = append(errs, err)
	}

	return errors.Join(errs...)
}

// unionEphemeral returns current followed by each entry of previous that
// current lacks.
func unionEphemeral(current, previous []string) []string {
	seen := make(map[string]bool, len(current))
	for _, e := range current {
		seen[e] = true
	}
	for _, e := range previous {
		if !seen[e] {
			seen[e] = true
			current = append(current, e)
		}
	}
	return current
}

// reportDryRun prints what each whole-owned file's intended action would
// be, plus what a real render would do to the files agtk shares with the
// user (CLAUDE.md, settings.json, .mcp.json), without writing anything.
//
// The mixed-ownership JSON is parsed here for the reason Options.DryRun
// states: a render reads settings.json and .mcp.json whether or not it
// has anything to put in them, so a file that will not parse is a
// failure this preview can see, and reporting success for one previews a
// render that will not happen.
func reportDryRun(stdout io.Writer, plan *resolver.Plan, ops []fsops.WholeOp, roots scopeRoots, manifest fsops.ManifestState) error {
	wholeOps.ReportDryRunWholeOps(stdout, ops, roots.ScopeRoot, manifest)

	hooks, fragments, err := collectSettingsContent(plan, roots)
	if err != nil {
		return err
	}
	settings, err := readSettings(settingsPath(roots))
	if err != nil {
		return err
	}
	var mcps, mcpFile map[string]any
	if roots.Scope == ScopeProject {
		mcps = collectMCPs(plan)
		if mcpFile, err = readSettings(mcpJSONPath(roots)); err != nil {
			return err
		}
	}

	if stdout == nil {
		return nil
	}

	reportInstructions(stdout, plan, roots)
	reportManagedKeys(stdout, settingsPath(roots), len(hooks) > 0 || len(fragments) > 0, settings)
	reportManagedKeys(stdout, mcpJSONPath(roots), len(mcps) > 0, mcpFile)
	return nil
}

// reportInstructions announces what a render would do to CLAUDE.md: write
// the managed region, strip the one the file still has, or neither.
func reportInstructions(stdout io.Writer, plan *resolver.Plan, roots scopeRoots) {
	target := instructionsPath(roots)
	for _, d := range plan.Definitions {
		if d.Category == definitions.CategoryInstruction {
			fmt.Fprintf(stdout, "would update %s (managed region)\n", target)
			return
		}
	}
	existing, err := os.ReadFile(target) // #nosec G304 -- reads the CLAUDE.md a render would update, under the scope root
	if err != nil {
		return
	}
	if _, changed := removeManagedRegion(string(existing)); changed {
		fmt.Fprintf(stdout, "would update %s (clearing managed region)\n", target)
	}
}

// reportManagedKeys announces what a render would do to one mixed-ownership
// JSON file, given whether it has keys to write there and what the file
// holds now.
func reportManagedKeys(stdout io.Writer, path string, writes bool, current map[string]any) {
	switch {
	case writes:
		fmt.Fprintf(stdout, "would update %s (managed top-level keys)\n", path)
	case len(readManagedList(current)) > 0:
		fmt.Fprintf(stdout, "would update %s (clearing managed keys)\n", path)
	}
}

// scopeRoots holds the resolved root directories for a render run.
type scopeRoots struct {
	Scope       Scope
	ScopeRoot   string // <workdir>/.claude or ~/.claude (or override)
	ProjectRoot string // <workdir> or ~/.claude
}

// resolveRoots derives ScopeRoot and ProjectRoot from opts.
func resolveRoots(opts Options) (scopeRoots, error) {
	roots := scopeRoots{Scope: opts.Scope}
	if opts.ScopeRoot != "" {
		roots.ScopeRoot = filepath.Clean(opts.ScopeRoot)
	} else {
		switch opts.Scope {
		case ScopeUser:
			home, err := os.UserHomeDir()
			if err != nil {
				return scopeRoots{}, fmt.Errorf("claude: resolve home dir: %w", err)
			}
			roots.ScopeRoot = filepath.Join(home, ".claude")
		case ScopeProject:
			wd, err := os.Getwd()
			if err != nil {
				return scopeRoots{}, fmt.Errorf("claude: resolve workdir: %w", err)
			}
			roots.ScopeRoot = filepath.Join(wd, ".claude")
		default:
			return scopeRoots{}, fmt.Errorf("claude: unknown scope %d", opts.Scope)
		}
	}
	if opts.ProjectRoot != "" {
		roots.ProjectRoot = filepath.Clean(opts.ProjectRoot)
	} else if opts.Scope == ScopeUser {
		// User scope: CLAUDE.md lives inside ScopeRoot.
		roots.ProjectRoot = roots.ScopeRoot
	} else {
		roots.ProjectRoot = filepath.Dir(roots.ScopeRoot)
	}
	return roots, nil
}
