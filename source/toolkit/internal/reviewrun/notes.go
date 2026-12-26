package reviewrun

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"

	"github.com/goccy/go-yaml"

	"github.com/pedromvgomes/agentic-toolkit/internal/review"
)

// Note is one Review note that applies to the change, as read at the origin
// base, with the documents it includes.
type Note struct {
	// Name is the note's name, its file's stem: what a repo note replaces a
	// Stack's note of the same name by.
	Name string
	// Path is the note's path from the repo root. A Stack's note is named
	// after the Stack instead, as `review-notes/<name>.md from <stack>`, with
	// the Stack written as a manifest's `stacks:` names it and a remote one's
	// ref replaced by the commit it is pinned at.
	Path string
	// Body is the note's text, without its front matter.
	Body string
	// Paths are the doublestar globs the note applies to; empty applies it to
	// every review.
	Paths []string
	// Includes are the documents the note names that the origin base holds,
	// in the order the note names them. A Stack's note includes Definitions
	// of its own Stack, each named as the note names it.
	Includes []NoteInclude
	// Stack is where a Stack's note came from, and nil for a repo's own note.
	Stack *NoteStack
}

// NoteInclude is one document a note includes, as read at the origin base.
type NoteInclude struct {
	Path string
	Body string
}

// NoteStack names the Stack a note came from.
type NoteStack struct {
	// URL is the repository the Stack was read from, and empty for a Stack
	// in the repo's own tree, which is read at the origin base.
	URL string
	// Path is the Stack file's path inside that repository or tree.
	Path string
	// SHA is the commit the repository is pinned at, and empty when URL is.
	SHA string
}

// StackNote is a Review note a Stack carries, resolved by the caller from the
// Stacks the Entry manifest names at the origin base.
//
// Handed in as data rather than resolved here: resolving a Stack reaches the
// lockfile and the source cache, which nothing that invokes a model has a
// reason to depend on.
type StackNote struct {
	// Name is the note's name, its file's stem. A repo note of the same stem
	// replaces it.
	Name string
	// Paths are the doublestar globs the note applies to; empty applies it
	// to every review.
	Paths []string
	// Body is the note's text, without its front matter.
	Body string
	// Includes are the bodies of the Definitions the note includes, without
	// their front matter, each named as the note names it, in its order.
	Includes []NoteInclude
	// Stack is the Stack that lists the note.
	Stack NoteStack
}

// AppliedStackNote names one Stack's note that applied and where it came from.
type AppliedStackNote struct {
	// Name is the note's name, and Path what the review calls it, as Note's.
	Name  string
	Path  string
	Stack NoteStack
}

// AppliedStackNotes names the Stacks' notes that applied, in the order they
// were given to the reviewers.
func (m Material) AppliedStackNotes() []AppliedStackNote {
	var out []AppliedStackNote
	for _, n := range m.Notes {
		if n.Stack == nil {
			continue
		}
		out = append(out, AppliedStackNote{Name: n.Name, Path: n.Path, Stack: *n.Stack})
	}
	return out
}

// label is what a review calls a Stack's note, as Note.Path says.
func (n StackNote) label() string {
	return "review-notes/" + n.Name + ".md from " + n.Stack.ref()
}

// ref writes the Stack as a manifest's `stacks:` names it: its path for one in
// the repo's own tree, and for a remote one its repository and path at the
// commit it is pinned at, shortened.
func (s NoteStack) ref() string {
	if s.URL == "" {
		return s.Path
	}
	at := s.URL
	if s.Path != "" {
		at += "/" + s.Path
	}
	sha := s.SHA
	if len(sha) > 12 { // [lydite:exclude_from_mutation][conditional-boundary ">" -> ">=": a 12-character sha sliced to its first 12 characters is itself, so the two operators return the same string]
		sha = sha[:12]
	}
	return at + "@" + sha
}

// noteStem is a note file's name without its directory or extension: what a
// repo note and a Stack's note are matched on.
func noteStem(p string) string {
	return strings.TrimSuffix(path.Base(p), path.Ext(p))
}

// noteFrontMatter is the whole of what a note's front matter may say. Decoded
// strictly: a key nothing reads is a rule the repo believes it wrote, and a
// misspelt `paths:` would widen a scoped note to every review in silence.
type noteFrontMatter struct {
	Paths   []string `yaml:"paths"`
	Include []string `yaml:"include"`
}

// noteSource is a note as listed and parsed, before its scope is decided.
type noteSource struct {
	path    string
	body    string
	paths   []string
	include []string
}

// readNotes reads the repo's Review notes at originBase and returns the ones
// that apply to a change touching changed, after the Stacks' notes in stack
// that apply, with the includes they name that originBase does not hold. An
// error calls that commit at, as RulesAt names it.
//
// The Stacks' notes come first, in name order, and a repo note whose stem is a
// Stack note's name replaces it whether or not the repo note applies: a repo
// that disagrees with a Stack's rule writes its own note of that name, and a
// scope on that note narrows the repo's rule rather than restoring the Stack's
// everywhere else.
//
// Read at the origin base, never at a narrowed pass's base or the head: a
// narrowed pass's base is a commit on the branch under review, and a branch
// must not be able to rewrite the notes its own fixes are judged against
// (ADR 0045). A note that exists only on the branch is therefore not read.
//
// Only the files directly in review.NotesDir are notes, in filename order. A
// note's own structure — its front matter and the shape of every include — is
// checked whether or not it applies, so a broken note is refused on the first
// review rather than on the first one that touches its paths.
func readNotes(dir, originBase, at string, changed []string, stack []StackNote) (notes []Note, missing []string, err error) {
	return notesWhere(dir, originBase, at, stack, func(globs []string) bool { return noteApplies(globs, changed) })
}

// AllNotes reads every Review note at ref, whatever paths it applies to, in
// the order a review gives them: the Stacks' notes in stack, then the repo's
// own. It answers a caller that has no change to match a note's paths against.
func AllNotes(dir, ref string, stack []StackNote) (notes []Note, missing []string, err error) {
	return notesWhere(dir, ref, RulesAt(""), stack, func([]string) bool { return true })
}

// notesWhere is readNotes for the notes whose paths applies accepts.
func notesWhere(dir, originBase, at string, stack []StackNote, applies func(globs []string) bool) (notes []Note, missing []string, err error) {
	sources, err := listNotes(dir, originBase, at)
	if err != nil {
		return nil, nil, err
	}
	notes = stackNotes(stack, sources, applies)
	for _, src := range sources {
		kinds := make([]string, len(src.include))
		for i, inc := range src.include {
			kind, err := includeKind(dir, originBase, at, src.path, inc)
			if err != nil {
				return nil, nil, err
			}
			kinds[i] = kind
		}
		if !applies(src.paths) {
			continue
		}
		note := Note{Name: noteStem(src.path), Path: src.path, Body: src.body, Paths: src.paths}
		for i, inc := range src.include {
			if kinds[i] == "" {
				// The note says this document holds rules; skipping it in
				// silence reviews the change against rules nobody applies.
				missing = append(missing, inc+" (included by "+src.path+")")
				continue
			}
			body, err := git(dir, "show", originBase+":"+inc)
			if err != nil {
				return nil, nil, fmt.Errorf("read %s, included by %s, at the %s: %w", inc, src.path, at, err)
			}
			note.Includes = append(note.Includes, NoteInclude{Path: inc, Body: string(body)})
		}
		notes = append(notes, note)
	}
	return notes, missing, nil
}

// stackNotes returns the Stacks' notes whose paths applies accepts and that no
// repo note in repo replaces, in name order.
func stackNotes(stack []StackNote, repo []noteSource, applies func(globs []string) bool) []Note {
	replaced := make(map[string]bool, len(repo))
	for _, src := range repo {
		replaced[noteStem(src.path)] = true
	}
	sorted := append([]StackNote(nil), stack...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })

	var out []Note
	for _, n := range sorted {
		if replaced[n.Name] || !applies(n.Paths) {
			continue
		}
		from := n.Stack
		out = append(out, Note{
			Name:     n.Name,
			Path:     n.label(),
			Body:     n.Body,
			Paths:    n.Paths,
			Includes: append([]NoteInclude(nil), n.Includes...),
			Stack:    &from,
		})
	}
	return out
}

// listNotes lists and parses every note originBase holds.
func listNotes(dir, originBase, at string) ([]noteSource, error) {
	out, err := git(dir, "ls-tree", "-z", "--full-tree", originBase, "--", review.NotesDir+"/")
	if err != nil {
		return nil, fmt.Errorf("list %s at the %s: %w", review.NotesDir, at, err)
	}
	var names []string
	for _, entry := range parseLsTree(out) {
		// A subdirectory is not read: notes are flat, so their order is
		// their filenames' and nothing nests one note's scope inside
		// another's. A symlink is not a note either: its blob is the link's
		// target, not text anyone wrote as a rule.
		if entry.Type != "blob" || entry.Mode == modeSymlink || !strings.HasSuffix(entry.Path, ".md") {
			continue
		}
		names = append(names, entry.Path)
	}
	sort.Strings(names)

	sources := make([]noteSource, 0, len(names))
	for _, name := range names {
		raw, err := git(dir, "show", originBase+":"+name)
		if err != nil {
			return nil, fmt.Errorf("read the note %s at the %s: %w", name, at, err)
		}
		src, err := parseNote(name, raw)
		if err != nil {
			return nil, err
		}
		sources = append(sources, src)
	}
	return sources, nil
}

// parseNote splits a note into its front matter and body, and refuses front
// matter that says anything but `paths:` and `include:`, or names an include
// that cannot be a file of the repo.
func parseNote(name string, raw []byte) (noteSource, error) {
	src := noteSource{path: name, body: string(raw)}
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return src, nil
	}
	rest := text[len("---\n"):]
	var front, body string
	switch {
	case strings.HasPrefix(rest, "---\n") || rest == "---":
		body = strings.TrimPrefix(rest, "---")
	default:
		end := strings.Index(rest, "\n---\n")
		if end < 0 {
			if !strings.HasSuffix(rest, "\n---") {
				return src, fmt.Errorf("review note %s: its front matter is never closed by a `---` line", name)
			}
			end = len(rest) - len("\n---")
		}
		front, body = rest[:end], rest[end+len("\n---"):]
	}
	src.body = strings.TrimPrefix(body, "\n")

	var fm noteFrontMatter
	if strings.TrimSpace(front) != "" {
		dec := yaml.NewDecoder(bytes.NewReader([]byte(front)), yaml.Strict())
		if err := dec.Decode(&fm); err != nil && !errors.Is(err, io.EOF) {
			return src, fmt.Errorf("review note %s: front matter: %s (it may set paths: and include:, each a list, and nothing else)", name, err)
		}
	}
	for _, inc := range fm.Include {
		if err := checkIncludePath(inc); err != nil {
			return src, fmt.Errorf("review note %s: include %q: %w", name, inc, err)
		}
	}
	src.paths, src.include = fm.Paths, fm.Include
	return src, nil
}

// checkIncludePath refuses an include that cannot name a file inside the repo.
// Every include is read from the origin base by path, so one that climbs out
// of the repo or is written two ways would read something no reviewer of the
// note could find under the name it gives.
func checkIncludePath(inc string) error {
	switch {
	case inc == "" || inc == ".":
		return fmt.Errorf("an include is the path of a file from the repo root")
	case strings.HasPrefix(inc, "/") || strings.Contains(inc, "\\"):
		return fmt.Errorf("an include is a slash-separated path from the repo root, not an absolute or Windows path")
	case path.Clean(inc) != inc:
		return fmt.Errorf("an include is written in its plain form; read as %q", path.Clean(inc))
	}
	for _, seg := range strings.Split(inc, "/") {
		if seg == ".." {
			return fmt.Errorf("an include may not leave the repo through `..`")
		}
	}
	return nil
}

// includeKind reports what originBase holds at inc: "blob" for a file,
// "" for nothing. A directory, a symlink or a submodule is refused, because
// none of them is a document whose text could be injected.
func includeKind(dir, originBase, at, note, inc string) (string, error) {
	out, err := git(dir, "ls-tree", "-z", "--full-tree", originBase, "--", inc)
	if err != nil {
		return "", fmt.Errorf("look up %s, included by %s, at the %s: %w", inc, note, at, err)
	}
	for _, entry := range parseLsTree(out) {
		if entry.Path != inc {
			continue
		}
		if entry.Type != "blob" || entry.Mode == modeSymlink {
			return "", fmt.Errorf("review note %s: include %s is not a file at the %s; name each document it holds", note, inc, at) // [lydite:exclude_from_mutation][callers read the kind only when err is nil]
		}
		return "blob", nil
	}
	return "", nil
}

// noteApplies reports whether a note scoped to globs reaches a change touching
// changed. A note without `paths:` applies to every review.
func noteApplies(globs, changed []string) bool {
	if len(globs) == 0 {
		return true
	}
	for _, f := range changed {
		for _, g := range globs {
			if review.MatchGlob(g, f) {
				return true
			}
		}
	}
	return false
}
