package resolver

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

// contextName is the name the file `context:` points at becomes an
// instruction under, whatever the file is called. A fixed name is what lets
// the consumer rename or move the file without the rendered output changing.
const contextName = "context"

// repoNotesDir is where a repo's own Review notes live, the directory
// review.NotesDir names. It is spelled out rather than imported because the
// review package reaches the model drivers, which nothing that resolves a
// render has a reason to depend on; a test holds the two together.
const repoNotesDir = ".agentic-toolkit/code-review/notes"

// loadEntry walks the entry manifest: the stacks it composes first, then
// what its own convention root holds.
//
// The manifest's identifier is "" and it is appended to the visit order
// last, so everything scanned under its root wins the order-dependent
// merges adapters run — the consumer's own content is the final word on its
// own repo.
func (s *traversalState) loadEntry(m *stack.EntryManifest, ctx stackCtx) {
	s.inDFS[ctx.Identifier] = true
	defer func() {
		s.inDFS[ctx.Identifier] = false
		s.visited[ctx.Identifier] = true
	}()

	for i, ref := range m.Stacks {
		if err := s.loadExtends(ref, ctx); err != nil {
			s.errs = append(s.errs, fmt.Errorf("entry manifest stacks[%d] (%q): %w", i, ref.Raw, err))
		}
	}

	s.scanEntryRoot(m, ctx)

	s.order = append(s.order, ctx.Identifier)
}

// scanEntryRoot resolves every definition the manifest's convention root
// holds, plus the instruction its context file holds, and merges each one in.
//
// Everything found here carries the entry manifest's own identifier: a
// locally scanned definition is the manifest's contribution, reached by
// convention instead of by being listed.
//
// The repo's own root refuses review notes: see refuseOwnNotes. A catalog
// root holds the notes its stacks list, so there each note is scanned like
// any other definition and its includes resolve against the catalog's own
// Definitions.
func (s *traversalState) scanEntryRoot(m *stack.EntryManifest, ctx stackCtx) {
	root := joinFromFile(ctx.FilePathInFS, m.EffectiveRoot())
	if s.mode == modeNotes {
		// The root contributes no note and nothing a note can include, so a
		// resolve for notes reads it only to refuse the notes it holds.
		dir := path.Join(root, definitions.CategoryReviewNote.CategoryDir())
		if err := refuseOwnNotes(ctx.FS, dir); err != nil {
			s.errs = append(s.errs, err)
		}
		return
	}

	listed := map[defKey]definitions.Definition{}
	var notes []*definitions.ReviewNote
	for _, cat := range definitions.AllCategories {
		dir := path.Join(root, cat.CategoryDir())
		if cat == definitions.CategoryReviewNote && s.mode != modeCatalog {
			if err := refuseOwnNotes(ctx.FS, dir); err != nil {
				s.errs = append(s.errs, err)
			}
			continue
		}
		found, err := s.scanCategory(cat, dir, root, ctx)
		if err != nil {
			// Every category is scanned even after one fails, so a root with
			// several broken definitions reports all of them at once.
			s.errs = append(s.errs, fmt.Errorf("scanning %s: %w", dir, err))
			continue
		}
		for _, w := range found {
			listed[defKey{Category: w.Category, Name: w.Name}] = w.Definition
			if note, ok := w.Definition.(*definitions.ReviewNote); ok {
				notes = append(notes, note)
			}
			s.merge(w)
		}
	}
	for _, note := range notes {
		if err := resolveNoteIncludes(note, listed, "the catalog", ctx); err != nil {
			s.errs = append(s.errs, fmt.Errorf("scanning %s: %w", path.Join(root, definitions.CategoryReviewNote.CategoryDir()), err))
		}
	}

	file, explicit := m.EffectiveContext()
	w, err := s.readContext(file, root, ctx)
	switch {
	case err == nil:
		s.merge(*w)
	case !explicit && errors.Is(err, fs.ErrNotExist):
		// The default description is optional: a repo that has written none
		// renders without one.
	default:
		// A missing category directory is an empty one, but a named
		// `context:` file that is not there is a manifest describing content
		// this repo does not have.
		s.errs = append(s.errs, fmt.Errorf("context (%q): %w", file, err))
	}
}

// refuseOwnNotes fails for every review note under the repo's own root.
//
// A repo's own definitions are read from the working tree, which a branch
// controls, so a note there would let a branch rewrite the rules its own
// review holds it to. A repo's notes are read at the origin base from
// repoNotesDir instead, and the error names it. The scan takes the files a
// review note's layout allows, so a README beside them is refused as a note
// would be: anything markdown in that directory reads as one.
func refuseOwnNotes(fsys fs.FS, dir string) error {
	files, err := scanFiles(definitions.CategoryReviewNote, fsys, dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return fmt.Errorf("scanning %s: %w", dir, err)
	}
	var errs []error
	for _, f := range files {
		errs = append(errs, fmt.Errorf("%s: a review note cannot be one of the repo's own definitions, which a branch can rewrite; write it in %s/, where a review reads it at the origin base",
			path.Join(f.bundleDir, f.fileName), repoNotesDir))
	}
	return errors.Join(errs...)
}

// scanCategory parses every definition cat's layout finds in dir.
//
// A directory that does not exist is an empty one: a repo contributes the
// categories it has, and having to create eight empty directories to use the
// ninth is a worse manifest than no manifest.
//
// Two files declaring the same `name:` are refused rather than one silently
// winning: which of them the consumer meant is not knowable here, and a scan
// that drops a definition without saying so renders an incomplete repo.
func (s *traversalState) scanCategory(cat definitions.Category, dir, root string, ctx stackCtx) ([]walkedDef, error) {
	files, err := scanFiles(cat, ctx.FS, dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, err
	}

	var (
		out  []walkedDef
		errs []error
		seen = map[string]string{} // definition name → the file that claimed it
	)
	for _, f := range files {
		w, err := s.parseFromFS(ctx.FS, f.bundleDir, f.fileName, cat, f.expectedName, ctx, root, false)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", path.Join(f.bundleDir, f.fileName), err))
			continue
		}
		w.Scanned = true
		if prev, dup := seen[w.Name]; dup {
			errs = append(errs, fmt.Errorf("%q and %q both declare the name %q",
				prev, path.Join(f.bundleDir, f.fileName), w.Name))
			continue
		}
		seen[w.Name] = path.Join(f.bundleDir, f.fileName)
		out = append(out, *w)
	}
	if len(errs) > 0 {
		// Every file in the directory is parsed even after one fails, for the
		// same reason every category is scanned even after one fails.
		return nil, errors.Join(errs...)
	}
	return out, nil
}

// readContext turns the file `context:` names into an instruction.
//
// The file is read verbatim: it is the consumer's own top-level prose, so it
// carries no frontmatter and is not put through the definition parser, which
// refuses a markdown definition that has none.
func (s *traversalState) readContext(file, root string, ctx stackCtx) (*walkedDef, error) {
	p := joinFromFile(ctx.FilePathInFS, file)
	raw, err := fs.ReadFile(ctx.FS, p)
	if err != nil {
		return nil, fmt.Errorf("read file: %w", err)
	}

	dirFS := ctx.FS
	if dir := path.Dir(p); dir != "" && dir != "." {
		sub, subErr := fs.Sub(ctx.FS, dir)
		if subErr != nil {
			return nil, fmt.Errorf("fs.Sub %q: %w", dir, subErr)
		}
		dirFS = sub
	}

	def := &definitions.Instruction{
		Common: definitions.Common{Name: contextName},
		Body:   string(raw),
	}
	return &walkedDef{
		Category:   definitions.CategoryInstruction,
		Name:       contextName,
		Definition: def,
		SourceURL:  ctx.SourceURL,
		SourceRef:  ctx.SourceRef,
		StackName:  ctx.Identifier,
		IsContext:  true,
		Scanned:    true,
		EntryPath:  path.Base(p),
		SourceFS:   dirFS,
		RepoFS:     ctx.FS,
		location:   p,
		root:       root,
		ctx:        ctx,
	}, nil
}

// scannedFile is one definition the scan found: the arguments parseFromFS
// needs to read it.
type scannedFile struct {
	bundleDir    string
	fileName     string
	expectedName string
}

// scanFiles lists the definition files in dir for cat, inverting the
// bare-name layout: where a bare entry names a file under
// <root>/<plural>/<name>, a scan takes every file the same shape allows.
//
//   - skill, agent: one subdirectory per definition, holding SKILL.md / AGENT.md
//   - rule, instruction: *.md directly in dir
//   - command: *.md at any depth; the name is the relative path minus extension,
//     so nested files are namespaced ("foo/bar")
//   - hook, mcp, setting, workflow: *.yaml / *.yml directly in dir
//   - review-note: *.md directly in dir
//
// Entries the shape does not cover are ignored: a README beside the
// definitions is not a failed definition.
func scanFiles(cat definitions.Category, fsys fs.FS, dir string) ([]scannedFile, error) {
	if cat == definitions.CategoryCommand {
		return scanCommandFiles(fsys, dir)
	}

	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, fmt.Errorf("read directory: %w", err)
	}

	var out []scannedFile
	for _, e := range entries {
		if err := refuseLinkedDir(fsys, path.Join(dir, e.Name()), e); err != nil {
			return nil, err
		}
		if isBundleCategory(cat) {
			if !e.IsDir() {
				continue
			}
			entryFile := "SKILL.md"
			if cat == definitions.CategoryAgent {
				entryFile = "AGENT.md"
			}
			out = append(out, scannedFile{
				bundleDir:    path.Join(dir, e.Name()),
				fileName:     entryFile,
				expectedName: e.Name(),
			})
			continue
		}
		if e.IsDir() || !hasExt(e.Name(), scanExts(cat)) {
			continue
		}
		out = append(out, scannedFile{bundleDir: dir, fileName: e.Name()})
	}
	return out, nil
}

// refuseLinkedDir fails for an entry that is a link the tree refuses, one to a
// directory among them. A listing does not call such a link a directory, so
// the scan would otherwise drop the definitions behind it without a word.
func refuseLinkedDir(fsys fs.FS, name string, e fs.DirEntry) error {
	if e.Type()&fs.ModeSymlink == 0 {
		return nil
	}
	_, err := fs.Stat(fsys, name)
	return err
}

// scanCommandFiles walks dir recursively; the walk's own lexicographic order
// carries through to the scan order.
func scanCommandFiles(fsys fs.FS, dir string) ([]scannedFile, error) {
	if _, err := fs.ReadDir(fsys, dir); err != nil {
		return nil, fmt.Errorf("read directory: %w", err)
	}
	var out []scannedFile
	err := fs.WalkDir(fsys, dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := refuseLinkedDir(fsys, p, d); err != nil {
			return err
		}
		if d.IsDir() || path.Ext(p) != ".md" {
			return nil
		}
		rel, relErr := relativeTo(dir, p)
		if relErr != nil {
			return relErr
		}
		out = append(out, scannedFile{bundleDir: dir, fileName: rel})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk directory: %w", err)
	}
	return out, nil
}

// relativeTo strips the scanned directory from a walked path, leaving the
// fs-relative name the command's namespacing is derived from.
func relativeTo(dir, p string) (string, error) {
	if dir == "" || dir == "." {
		return p, nil
	}
	rel := strings.TrimPrefix(p, dir+"/")
	if rel == p {
		return "", fmt.Errorf("%q is not under %q", p, dir)
	}
	return rel, nil
}

// scanExts is the set of extensions a file-shaped category's scan accepts.
func scanExts(cat definitions.Category) []string {
	switch cat {
	case definitions.CategoryHook, definitions.CategoryMCP, definitions.CategorySetting, definitions.CategoryWorkflow:
		return []string{".yaml", ".yml"}
	default:
		return []string{".md"}
	}
}

func hasExt(name string, exts []string) bool {
	ext := path.Ext(name)
	for _, want := range exts {
		if ext == want {
			return true
		}
	}
	return false
}
