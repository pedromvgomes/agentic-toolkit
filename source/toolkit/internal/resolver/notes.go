package resolver

import (
	"fmt"
	"io/fs"
	"path"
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
// points only suggests the name. Entries are tried in widening passes: those
// whose path names one of names, then the rest that are local, then the rest
// that are URLs. An entry is tried unless every name is already met by an entry
// listed after it, since an earlier entry cannot replace a later one; a URL
// entry is therefore provided only when it could still change which entry an
// include resolves to.
func (s *traversalState) resolveIncluded(st *stack.Stack, cat definitions.Category, names map[string]bool, root string, ctx stackCtx) []*walkedDef {
	entries := st.EntriesFor(cat)
	found := make([]*walkedDef, len(entries))
	tried := make([]bool, len(entries))
	// metAt holds, per name, the highest index of an entry that resolved to it.
	metAt := map[string]int{}
	superseded := func(i int) bool {
		for name := range names {
			if at, ok := metAt[name]; !ok || at < i {
				return false
			}
		}
		return true
	}
	passes := []func(stack.EntryRef) bool{
		func(e stack.EntryRef) bool { return names[entryStem(e)] },
		func(e stack.EntryRef) bool { return e.Kind != stack.RefURL },
		func(stack.EntryRef) bool { return true },
	}
	for _, pass := range passes {
		for i, e := range entries {
			if tried[i] || !pass(e) || superseded(i) {
				continue
			}
			tried[i] = true
			found[i] = s.resolveListed(e, cat, i, root, ctx)
			if found[i] != nil && names[found[i].Name] {
				if at, ok := metAt[found[i].Name]; !ok || i > at {
					metAt[found[i].Name] = i
				}
			}
		}
	}
	return found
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
