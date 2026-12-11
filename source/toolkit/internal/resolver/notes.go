package resolver

import (
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

// ResolveReviewNotes resolves the review notes carried by the stacks an entry
// manifest composes, and nothing else a render would.
//
// The manifest's `stacks:` and every `extends:` they reach are walked as
// Resolve walks them, so a remote stack is still read through provider. Of
// each stack's entries only its review notes are resolved, with the
// instructions and rules their includes name; an entry of any other category,
// and the source only such an entry needs, is never provided. A review
// therefore fails over a source only when a note, its stack or an include
// lives in it, never over a remote skill or hook a stack lists for a render.
// A remote include that replaces an earlier entry of its name is seen only when
// its path is named for the include, since its `name:` is known only by reading
// it. A remote entry that could replace a met include and is left unread is
// reported as a DiagUnreadInclude diagnostic.
//
// The repo's own root is read only to refuse the review notes it holds, as
// Resolve refuses them, and `requires:` is not followed: a note's include is
// what its own stack lists, never what another definition requires.
//
// The Plan holds the review notes alone, each with its includes filled.
func ResolveReviewNotes(entry *stack.EntryManifest, projectFS fs.FS, provider SourceProvider) (*Plan, error) {
	return resolveEntryManifest(entry, projectFS, provider, modeNotes)
}

// loadStackNotes resolves st's review notes and what their includes name, fills
// each note's includes from st's own entries, as loadStack does, and merges the
// notes in.
func (s *traversalState) loadStackNotes(st *stack.Stack, root string, ctx stackCtx) {
	var notes []listedNote
	for i, entry := range st.EntriesFor(definitions.CategoryReviewNote) {
		w := s.resolveListed(entry, definitions.CategoryReviewNote, i, root, ctx)
		if w == nil {
			continue
		}
		if note, ok := w.Definition.(*definitions.ReviewNote); ok {
			notes = append(notes, listedNote{note: note, index: i, raw: entry.Raw})
		}
		s.merge(*w)
	}

	wanted := map[definitions.Category]map[string]bool{}
	for _, n := range notes {
		for _, inc := range n.note.Include {
			// A malformed include names nothing to resolve; resolveNoteIncludes
			// reports it.
			cat, name, err := definitions.ParseReviewNoteInclude(inc)
			if err != nil {
				continue
			}
			if wanted[cat] == nil {
				wanted[cat] = map[string]bool{}
			}
			wanted[cat][name] = true
		}
	}

	listed := map[defKey]definitions.Definition{}
	for _, cat := range definitions.AllCategories {
		if len(wanted[cat]) == 0 {
			continue
		}
		for _, w := range s.resolveIncluded(st, cat, wanted[cat], root, ctx) {
			if w != nil {
				listed[defKey{Category: w.Category, Name: w.Name}] = w.Definition
			}
		}
	}
	for _, n := range notes {
		if err := resolveNoteIncludes(n.note, listed, "the stack", ctx); err != nil {
			s.errs = append(s.errs, fmt.Errorf("stack %q %s[%d] (%q): %w", displayID(ctx.Identifier), definitions.CategoryReviewNote.CategoryDir(), n.index, n.raw, err))
		}
	}
}

// resolveIncluded resolves the entries of cat that st lists and that may be
// one of names, returning them at their index in st's list so a later entry of
// one name still replaces an earlier one, as in loadStack.
//
// A definition's name is its file's `name:` when it sets one, so where an entry
// points only suggests the name. Entries are tried in three passes, and an
// entry is skipped in each once every name is met by an entry listed after it,
// since an earlier entry cannot replace a later one:
//
//   - every entry whose path stem is one of names, local or URL, wherever it
//     sits;
//   - every other local entry, so a local file declaring one of names through
//     its `name:` is seen;
//   - every other URL entry, but only while some name is still unmet.
//
// A source is therefore provided only when an entry in it is named for an
// include, or when an include is otherwise unresolved. A URL entry listed after
// the one that met a name, and not named for it, is not read: a remote entry's
// name is known only by reading it, and reading every such entry would make a
// review fail over sources no include lives in. Its `name:` could still declare
// that name and replace the met entry in a render, so each such entry is
// reported as a DiagUnreadInclude diagnostic. An entry listed before every
// name's last match cannot replace any, and is not reported.
func (s *traversalState) resolveIncluded(st *stack.Stack, cat definitions.Category, names map[string]bool, root string, ctx stackCtx) []*walkedDef {
	entries := st.EntriesFor(cat)
	found := make([]*walkedDef, len(entries))
	tried := make([]bool, len(entries))
	// metAt holds, per name, the highest index of an entry that resolved to it.
	metAt := map[string]int{}
	superseded := func(i int) bool {
		for name := range names {
			if at, ok := metAt[name]; !ok || at < i { // [lydite:exclude_from_mutation][conditional-boundary "<" -> "<=": superseded runs only for an untried entry i, and at indexes a tried one, so at never equals i and the two operators agree]
				return false
			}
		}
		return true
	}
	passes := []func(stack.EntryRef) bool{
		func(e stack.EntryRef) bool { return names[entryStem(e)] },
		func(e stack.EntryRef) bool { return e.Kind != stack.RefURL },
		func(stack.EntryRef) bool { return len(metAt) < len(names) },
	}
	for _, pass := range passes {
		for i, e := range entries {
			if tried[i] || !pass(e) || superseded(i) {
				continue
			}
			tried[i] = true
			found[i] = s.resolveListed(e, cat, i, root, ctx)
			if found[i] != nil && names[found[i].Name] {
				if at, ok := metAt[found[i].Name]; !ok || i > at { // [lydite:exclude_from_mutation][conditional-boundary ">" -> ">=": entry i was untried until this iteration and at indexes an entry tried earlier, so i never equals at and the two operators agree]
					metAt[found[i].Name] = i
				}
			}
		}
	}
	for i, e := range entries {
		if tried[i] || e.Kind != stack.RefURL || superseded(i) {
			continue
		}
		s.reportUnreadInclude(e, cat, i, names, metAt, ctx)
	}
	return found
}

// reportUnreadInclude records that the index-th entry of cat, a URL entry left
// unread, is listed after the entry that met each of the names metAt places
// below index, and so could replace it.
func (s *traversalState) reportUnreadInclude(e stack.EntryRef, cat definitions.Category, index int, names map[string]bool, metAt map[string]int, ctx stackCtx) {
	var below []string
	for name := range names {
		if at, ok := metAt[name]; ok && at < index { // [lydite:exclude_from_mutation][conditional-boundary "<" -> "<=": reportUnreadInclude is called only for an untried entry, and at indexes a tried one, so at never equals index and the two operators agree]
			below = append(below, name)
		}
	}
	if len(below) == 0 {
		return
	}
	sort.Strings(below)
	refs := make([]string, len(below))
	for j, name := range below {
		refs[j] = cat.CategoryDir() + "/" + name
	}
	s.diags = append(s.diags, Diagnostic{
		Kind: DiagUnreadInclude,
		Message: fmt.Sprintf("stack %q %s[%d] (%q) was not read for its review notes: a `name:` in it declaring %s would replace the rule the review holds",
			displayID(ctx.Identifier), cat.CategoryDir(), index, e.Raw, strings.Join(refs, " or ")),
		Category:  cat,
		Name:      below[0],
		StackName: ctx.Identifier,
	})
}

// resolveListed resolves the index-th entry of cat a stack lists, recording a
// failure against that entry.
func (s *traversalState) resolveListed(entry stack.EntryRef, cat definitions.Category, index int, root string, ctx stackCtx) *walkedDef {
	w, err := s.resolveEntry(entry, cat, root, ctx)
	if err != nil {
		s.errs = append(s.errs, fmt.Errorf("stack %q %s[%d] (%q): %w", displayID(ctx.Identifier), cat.CategoryDir(), index, entry.Raw, err))
		return nil
	}
	return w
}

// entryStem is the name the file an entry points at is called by, without its
// extension: what the definition is named when its file sets no `name:`.
func entryStem(e stack.EntryRef) string {
	var p string
	switch e.Kind {
	case stack.RefBare:
		return e.Name
	case stack.RefPath:
		p = e.Path
	case stack.RefURL:
		_, p = splitGitURL(e.URL)
	}
	base := path.Base(p)
	return strings.TrimSuffix(base, path.Ext(base))
}
