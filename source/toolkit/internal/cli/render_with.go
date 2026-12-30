package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/execcontent"
	"github.com/pedromvgomes/agentic-toolkit/internal/lockfile"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourceref"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourcestore"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
	"github.com/pedromvgomes/agentic-toolkit/internal/termsafe"
)

const withFlagUsage = "stack to render over everything else for this run only (repeatable; a later one wins): " +
	"a path, resolved against the working directory, or URL[@ref] naming a stack file in a repository as " +
	"<repo>.git/<path>[@<ref>] or <repo>.git#<name>[@<ref>], fetched live. " +
	"A ref only a --with stack reaches resolves live; one the lockfile pins keeps its pin. " +
	"Code fetched live is listed with its commit and confirmed before anything is written (see --yes). " +
	"Neither " + ConfigFileName + " nor " + LockFileName + " is written, so the next render without it removes what it added on the platforms it renders. " +
	"Project scope only; refused beside --source and --stack."

const yesFlagUsage = "render what --with fetched live without asking, even when it runs code; " +
	"without it, a render that would write such code asks at a terminal and fails without one. Only beside --with."

// withArg is one --with argument read as what it names: a local file at
// path, or the stack file at file inside the repository url at ref.
type withArg struct {
	raw  string
	path string
	url  string
	file string
	ref  string
}

// remote reports whether the argument names a stack in a repository.
func (a withArg) remote() bool { return a.url != "" }

// parseWithArg reads one --with argument. One naming an existing file is a
// local path. Otherwise one with a scheme (`https://`, `file://`) or in
// scp's `host:path` form is a URL, as is a scheme-less one an `extends:`
// entry reads as a repository (`host/o/r.git/<path>`, `host/o/r.git#<name>`),
// its ref split off at the rightmost `@` and its stack file named the way an
// `extends:` entry does; anything else is a local path that the load reports
// missing.
//
// A URL carrying userinfo is refused: the argument is kept as given in each
// platform's sidecar and printed by `status`, so a credential in it would be
// written to disk and shown. A URL naming a repository and no file in it is
// refused too, since there is no stack to render. Both refusals are usage
// errors.
func parseWithArg(workDir, raw string) (withArg, error) {
	abs, err := absAgainst(workDir, raw)
	if err != nil {
		return withArg{}, fmt.Errorf("resolve --with %q: %w", raw, err)
	}
	abs = filepath.Clean(abs)
	if _, statErr := os.Lstat(abs); statErr == nil || (!isURLArg(raw) && !isSchemelessURLArg(raw)) {
		return withArg{raw: raw, path: abs}, nil
	}
	shown := oneLine(raw)
	if hasUserinfo(raw) {
		return withArg{}, &flagUsageError{msg: fmt.Sprintf("--with %s carries userinfo; the argument is stored and shown as given, so name the repository without credentials and let git supply them", shown)}
	}
	u, ref, ok := sourceref.ParseShorthand(raw)
	if !ok {
		return withArg{}, &flagUsageError{msg: fmt.Sprintf("--with %s names no repository before its @ref", shown)}
	}
	noFile := &flagUsageError{msg: fmt.Sprintf("--with %s names a repository and no stack file in it; name one as <repo>.git/<path/to/stack.yaml>[@<ref>] or <repo>.git#<name>[@<ref>]", shown)}
	if !strings.Contains(u, gitBoundary) && !strings.Contains(u, "#") {
		return withArg{}, noFile
	}
	ext, err := stack.ParseExtendsRef(u)
	if err != nil {
		return withArg{}, &flagUsageError{msg: fmt.Sprintf("--with %s: %v", shown, err)}
	}
	if ext.Kind != stack.RefURL {
		return withArg{}, noFile
	}
	repo, file, _ := strings.Cut(ext.URL, gitBoundary)
	file = strings.TrimRight(file, "/")
	if file == "" {
		return withArg{}, noFile
	}
	return withArg{raw: raw, url: repo + ".git", file: file, ref: ref}, nil
}

// gitBoundary separates a repository URL from a path inside it.
const gitBoundary = ".git/"

// isURLArg reports whether s has a scheme or is in scp's `host:path` form:
// a colon with no '/' before it.
func isURLArg(s string) bool {
	colon := strings.IndexByte(s, ':')
	return colon > 0 && !strings.ContainsRune(s[:colon], '/')
}

// isSchemelessURLArg reports whether s, which names no existing file, is a
// scheme-less repository reference as an `extends:` entry reads it. A bare
// file name or a relative path is not one.
func isSchemelessURLArg(s string) bool {
	ext, err := stack.ParseExtendsRef(s)
	return err == nil && ext.Kind == stack.RefURL
}

// hasUserinfo reports whether the URL s names a user: an '@' in the
// authority of a URL with a scheme, or an '@' before the host's ':' in
// scp's `user@host:path`, or before the first '/' of a scheme-less
// `user@host/path`. An '@' after the first '/' is the ref.
func hasUserinfo(s string) bool {
	if _, rest, ok := strings.Cut(s, "://"); ok {
		authority, _, _ := strings.Cut(rest, "/")
		return strings.Contains(authority, "@")
	}
	head, _, hasSlash := strings.Cut(s, "/")
	if hasSlash && strings.Contains(head, "@") {
		return true
	}
	at := strings.IndexByte(head, '@')
	return at >= 0 && strings.Contains(head[at:], ":")
}

// checkWithUsage refuses the --with combinations render cannot honour, from
// the flag values alone so nothing is read first. In user scope an ephemeral
// stack's hooks and MCP servers would land in the home directory with no
// later render of this project to remove them; --source and --stack replace
// the entry manifest an ephemeral stack is rendered over. The same file, or
// the same stack of a repository at the same ref, given twice is refused
// rather than applied twice. --yes confirms what a --with stack fetched, so
// it is refused without one.
func checkWithUsage(workDir string, with []string, yes bool, scope, source, stackName string) error {
	if len(with) == 0 {
		if yes {
			return &flagUsageError{msg: "--yes confirms code a --with stack fetched live; it does nothing without --with"}
		}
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
	for _, raw := range with {
		arg, err := parseWithArg(workDir, raw)
		if err != nil {
			return err
		}
		key, what := "path:"+arg.path, "file"
		if arg.remote() {
			key, what = "url:"+arg.url+"/"+arg.file+"@"+arg.ref, "stack at the same ref"
		}
		if first, ok := seen[key]; ok {
			return &flagUsageError{msg: fmt.Sprintf("--with %s names the same %s as --with %s", oneLine(raw), what, oneLine(first))}
		}
		seen[key] = raw
	}
	return nil
}

// loadEphemeralStacks turns each --with argument into the stack the resolver
// walks over the entry manifest, in the order given, each resolving its refs
// through one provider that serves the lockfile's pins and resolves any other
// ref live.
//
// A local path resolves against the working directory. Its filesystem is
// rooted at the nearest directory above the file that holds a Toolkit
// namespace, so a stack in a toolkit checkout reaches that checkout's
// catalog, and at the file's own directory when there is none. A URL is
// fetched live into the cache, whatever the lockfile pins for it, and its
// filesystem is the repository at the commit fetched.
//
// A file that is not there, is a directory, or is an entry manifest rather
// than a stack fails here, naming the argument as given, as does a fetch
// that fails.
func loadEphemeralStacks(env *Env, cache *sourcestore.Cache, lock *lockfile.Lockfile, with []string) ([]resolver.EphemeralStack, error) {
	if len(with) == 0 {
		return nil, nil
	}
	provider := sourcestore.NewLockFirstProvider(cache, lock)
	out := make([]resolver.EphemeralStack, 0, len(with))
	for _, raw := range with {
		arg, err := parseWithArg(env.WorkDir, raw)
		if err != nil {
			return nil, err
		}
		var e resolver.EphemeralStack
		if arg.remote() {
			e, err = fetchEphemeralStack(provider, arg)
		} else {
			e, err = localEphemeralStack(env.WorkDir, arg)
		}
		if err != nil {
			return nil, err
		}
		e.Display = raw
		e.Provider = provider
		out = append(out, e)
	}
	return out, nil
}

// fetchEphemeralStack fetches the repository arg names live and returns its
// stack file as an ephemeral stack carrying the commit it was read at.
func fetchEphemeralStack(provider *sourcestore.LockFirstProvider, arg withArg) (resolver.EphemeralStack, error) {
	shown := oneLine(arg.raw)
	fsys, rr, err := provider.ProvideLive(sourceref.Source{URL: arg.url, Ref: arg.ref})
	if err != nil {
		return resolver.EphemeralStack{}, fmt.Errorf("--with %s: fetch: %w", shown, err)
	}
	info, err := fs.Stat(fsys, arg.file)
	if err != nil {
		return resolver.EphemeralStack{}, fmt.Errorf("--with %s: %s at %s: %w", shown, arg.file, rr.SHA, err)
	}
	if !info.Mode().IsRegular() {
		return resolver.EphemeralStack{}, fmt.Errorf("--with %s: %s at %s is not a regular file", shown, arg.file, rr.SHA)
	}
	raw, err := fs.ReadFile(fsys, arg.file)
	if err != nil {
		return resolver.EphemeralStack{}, fmt.Errorf("--with %s: %w", shown, err)
	}
	if arg.file == ConfigFileName || isEntryManifestBytes(arg.file, raw) {
		return resolver.EphemeralStack{}, fmt.Errorf("--with %s: is an entry manifest, not a stack; name a stack file instead", shown)
	}
	return resolver.EphemeralStack{
		FS:     fsys,
		Path:   arg.file,
		Source: resolver.EphemeralSource{URL: arg.url, Ref: rr.Ref, SHA: rr.SHA, Live: rr.Live},
	}, nil
}

// localEphemeralStack returns the local file arg names as an ephemeral stack.
func localEphemeralStack(workDir string, arg withArg) (resolver.EphemeralStack, error) {
	p, abs := arg.raw, arg.path
	if err := checkProjectFile(workDir, abs); err != nil {
		return resolver.EphemeralStack{}, fmt.Errorf("--with %s: %w", p, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return resolver.EphemeralStack{}, fmt.Errorf("--with %s: %w", p, err)
	}
	if info.IsDir() {
		return resolver.EphemeralStack{}, fmt.Errorf("--with %s: is a directory, not a stack file", p)
	}
	// Reading a FIFO or device blocks until a writer appears, so only a
	// regular file is opened.
	if !info.Mode().IsRegular() {
		return resolver.EphemeralStack{}, fmt.Errorf("--with %s: is not a regular file", p)
	}
	if isEntryManifest(abs) {
		return resolver.EphemeralStack{}, fmt.Errorf("--with %s: is an entry manifest, not a stack; name a stack file instead", p)
	}
	root := ephemeralStackRoot(abs)
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return resolver.EphemeralStack{}, fmt.Errorf("--with %s: %w", p, err)
	}
	fsys, err := projectTree(root)
	if err != nil {
		return resolver.EphemeralStack{}, fmt.Errorf("--with %s: %w", p, err)
	}
	return resolver.EphemeralStack{FS: fsys, Path: filepath.ToSlash(rel)}, nil
}

// isEntryManifestBytes reports whether raw, read from name, fails to parse
// as a stack and parses as an entry manifest.
func isEntryManifestBytes(name string, raw []byte) bool {
	if _, err := stack.ParseBytes(name, raw); err == nil {
		return false
	}
	_, err := stack.ParseEntryManifestBytes(name, raw)
	return err == nil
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
// every executable definition their closures contribute from a local file or
// a pinned ref, naming the stack that added it. An executable definition
// from a source resolved live is gateLiveContent's to list and confirm. It reads the whole plan, before any platform narrows it, so
// a hook only one platform renders is still listed. A definition a winner
// narrowed by `platforms:` displaced still renders on the platforms the winner
// excludes, so a collision says where the loser renders, and an executable
// fallback from an ephemeral closure is listed with those platforms. A plan
// without ephemeral stacks, or one whose ephemeral stacks win nothing and add
// nothing executable, writes nothing.
//
// The executable content listed here is not confirmed: it is in a file the
// person named or at a commit the lockfile pins.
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
		if plan.IsEphemeral(d.StackName) && !reapplied[key] && !d.SourceLive {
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
			if !ok || fb.def.SourceLive {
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

// gateLiveContent writes to env.Stderr every source this run resolved live,
// with the commit it was read at, and every executable definition one of them
// contributes, then asks the person to confirm the executable ones (ADR 0038).
// It runs before anything is written to the repository, so a refusal leaves
// it as it was.
//
// Nothing is asked when no live source contributes executable content, on a
// dry run, which writes nothing to confirm, or with yes. Otherwise standard
// input must be a terminal and the answer `y` or `yes`; either failing is
// exit 1. The question goes to stderr with the list, so a person reading the
// list sees the question beside it wherever stdout is sent.
func gateLiveContent(ctx context.Context, env *Env, plan *resolver.Plan, dryRun, yes bool) error {
	var b strings.Builder
	for _, s := range plan.Sources {
		if s.Live {
			fmt.Fprintf(&b, "--with resolved %s@%s live at %s\n", oneLine(s.URL), oneLine(s.Ref), s.SHA)
		}
	}
	executable := liveExecutable(plan)
	if len(executable) > 0 {
		fmt.Fprintf(&b, "--with fetched %s that run code:\n", plural(len(executable), "definition"))
		b.WriteString(strings.Join(executable, ""))
	}
	if b.Len() > 0 {
		if _, err := io.WriteString(env.Stderr, termsafe.Visible(b.String())); err != nil {
			return err
		}
	}
	if len(executable) == 0 || dryRun || yes {
		return nil
	}
	if !stdinIsTerminal(env) {
		return &exitCodeError{code: 1, err: errors.New("--with fetched code that runs and standard input is not a terminal to confirm it at; " +
			"pass --yes to render it anyway: nothing was written")}
	}
	if !confirmed(ctx, &Env{Stdin: env.Stdin, Stdout: env.Stderr}) {
		if err := ctx.Err(); err != nil {
			return err
		}
		return &exitCodeError{code: 1, err: errors.New("not confirmed: nothing was written")}
	}
	return nil
}

// liveExecutable returns a line for every executable definition the plan
// carries from a source resolved live, naming the stack that added it and the
// commit it was read at: each winner, whatever platforms it narrows to, and
// each fallback standing in for a winner on a platform the plan renders.
func liveExecutable(plan *resolver.Plan) []string {
	var out []string
	for _, d := range plan.Definitions {
		if d.SourceLive {
			if reason, ok := execcontent.Detect(d.Definition); ok {
				out = append(out, fmt.Sprintf("  %s/%s (%s) from %s at %s\n",
					d.Category.CategoryDir(), d.Name, reason, ephemeralStackLabel(plan, d.StackName), d.SourceSHA))
			}
		}
		for _, fb := range ephemeralFallbacks(plan, d) {
			if !fb.def.SourceLive {
				continue
			}
			if reason, ok := execcontent.Detect(fb.def.Definition); ok {
				out = append(out, fmt.Sprintf("  %s/%s (%s, renders for %s) from %s at %s\n",
					d.Category.CategoryDir(), d.Name, reason, joinPlatforms(fb.platforms),
					ephemeralStackLabel(plan, fb.def.StackName), fb.def.SourceSHA))
			}
		}
	}
	return out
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
