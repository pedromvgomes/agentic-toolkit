package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/execcontent"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
	"github.com/pedromvgomes/agentic-toolkit/internal/termsafe"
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
		// Reading a FIFO or device blocks until a writer appears, so only a
		// regular file is opened.
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("--with %s: is not a regular file", p)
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

// reportEphemeral writes to w what the plan's ephemeral stacks change beyond
// adding text: every collision one of them wins, naming winner and loser, and
// every executable definition their closures contribute, naming the stack
// that added it. It reads the whole plan, before any platform narrows it, so
// a hook only one platform renders is still listed. A definition a winner
// narrowed by `platforms:` displaced still renders on the platforms the winner
// excludes, so a collision says where the loser renders, and an executable
// fallback from an ephemeral closure is listed with those platforms. A plan
// without ephemeral stacks, or one whose ephemeral stacks win nothing and add
// nothing executable, writes nothing.
//
// The executable content is listed, not confirmed: every ephemeral stack
// render accepts is a file the person named.
func reportEphemeral(w io.Writer, plan *resolver.Plan) error {
	if len(plan.Ephemeral) == 0 {
		return nil
	}
	var b strings.Builder
	if collisions := plan.EphemeralCollisions(); len(collisions) > 0 {
		fmt.Fprintf(&b, "--with overrides %s:\n", plural(len(collisions), "definition"))
		for _, d := range collisions {
			fmt.Fprintf(&b, "  %s/%s from %s beats the one from %s",
				d.Category.CategoryDir(), d.Name, ephemeralStackLabel(plan, d.StackName), stackLabel(plan, d.OverriddenStack))
			if kept := renderedPlatforms(plan, d.KeptFor); len(kept) > 0 {
				fmt.Fprintf(&b, ", which still renders for %s", joinPlatforms(kept))
			}
			b.WriteString("\n")
		}
	}
	var executable []string
	reapplied := reappliedOverEntry(plan)
	for _, d := range plan.Definitions {
		key := definitionKey{d.Category, d.Name}
		if plan.IsEphemeral(d.StackName) && !reapplied[key] {
			if reason, ok := execcontent.Detect(d.Definition); ok {
				executable = append(executable, fmt.Sprintf("  %s/%s (%s) from %s\n",
					d.Category.CategoryDir(), d.Name, reason, ephemeralStackLabel(plan, d.StackName)))
			}
		}
		if reapplied[key] {
			continue
		}
		for _, fb := range ephemeralFallbacks(plan, d) {
			reason, ok := execcontent.Detect(fb.def.Definition)
			if !ok {
				continue
			}
			executable = append(executable, fmt.Sprintf("  %s/%s (%s, renders for %s) from %s\n",
				d.Category.CategoryDir(), d.Name, reason, joinPlatforms(fb.platforms), ephemeralStackLabel(plan, fb.def.StackName)))
		}
	}
	if len(executable) > 0 {
		fmt.Fprintf(&b, "--with adds %s that run code:\n", plural(len(executable), "definition"))
		b.WriteString(strings.Join(executable, ""))
	}
	if b.Len() == 0 {
		return nil
	}
	_, err := io.WriteString(w, termsafe.Visible(b.String()))
	return err
}

// platformFallback is a definition a winner displaced and the rendered
// platforms it stands in for the winner on.
type platformFallback struct {
	def       resolver.PlannedDefinition
	platforms []definitions.Platform
}

// ephemeralFallbacks returns the fallbacks of d that come from an ephemeral
// closure and render on a platform the plan renders, one entry per stack in
// the order their first platform appears in AllPlatforms. A stack's fallback
// stands in for d on every platform it is recorded for, so it is listed once
// with all of them.
func ephemeralFallbacks(plan *resolver.Plan, d resolver.PlannedDefinition) []platformFallback {
	var out []platformFallback
	index := map[string]int{}
	for _, p := range renderedPlatforms(plan, definitions.AllPlatforms) {
		fb, ok := d.Fallbacks[p]
		if !ok || !plan.IsEphemeral(fb.StackName) {
			continue
		}
		if i, seen := index[fb.StackName]; seen {
			out[i].platforms = append(out[i].platforms, p)
			continue
		}
		index[fb.StackName] = len(out)
		out = append(out, platformFallback{def: fb, platforms: []definitions.Platform{p}})
	}
	return out
}

// renderedPlatforms returns the platforms of ps the plan renders, in the
// order of ps. A platform the plan does not render writes nothing, whatever
// definition stands for it.
func renderedPlatforms(plan *resolver.Plan, ps []definitions.Platform) []definitions.Platform {
	var out []definitions.Platform
	for _, p := range ps {
		if slices.Contains(plan.EffectivePlatforms(), p) {
			out = append(out, p)
		}
	}
	return out
}

// joinPlatforms names platforms for a person, comma-separated.
func joinPlatforms(ps []definitions.Platform) string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = string(p)
	}
	return strings.Join(out, ", ")
}

// definitionKey is a definition's (category, name), the identity the overlay
// merges on.
type definitionKey struct {
	Category definitions.Category
	Name     string
}

// reappliedOverEntry returns the definitions an ephemeral stack wins that the
// entry manifest's closure already renders: every override of the (category,
// name) from the first ephemeral one onward displaced the same file, with the
// same actions, from the same source. Such a definition adds nothing the
// render did not already carry, so it is not listed as added.
//
// A setting is never in the set. Settings fragments merge in StackOrder, so a
// re-applied setting takes the ephemeral stack's later position and overtakes
// any differently named setting that writes the same key.
func reappliedOverEntry(plan *resolver.Plan) map[definitionKey]bool {
	overEntry := map[definitionKey]bool{}
	differs := map[definitionKey]bool{}
	for _, diag := range plan.Diagnostics {
		if diag.Kind != resolver.DiagOverride || diag.Category == definitions.CategorySetting ||
			!plan.IsEphemeral(diag.StackName) {
			continue
		}
		key := definitionKey{diag.Category, diag.Name}
		if !diag.SameDefinition {
			differs[key] = true
		}
		if !plan.IsEphemeral(diag.OverriddenStack) {
			overEntry[key] = true
		}
	}
	for key := range differs {
		delete(overEntry, key)
	}
	return overEntry
}

// oneLine renders an externally supplied label, such as a --with path, on a
// single line: a control character becomes a visible escape, so a newline in
// a file name cannot start a line that reads as agtk's own output.
func oneLine(s string) string {
	if !strings.ContainsFunc(s, unicode.IsControl) {
		return s
	}
	q := strconv.Quote(s)
	return q[1 : len(q)-1]
}

// stackLabel names the stack id for a person: the entry manifest, an
// ephemeral stack by the path given to --with, or a composed stack by its
// identifier.
func stackLabel(plan *resolver.Plan, id string) string {
	if id == "" {
		return "the entry manifest"
	}
	if plan.IsEphemeral(id) {
		return ephemeralStackLabel(plan, id)
	}
	return oneLine(id)
}

// ephemeralStackLabel names a stack in an ephemeral closure by the --with
// path that brought it in, and by its own identifier, without the closure's
// prefix, when it is a stack that path extends.
func ephemeralStackLabel(plan *resolver.Plan, id string) string {
	for _, e := range plan.Ephemeral {
		for _, c := range e.Closure {
			if c != id {
				continue
			}
			if id == e.Identifier {
				return "--with " + oneLine(e.Display)
			}
			if _, member, ok := strings.Cut(id, "]:"); ok {
				id = member
			}
			return oneLine(id) + " (extended by --with " + oneLine(e.Display) + ")"
		}
	}
	return oneLine(id)
}
