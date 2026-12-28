package resolver

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"reflect"
	"sort"
	"strings"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/sourceref"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

// Resolve walks an entry manifest against the SourceProvider and returns
// a Plan.
//
// entry is the parsed entry manifest (the consumer's
// .agentic-toolkit/manifest.yaml). projectFS is rooted at the project root,
// the directory that holds .agentic-toolkit/, and every path the entry
// manifest names — its convention root, `context:`, `stacks:` local paths —
// resolves from projectFS's root, wherever in it the manifest itself sits. A
// stack reached through `stacks:` resolves its own refs relative to its own
// file. Tests can pass arbitrary fs.FS values; the CLI passes
// the project root behind sourcestore.GuardLinks.
//
// On any failure during DAG traversal or definition resolution, errors
// are joined and no Plan is returned. A failure to provide a source is
// surfaced as an error against the entry that triggered the fetch; the
// resolver continues with the rest of the work to give a complete
// failure picture.
func Resolve(entry *stack.EntryManifest, projectFS fs.FS, provider SourceProvider) (*Plan, error) {
	return resolveEntryManifest(entry, projectFS, provider, modeRepo)
}

// ResolveCatalog resolves every Definition under catalog in fsys, the
// directory stacks name their bare entries under, as Resolve scans an entry
// manifest's convention root. Unlike a repo's own root, a catalog holds the
// review notes its stacks list, so each one is parsed and its includes are
// resolved against the Definitions the catalog holds rather than refused.
func ResolveCatalog(catalog string, fsys fs.FS, provider SourceProvider) (*Plan, error) {
	return resolveEntryManifest(&stack.EntryManifest{Root: catalog}, fsys, provider, modeCatalog)
}

// resolveMode is what a resolve of an entry manifest is for, which decides
// what its stacks and its root contribute.
type resolveMode int

const (
	// modeRepo resolves everything a render needs; the manifest's root is the
	// repo's own, whose review notes are refused.
	modeRepo resolveMode = iota
	// modeCatalog is modeRepo with the root a catalog, whose review notes are
	// resolved.
	modeCatalog
	// modeNotes resolves the stacks' review notes and what they include, and
	// nothing else: see ResolveReviewNotes.
	modeNotes
)

// resolveEntryManifest is Resolve, with mode deciding what the walk
// resolves.
func resolveEntryManifest(entry *stack.EntryManifest, projectFS fs.FS, provider SourceProvider, mode resolveMode) (*Plan, error) {
	return resolveEntryManifestWith(entry, projectFS, provider, mode, nil)
}

// ResolveWith is Resolve with ephemeral stacks applied over the entry
// manifest, in the order given (ADR 0038).
//
// Each one is walked after the entry manifest, its own root included, so
// its definitions beat the consumer's own, and a later one beats an earlier
// one. Every walk starts with a fresh visited set and prefixes every
// identifier in its closure with "with[<index>]:": a stack the entry
// manifest already composes is applied again rather than skipped, so its
// definitions win over same-named local ones too. Refs in an ephemeral
// stack's closure resolve through its own Provider (lock-first, live on a
// miss), or through provider when it names none; a ref that provider cannot
// serve fails, naming the ephemeral
// stack and the entry that asked for it. The entry manifest's refs resolve
// through provider alone, so what an ephemeral stack's provider resolves
// differently never changes the commit an entry manifest's ref is read at.
//
// `requires:` is pulled in once every stack has been walked; a definition
// pulled in for an ephemeral stack's definition carries that stack's
// identifier.
func ResolveWith(entry *stack.EntryManifest, projectFS fs.FS, provider SourceProvider, with []EphemeralStack) (*Plan, error) {
	return resolveEntryManifestWith(entry, projectFS, provider, modeRepo, with)
}

// resolveEntryManifestWith is resolveEntryManifest followed by a walk of
// each ephemeral stack in with.
func resolveEntryManifestWith(entry *stack.EntryManifest, projectFS fs.FS, provider SourceProvider, mode resolveMode, with []EphemeralStack) (*Plan, error) {
	if entry == nil {
		return nil, errors.New("resolver: nil entry manifest")
	}
	if projectFS == nil {
		return nil, errors.New("resolver: nil projectFS")
	}
	if provider == nil {
		return nil, errors.New("resolver: nil SourceProvider")
	}

	st := newTraversalState(provider)
	st.mode = mode
	st.platforms = entry.EffectivePlatforms()
	if mode == modeCatalog {
		// A catalog is published for consumers on any platform.
		st.platforms = definitions.AllPlatforms
	}

	// The entry manifest uses the empty string as its identifier and "" for
	// its source URL/Ref (it lives in the consumer's local FS, not in any
	// fetched source). Its FilePathInFS is empty, which joinFromFile reads
	// as the FS root: that is what makes the paths it names project-root
	// relative.
	entryCtx := stackCtx{
		Identifier: "",
		SourceURL:  "",
		SourceRef:  "",
		FS:         projectFS,
	}
	st.loadEntry(entry, entryCtx)
	for i, e := range with {
		st.loadEphemeral(i, e)
	}
	if mode != modeNotes {
		st.pullInRequirements()
	}

	if len(st.errs) > 0 {
		return nil, errors.Join(st.errs...)
	}

	return st.buildPlan(entry), nil
}

// ResolveStack walks a single stack — not an entry manifest — against the
// SourceProvider and returns a Plan. Used for `--stack <name>`, where the
// named stack renders on its own with no consumer entry manifest in play;
// convention scanning is an entry-manifest-only concept a bare stack does
// not have, so none applies here. A stack resolved on its own renders for
// Claude, as a Plan with no entry manifest does.
func ResolveStack(st *stack.Stack, stFS fs.FS, stPathInFS string, provider SourceProvider) (*Plan, error) {
	return ResolveStackFor(st, stFS, stPathInFS, provider, []definitions.Platform{definitions.PlatformClaude})
}

// ResolveStackFor is ResolveStack rendering for platforms: only a fallback
// standing in on one of them has its requirements pulled in. A stack a
// catalog publishes is consumed on any platform, so resolving one for what
// it reaches passes definitions.AllPlatforms.
func ResolveStackFor(st *stack.Stack, stFS fs.FS, stPathInFS string, provider SourceProvider, platforms []definitions.Platform) (*Plan, error) {
	if st == nil {
		return nil, errors.New("resolver: nil stack")
	}
	if stFS == nil {
		return nil, errors.New("resolver: nil stFS")
	}
	if provider == nil {
		return nil, errors.New("resolver: nil SourceProvider")
	}

	s := newTraversalState(provider)
	s.platforms = platforms

	// The stack being resolved is the entry point, so it carries the
	// entry-level identity: empty identifier, no source URL/Ref.
	ctx := stackCtx{
		Identifier:   "",
		SourceURL:    "",
		SourceRef:    "",
		FS:           stFS,
		FilePathInFS: stPathInFS,
	}
	if err := s.loadStack(st, ctx); err != nil {
		s.errs = append(s.errs, err)
	}
	s.pullInRequirements()

	if len(s.errs) > 0 {
		return nil, errors.Join(s.errs...)
	}

	return s.buildPlan(nil), nil
}

// buildPlan collects the traversal's winners into a Plan. entry is nil for
// a stack-only resolve (ResolveStack) — Plan.EntryManifest is then
// genuinely nil, not a synthetic stand-in.
func (s *traversalState) buildPlan(entry *stack.EntryManifest) *Plan {
	defs := make([]PlannedDefinition, 0, len(s.overlay))
	for _, w := range s.overlay {
		d := w.planned()
		for p, fb := range w.fallbacks {
			if d.Fallbacks == nil {
				d.Fallbacks = map[definitions.Platform]PlannedDefinition{}
			}
			d.Fallbacks[p] = fb.planned()
		}
		defs = append(defs, d)
	}
	sort.Slice(defs, func(i, j int) bool {
		if defs[i].Category != defs[j].Category {
			return defs[i].Category < defs[j].Category
		}
		return defs[i].Name < defs[j].Name
	})

	// Order sources: SourceStack first (in visit order), then
	// SourceDefinition sorted by (URL, Ref).
	return &Plan{
		EntryManifest: entry,

		StackOrder:  s.order,
		Sources:     s.orderedSources(),
		Definitions: defs,
		Diagnostics: s.diags,
		Ephemeral:   s.ephemeral,
	}
}

// loadEphemeral walks the ephemeral stack e, the index-th one given, after
// everything before it, and records it for the Plan. Its errors are
// prefixed with e.Display, the only name the person gave it.
func (s *traversalState) loadEphemeral(index int, e EphemeralStack) {
	errStart := len(s.errs)
	defer func() {
		for i := errStart; i < len(s.errs); i++ {
			s.errs[i] = fmt.Errorf("ephemeral stack %q: %w", e.Display, s.errs[i])
		}
	}()

	if e.FS == nil {
		s.errs = append(s.errs, errors.New("nil FS"))
		return
	}
	stackPath := path.Clean(e.Path)
	if err := insideRoot(stackPath); err != nil {
		s.errs = append(s.errs, err)
		return
	}
	if !fs.ValidPath(stackPath) || stackPath == "." {
		s.errs = append(s.errs, fmt.Errorf("stack path %q is not a file inside its filesystem", e.Path))
		return
	}
	st, err := stack.ParseInFS(e.FS, stackPath)
	if err != nil {
		s.errs = append(s.errs, fmt.Errorf("parse stack: %w", err))
		return
	}

	if e.Provider != nil {
		entryProvider := s.provider
		s.provider = e.Provider
		defer func() { s.provider = entryProvider }()
	}

	// The prefix keeps every identifier in this closure apart from the entry
	// manifest's and from another ephemeral stack's, and the fresh sets let
	// a stack visited before be applied again.
	prefix := fmt.Sprintf("with[%d]:", index)
	s.visited = map[string]bool{}
	s.inDFS = map[string]bool{}
	ctx := stackCtx{
		Identifier:   prefix + "local:" + stackPath,
		IDPrefix:     prefix,
		FS:           e.FS,
		FilePathInFS: stackPath,
	}
	if src := e.Source; src.URL != "" {
		// Named as an extends of the same stack would name it, under this
		// closure's prefix.
		ctx.Identifier = prefix + src.URL + "/" + stackPath + "@" + src.Ref
		ctx.SourceURL = src.URL
		ctx.SourceRef = src.Ref
		ctx.SourceSHA = src.SHA
		ctx.SourceLive = src.Live
		s.sources.add(src.URL, src.Ref, ResolvedRef{Ref: src.Ref, SHA: src.SHA, Live: src.Live}, SourceStack)
	}
	orderStart := len(s.order)
	if err := s.loadStack(st, ctx); err != nil {
		s.errs = append(s.errs, err)
	}
	s.ephemeral = append(s.ephemeral, PlannedEphemeral{
		Display:    e.Display,
		Identifier: ctx.Identifier,
		Closure:    append([]string(nil), s.order[orderStart:]...),
	})
}

// ===== traversal state =====

type traversalState struct {
	provider SourceProvider
	visited  map[string]bool      // stack identifiers fully processed
	inDFS    map[string]bool      // stack identifiers on the current DFS path
	order    []string             // identifiers in post-order visit
	overlay  map[defKey]walkedDef // current (category, name) → winner
	sources  *sourceTable
	diags    []Diagnostic
	errs     []error
	// mode is what the walk resolves: see resolveMode. A stack resolved on its
	// own is modeRepo.
	mode resolveMode
	// ephemeral is each ephemeral stack walked so far, in order.
	ephemeral []PlannedEphemeral
	// platforms is what the resolve renders for. Only a fallback standing in
	// on one of them has its requirements pulled in.
	platforms []definitions.Platform
}

func newTraversalState(provider SourceProvider) *traversalState {
	return &traversalState{
		provider: provider,
		visited:  map[string]bool{},
		inDFS:    map[string]bool{},
		overlay:  map[defKey]walkedDef{},
		sources:  newSourceTable(),
	}
}

// stackCtx is the context for a single stack file: where it lives in
// which FS, what its provenance is for definitions loaded from it.
type stackCtx struct {
	// Identifier is the unique key for this stack in the visit graph. For
	// external stacks: "<url>@<ref>". For local-path stacks reached via a
	// path-extends: "<parentSourceURL>@<parentSourceRef>:<filePath>". For
	// the entry-point: "". Each is prefixed with IDPrefix.
	Identifier string

	// IDPrefix starts every identifier in this stack's closure. Empty
	// except within an ephemeral stack's closure, where it is
	// "with[<index>]:".
	IDPrefix string

	// SourceURL/SourceRef record this stack file's source for downstream
	// PlannedDefinition.SourceURL/SourceRef on entries loaded from it.
	// Empty for the entry-point.
	SourceURL string
	SourceRef string

	// SourceSHA is the commit SourceURL is read at, and SourceLive whether
	// it was resolved live rather than read from a pin. Empty when SourceURL
	// is.
	SourceSHA  string
	SourceLive bool

	// FS is the filesystem this stack file lives in. Used for resolving
	// the stack's bare-name and ./path entries and ./path extends.
	FS fs.FS

	// FilePathInFS is the path of the stack file within FS. Used as the
	// base directory for ./path resolution. Empty for the entry manifest,
	// whose paths resolve from the FS root.
	FilePathInFS string
}

// walkedDef is the intermediate per-entry record during traversal.
type walkedDef struct {
	Category   definitions.Category
	Name       string
	Definition definitions.Definition
	SourceURL  string
	SourceRef  string
	StackName  string
	IsContext  bool
	Scanned    bool
	EntryPath  string
	SourceFS   fs.FS
	SourceDir  string
	RepoFS     fs.FS
	Actions    []stack.Action

	// location is the path of the parsed file within RepoFS, which with the
	// source tells whether two walkedDefs are the same file.
	location string

	// root and ctx are what this definition was resolved through, kept so a
	// `requires:` it declares can be looked up the same way its own entry
	// was — in the same source, under the same convention root. A bare name
	// means nothing without them.
	root string
	ctx  stackCtx

	// fallbacks is, per platform this definition's platforms: allowlist
	// excludes, the most recent definition it displaced that does target
	// that platform. Each fallback's own fallbacks is empty.
	fallbacks map[definitions.Platform]walkedDef
}

// planned projects w onto a PlannedDefinition, leaving Fallbacks empty.
func (w walkedDef) planned() PlannedDefinition {
	return PlannedDefinition{
		Category:   w.Category,
		Name:       w.Name,
		Definition: w.Definition,
		SourceURL:  w.SourceURL,
		SourceRef:  w.SourceRef,
		SourceSHA:  w.ctx.SourceSHA,
		SourceLive: w.ctx.SourceLive,
		StackName:  w.StackName,
		IsContext:  w.IsContext,
		Scanned:    w.Scanned,
		EntryPath:  w.EntryPath,
		SourceFS:   w.SourceFS,
		SourceDir:  w.SourceDir,
		RepoFS:     w.RepoFS,
		Actions:    w.Actions,
	}
}

type defKey struct {
	Category definitions.Category
	Name     string
}

// loadStack runs depth-first post-order: extends children first, then
// this stack's own entries, then record the visit. Cycle detection via
// the inDFS set; already-visited stacks are skipped. A resolve for review
// notes takes only the entries loadStackNotes resolves.
func (s *traversalState) loadStack(st *stack.Stack, ctx stackCtx) error {
	if s.visited[ctx.Identifier] && ctx.Identifier != "" {
		return nil
	}
	if s.inDFS[ctx.Identifier] && ctx.Identifier != "" {
		return fmt.Errorf("resolver: extends cycle detected at %q", ctx.Identifier)
	}
	s.inDFS[ctx.Identifier] = true
	defer func() {
		s.inDFS[ctx.Identifier] = false
		s.visited[ctx.Identifier] = true
	}()

	for i, ext := range st.Extends {
		if err := s.loadExtends(ext, ctx); err != nil {
			s.errs = append(s.errs, fmt.Errorf("stack %q extends[%d] (%q): %w", displayID(ctx.Identifier), i, ext.Raw, err))
		}
	}

	root := st.EffectiveRoot()
	if s.mode == modeNotes {
		s.loadStackNotes(st, root, ctx)
		s.order = append(s.order, ctx.Identifier)
		return nil
	}
	listed := map[defKey]definitions.Definition{}
	var notes []listedNote
	for _, cat := range definitions.AllCategories {
		entries := st.EntriesFor(cat)
		for i, entry := range entries {
			w, err := s.resolveEntry(entry, cat, root, ctx)
			if err != nil {
				s.errs = append(s.errs, fmt.Errorf("stack %q %s[%d] (%q): %w", displayID(ctx.Identifier), cat.CategoryDir(), i, entry.Raw, err))
				continue
			}
			if w == nil {
				continue
			}
			listed[defKey{Category: w.Category, Name: w.Name}] = w.Definition
			if note, ok := w.Definition.(*definitions.ReviewNote); ok {
				notes = append(notes, listedNote{note: note, index: i, raw: entry.Raw})
			}
			s.merge(*w)
		}
	}
	for _, n := range notes {
		if err := resolveNoteIncludes(n.note, listed, "the stack", ctx); err != nil {
			s.errs = append(s.errs, fmt.Errorf("stack %q %s[%d] (%q): %w", displayID(ctx.Identifier), definitions.CategoryReviewNote.CategoryDir(), n.index, n.raw, err))
		}
	}

	s.order = append(s.order, ctx.Identifier)
	return nil
}

// listedNote is a review note a stack lists, with where in its list it sits
// for the error that names it.
type listedNote struct {
	note  *definitions.ReviewNote
	index int
	raw   string
}

// resolveNoteIncludes fills a review note's includes from listed, the
// definitions the stack listing the note lists itself, and stamps the note
// with that stack's provenance. lister names what listed came from in the
// error for an include it lacks.
//
// Only that stack's own entries are consulted: not the overlay's winner, which
// a later stack or the repo's own root may have replaced, and not a stack it
// extends. A note's include is part of the rule its stack publishes, and a
// branch that could shadow the included definition would rewrite the rule its
// review holds it to.
func resolveNoteIncludes(note *definitions.ReviewNote, listed map[defKey]definitions.Definition, lister string, ctx stackCtx) error {
	note.StackURL = ctx.SourceURL
	note.StackPath = ctx.FilePathInFS
	note.StackSHA = ctx.SourceSHA
	note.Includes = nil
	for _, inc := range note.Include {
		cat, name, err := definitions.ParseReviewNoteInclude(inc)
		if err != nil {
			return fmt.Errorf("review note %q: include %q: %w", note.Name, inc, err)
		}
		def, ok := listed[defKey{Category: cat, Name: name}]
		if !ok {
			return fmt.Errorf("review note %q: include %q: %s lists no %s named %q", note.Name, inc, lister, cat, name)
		}
		var body string
		switch d := def.(type) {
		case *definitions.Instruction:
			body = d.Body
		case *definitions.Rule:
			body = d.Body
		}
		note.Includes = append(note.Includes, definitions.ReviewNoteInclude{
			Ref:      inc,
			Category: cat,
			Name:     name,
			Body:     body,
		})
	}
	return nil
}

// hasBareEntry reports whether st lists any entry by bare name, the only kind
// its root decides the location of.
func hasBareEntry(st *stack.Stack) bool {
	for _, cat := range definitions.AllCategories {
		for _, e := range st.EntriesFor(cat) {
			if e.Kind == stack.RefBare {
				return true
			}
		}
	}
	return false
}

// merge makes w the overlay's winner for its (category, name), reporting
// what it displaces. Every path that contributes a definition goes through
// here, so "later wins" is one rule rather than one per contributor.
func (s *traversalState) merge(w walkedDef) {
	key := defKey{Category: w.Category, Name: w.Name}
	w.fallbacks = nil
	if prev, exists := s.overlay[key]; exists {
		w.fallbacks = platformFallbacks(prev, w)
		var keptFor []definitions.Platform
		for _, p := range definitions.AllPlatforms {
			if _, ok := w.fallbacks[p]; ok {
				keptFor = append(keptFor, p)
			}
		}
		msg := fmt.Sprintf("%s/%s from %s (stack %q) was overridden by entry from stack %q",
			w.Category.CategoryDir(), w.Name, prev.SourceURL, displayID(prev.StackName), displayID(w.StackName))
		if len(keptFor) > 0 {
			msg += fmt.Sprintf("; %s still renders the definition it displaced, being outside the winner's platforms:", joinPlatforms(keptFor))
		}
		s.diags = append(s.diags, Diagnostic{
			Kind:            DiagOverride,
			Message:         msg,
			Category:        w.Category,
			Name:            w.Name,
			SourceURL:       prev.SourceURL,
			StackName:       w.StackName,
			OverriddenStack: prev.StackName,
			SameDefinition:  sameDefinition(prev, w),
			KeptFor:         keptFor,
		})
	}
	s.overlay[key] = w
}

// platformFallbacks returns, for each platform w's platforms: allowlist
// excludes, the definition that platform renders in w's place: prev when
// prev targets it, otherwise whatever prev itself fell back to there. Without
// it a winner narrowed to some platforms leaves the rest with nothing under
// its (category, name), and an adapter prunes the copy it rendered before.
// Nil when w targets every platform prev, or any of prev's fallbacks, did.
func platformFallbacks(prev, w walkedDef) map[definitions.Platform]walkedDef {
	var out map[definitions.Platform]walkedDef
	for _, p := range definitions.AllPlatforms {
		if targetsPlatform(w.Definition, p) {
			continue
		}
		fb, ok := prev, targetsPlatform(prev.Definition, p)
		if !ok {
			fb, ok = prev.fallbacks[p]
		}
		if !ok {
			continue
		}
		fb.fallbacks = nil
		if out == nil {
			out = map[definitions.Platform]walkedDef{}
		}
		out[p] = fb
	}
	return out
}

// targetsPlatform reports whether def is meant for p: an empty platforms:
// allowlist means every platform.
func targetsPlatform(def definitions.Definition, p definitions.Platform) bool {
	if def == nil {
		return true
	}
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

func joinPlatforms(ps []definitions.Platform) string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = string(p)
	}
	return strings.Join(out, ", ")
}

// sameDefinition reports whether a and b were parsed from the same file of
// the same source and carry the same copy actions. A remote source is one
// (URL, ref) at one commit, resolved live or read from a pin, since an
// ephemeral stack can read a ref the entry manifest reads at another commit;
// a local one is the filesystem a caller handed in, compared by identity
// because two local filesystems at the same relative path can hold different
// files. The actions are part of
// the definition: the winner's actions are the ones an adapter runs, so the
// same file listed with another action writes other files.
func sameDefinition(a, b walkedDef) bool {
	if a.SourceURL != b.SourceURL || a.SourceRef != b.SourceRef || a.location != b.location {
		return false
	}
	if a.ctx.SourceSHA != b.ctx.SourceSHA || a.ctx.SourceLive != b.ctx.SourceLive {
		return false
	}
	if (len(a.Actions) != 0 || len(b.Actions) != 0) && !reflect.DeepEqual(a.Actions, b.Actions) {
		return false
	}
	if a.SourceURL != "" {
		return true
	}
	return sameFS(a.RepoFS, b.RepoFS)
}

// sameFS reports whether a and b are the same filesystem value. A map- or
// pointer-backed filesystem is the same one when it is the same instance; a
// comparable one, such as os.DirFS, when it compares equal. Anything else,
// including a comparison that would panic, is not the same.
func sameFS(a, b fs.FS) (same bool) {
	if a == nil || b == nil {
		return false
	}
	ta, tb := reflect.TypeOf(a), reflect.TypeOf(b)
	if ta != tb {
		return false
	}
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	switch va.Kind() {
	case reflect.Map, reflect.Pointer, reflect.Slice, reflect.Func, reflect.Chan, reflect.UnsafePointer:
		return va.Pointer() == vb.Pointer()
	}
	if !ta.Comparable() {
		return false
	}
	defer func() {
		if recover() != nil {
			same = false
		}
	}()
	return a == b
}

// loadExtends resolves one extends entry (URL or path) and recurses.
func (s *traversalState) loadExtends(ext stack.ExtendsRef, parent stackCtx) error {
	switch ext.Kind {
	case stack.RefURL:
		repoURL, inRepoPath := splitGitURL(ext.URL)
		if inRepoPath == "" {
			return fmt.Errorf("URL extends must include an in-repo path after .git/ (got %q)", ext.URL)
		}
		childFS, rr, err := s.provider.Provide(sourceref.Source{URL: repoURL, Ref: ext.Ref})
		if err != nil {
			return fmt.Errorf("provider: %w", err)
		}
		if s.sources.add(repoURL, ext.Ref, rr, SourceStack) {
			s.diags = append(s.diags, Diagnostic{
				Kind:      DiagImplicitSource,
				Message:   fmt.Sprintf("source %s pulled in via stack extends from %q", repoURL, displayID(parent.Identifier)),
				SourceURL: repoURL,
				StackName: parent.Identifier,
			})
		}

		identifier := parent.IDPrefix + ext.URL + "@" + ext.Ref
		childStack, err := stack.ParseInFS(childFS, inRepoPath)
		if err != nil {
			return fmt.Errorf("parse stack: %w", err)
		}
		childCtx := stackCtx{
			Identifier:   identifier,
			IDPrefix:     parent.IDPrefix,
			SourceURL:    repoURL,
			SourceRef:    rr.Ref,
			SourceSHA:    rr.SHA,
			SourceLive:   rr.Live,
			FS:           childFS,
			FilePathInFS: inRepoPath,
		}
		return s.loadStack(childStack, childCtx)

	case stack.RefPath:
		childPath := joinFromFile(parent.FilePathInFS, ext.Path)
		if err := insideRoot(childPath); err != nil {
			return err
		}
		identifier := parent.IDPrefix + parent.SourceURL + "@" + parent.SourceRef + ":" + childPath
		if parent.SourceURL == "" {
			identifier = parent.IDPrefix + "local:" + childPath
		}
		childStack, err := stack.ParseInFS(parent.FS, childPath)
		if err != nil {
			return fmt.Errorf("parse stack: %w", err)
		}
		childCtx := stackCtx{
			Identifier:   identifier,
			IDPrefix:     parent.IDPrefix,
			SourceURL:    parent.SourceURL,
			SourceRef:    parent.SourceRef,
			SourceSHA:    parent.SourceSHA,
			SourceLive:   parent.SourceLive,
			FS:           parent.FS,
			FilePathInFS: childPath,
		}
		return s.loadStack(childStack, childCtx)
	}
	return fmt.Errorf("unsupported extends kind %v", ext.Kind)
}

// resolveEntry loads one per-category entry into a walkedDef.
// resolveEntry loads one per-category entry into a walkedDef.
//
// Each branch records the root and context it actually parsed through, rather
// than this function stamping the listing stack's. A definition fetched from a
// URL entry lives in the fetched repo, and a `requires:` it declares has to be
// looked up there — stamping the stack's context would resolve a remote
// definition's requirements against the consumer's own filesystem, and
// attribute whatever it found to a source it never came from.
func (s *traversalState) resolveEntry(entry stack.EntryRef, cat definitions.Category, root string, ctx stackCtx) (*walkedDef, error) {
	var (
		w   *walkedDef
		err error
	)
	switch entry.Kind {
	case stack.RefBare:
		w, err = s.resolveBare(entry, cat, root, ctx)
	case stack.RefPath:
		w, err = s.resolvePath(entry, cat, root, ctx)
	case stack.RefURL:
		w, err = s.resolveURL(entry, cat, ctx)
	default:
		return nil, fmt.Errorf("unsupported entry kind %v", entry.Kind)
	}
	if err != nil || w == nil {
		return w, err
	}
	w.Actions = entry.Actions
	return w, nil
}

// resolveBare looks up a bare name under <root>/<plural>/<name>... in
// the stack's source FS.
func (s *traversalState) resolveBare(entry stack.EntryRef, cat definitions.Category, root string, ctx stackCtx) (*walkedDef, error) {
	bundleDir, fileName, err := bareLayout(root, cat, entry.Name, ctx.FS)
	if err != nil {
		return nil, err
	}
	if err := insideRoot(bundleDir); err != nil {
		return nil, err
	}
	return s.parseFromFS(ctx.FS, bundleDir, fileName, cat, entry.Name, ctx, root, false)
}

// resolvePath resolves a ./relative entry against the stack file's
// parent directory.
func (s *traversalState) resolvePath(entry stack.EntryRef, cat definitions.Category, root string, ctx stackCtx) (*walkedDef, error) {
	resolved := joinFromFile(ctx.FilePathInFS, entry.Path)
	if err := insideRoot(resolved); err != nil {
		return nil, err
	}
	bundleDir, fileName, err := pathLayout(cat, resolved)
	if err != nil {
		return nil, err
	}
	// A path entry names one file in the stack's own tree, so a bare name in
	// its `requires:` resolves under that stack's convention root.
	return s.parseFromFS(ctx.FS, bundleDir, fileName, cat, "", ctx, root, false)
}

// resolveURL resolves an external URL entry. The URL must contain
// `.git/` plus an in-repo path; the resolver fetches the repo, then
// parses the bundle/file at the in-repo path.
func (s *traversalState) resolveURL(entry stack.EntryRef, cat definitions.Category, ctx stackCtx) (*walkedDef, error) {
	repoURL, inRepoPath := splitGitURL(entry.URL)
	if inRepoPath == "" {
		return nil, fmt.Errorf("URL entry must include an in-repo path after .git/ (got %q)", entry.URL)
	}
	repoFS, rr, err := s.provider.Provide(sourceref.Source{URL: repoURL, Ref: entry.Ref})
	if err != nil {
		return nil, fmt.Errorf("provider: %w", err)
	}
	if s.sources.add(repoURL, entry.Ref, rr, SourceDefinition) {
		s.diags = append(s.diags, Diagnostic{
			Kind:      DiagImplicitSource,
			Message:   fmt.Sprintf("source %s pulled in via %s entry from stack %q", repoURL, cat.CategoryDir(), displayID(ctx.Identifier)),
			SourceURL: repoURL,
			StackName: ctx.Identifier,
		})
	}

	bundleDir, fileName, err := pathLayout(cat, inRepoPath)
	if err != nil {
		return nil, err
	}
	urlCtx := stackCtx{
		Identifier:   ctx.Identifier,
		IDPrefix:     ctx.IDPrefix,
		SourceURL:    repoURL,
		SourceRef:    rr.Ref,
		SourceSHA:    rr.SHA,
		SourceLive:   rr.Live,
		FS:           repoFS,
		FilePathInFS: ctx.FilePathInFS,
	}
	// The requirement root is the directory the entry's own category sits in,
	// so a bare name in its `requires:` resolves as its sibling inside the
	// fetched repo rather than under a root that repo may not have.
	//
	// A skill from another repo is third-party content: its frontmatter keys
	// agtk does not model are kept rather than refused.
	return s.parseFromFS(repoFS, bundleDir, fileName, cat, "", urlCtx, rootFromEntryPath(cat, bundleDir), cat == definitions.CategorySkill)
}

// parseFromFS reads the entry from rootFS at (bundleDir, fileName) and
// builds a walkedDef. For bundle categories fileName is the entry file
// (SKILL.md / AGENT.md) and bundleDir is the bundle directory itself.
// For file categories bundleDir is the parent directory and fileName is
// the file's basename.
//
// Empty bundleDir means rootFS is already at the right level — used for
// path-form entries that resolve to the FS root.
//
// foreign selects the lenient skill parse for third-party content; every
// other parse is strict. rootFS is also recorded as the definition's
// RepoFS, the tree its actions' `from` paths are read from.
func (s *traversalState) parseFromFS(rootFS fs.FS, bundleDir, fileName string, cat definitions.Category, expectedName string, ctx stackCtx, root string, foreign bool) (*walkedDef, error) {
	dirFS := rootFS
	if bundleDir != "" && bundleDir != "." {
		sub, err := fs.Sub(rootFS, bundleDir)
		if err != nil {
			return nil, fmt.Errorf("fs.Sub %q: %w", bundleDir, err)
		}
		dirFS = sub
	}

	var (
		def definitions.Definition
		err error
	)
	if isBundleCategory(cat) {
		name := expectedName
		if name == "" {
			name = path.Base(bundleDir)
		}
		if foreign && cat == definitions.CategorySkill {
			def, err = definitions.ParseForeignSkill(dirFS, name)
		} else {
			def, err = definitions.ParseBundle(dirFS, cat, name)
		}
	} else {
		def, err = definitions.ParseFile(dirFS, cat, fileName)
	}
	if err != nil {
		return nil, err
	}
	var sourceDir string
	if isBundleCategory(cat) && bundleDir != "." {
		sourceDir = bundleDir
	}

	return &walkedDef{
		Category:   cat,
		Name:       def.GetCommon().Name,
		Definition: def,
		SourceURL:  ctx.SourceURL,
		SourceRef:  ctx.SourceRef,
		StackName:  ctx.Identifier,
		EntryPath:  fileName,
		SourceFS:   dirFS,
		SourceDir:  sourceDir,
		RepoFS:     rootFS,
		location:   path.Join(bundleDir, fileName),
		root:       root,
		ctx:        ctx,
	}, nil
}

// rootFromEntryPath recovers the convention root an in-repo entry path sits
// under, by stripping the category directory the layout put there.
//
// A URL entry names its file explicitly (`…​.git/skills/foo`), so the repo it
// came from has no manifest here to ask for a root. What the path itself shows
// is where that repo keeps its categories, and a sibling definition is under
// the same place.
func rootFromEntryPath(cat definitions.Category, bundleDir string) string {
	catDir := bundleDir
	if isBundleCategory(cat) {
		catDir = path.Dir(bundleDir)
	}
	root := path.Dir(catDir)
	if root == "." || root == "/" {
		return ""
	}
	return root
}

// ===== layout helpers =====

// bareLayout builds the (bundle dir, entry file) pair for a bare-name
// entry under <root>/<plural>/<name>. For hook/mcp/setting/workflow it
// tries .yaml then .yml; a review note is always <name>.md.
func bareLayout(root string, cat definitions.Category, name string, fsys fs.FS) (bundleDir, fileName string, err error) {
	switch cat {
	case definitions.CategorySkill:
		return path.Join(root, "skills", name), "SKILL.md", nil
	case definitions.CategoryAgent:
		return path.Join(root, "agents", name), "AGENT.md", nil
	case definitions.CategoryRule:
		return path.Join(root, "rules"), name + ".md", nil
	case definitions.CategoryInstruction:
		return path.Join(root, "instructions"), name + ".md", nil
	case definitions.CategoryCommand:
		// Nested namespacing allowed: name may contain "/".
		dir, file := path.Split(name + ".md")
		return path.Join(root, "commands", dir), file, nil
	case definitions.CategoryHook:
		return path.Join(root, "hooks"), pickYAMLOrYML(fsys, path.Join(root, "hooks"), name), nil
	case definitions.CategoryMCP:
		return path.Join(root, "mcp"), pickYAMLOrYML(fsys, path.Join(root, "mcp"), name), nil
	case definitions.CategorySetting:
		return path.Join(root, "settings"), pickYAMLOrYML(fsys, path.Join(root, "settings"), name), nil
	case definitions.CategoryWorkflow:
		return path.Join(root, "workflows"), pickYAMLOrYML(fsys, path.Join(root, "workflows"), name), nil
	case definitions.CategoryReviewNote:
		return path.Join(root, "review-notes"), name + ".md", nil
	}
	return "", "", fmt.Errorf("unsupported category %q", cat)
}

// pathLayout splits a resolved in-FS path into (bundle dir, file name).
// For bundle categories the resolved path IS the bundle dir; the entry
// file inside it is fixed (SKILL.md/AGENT.md). For file categories the
// resolved path is the file itself.
func pathLayout(cat definitions.Category, resolved string) (bundleDir, fileName string, err error) {
	if isBundleCategory(cat) {
		entry := "SKILL.md"
		if cat == definitions.CategoryAgent {
			entry = "AGENT.md"
		}
		return resolved, entry, nil
	}
	return path.Dir(resolved), path.Base(resolved), nil
}

func isBundleCategory(cat definitions.Category) bool {
	return cat == definitions.CategorySkill || cat == definitions.CategoryAgent
}

// pickYAMLOrYML returns "name.yaml" if it exists in dir, else "name.yml"
// if that exists, else "name.yaml" as a default (so the downstream parse
// produces a clean "no such file" rather than a missing-extension one). A
// name that cannot be stat'ed for any other reason, a refused link among
// them, is the one returned, so the parse reports it and no other file
// stands in for it.
func pickYAMLOrYML(fsys fs.FS, dir, name string) string {
	for _, ext := range []string{".yaml", ".yml"} {
		p := path.Join(dir, name+ext)
		if _, err := fs.Stat(fsys, p); !errors.Is(err, fs.ErrNotExist) {
			return name + ext
		}
	}
	return name + ".yaml"
}

// joinFromFile resolves a "./relative" path against the directory holding
// fileInFS, or against the FS root when fileInFS is empty. Both inputs are
// forward-slash, FS-style paths.
func joinFromFile(fileInFS, relative string) string {
	dir := path.Dir(fileInFS)
	if dir == "." {
		dir = ""
	}
	clean := strings.TrimPrefix(relative, "./")
	if dir == "" {
		return path.Clean(clean)
	}
	return path.Clean(path.Join(dir, clean))
}

// insideRoot refuses a resolved path that climbs out of the root of the
// filesystem it is read from. Such a path names a file the stack's source
// does not hold, and no fs.FS can open it.
func insideRoot(p string) error {
	if p == ".." || strings.HasPrefix(p, "../") {
		return fmt.Errorf("path %q leaves the root of the stack's filesystem", p)
	}
	return nil
}

// splitGitURL splits a URL on `.git/`, returning (repoURL, inRepoPath).
// If no `.git/` substring is present, returns (u, "").
func splitGitURL(u string) (repoURL, inRepoPath string) {
	const sep = ".git/"
	i := strings.Index(u, sep)
	if i < 0 {
		return u, ""
	}
	return u[:i+len(".git")], strings.TrimRight(u[i+len(sep):], "/")
}

// displayID renders an identifier for diagnostic messages. The empty
// string identifies the entry-point stack; rendered as "<entry>".
func displayID(id string) string {
	if id == "" {
		return "<entry>"
	}
	return id
}
