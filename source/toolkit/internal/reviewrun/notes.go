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
	// Path is the note's path from the repo root.
	Path string
	// Body is the note's text, without its front matter.
	Body string
	// Includes are the documents the note names that the origin base holds,
	// in the order the note names them.
	Includes []NoteInclude
}

// NoteInclude is one document a note includes, as read at the origin base.
type NoteInclude struct {
	Path string
	Body string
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

// readNotes reads the repo's Review notes at the origin base and returns the
// ones that apply to a change touching changed, with the includes they name
// that the origin base does not hold.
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
func readNotes(dir, originBase string, changed []string) (notes []Note, missing []string, err error) {
	sources, err := listNotes(dir, originBase)
	if err != nil {
		return nil, nil, err
	}
	for _, src := range sources {
		kinds := make([]string, len(src.include))
		for i, inc := range src.include {
			kind, err := includeKind(dir, originBase, src.path, inc)
			if err != nil {
				return nil, nil, err
			}
			kinds[i] = kind
		}
		if !noteApplies(src.paths, changed) {
			continue
		}
		note := Note{Path: src.path, Body: src.body}
		for i, inc := range src.include {
			if kinds[i] == "" {
				// The note says this document holds rules; skipping it in
				// silence reviews the change against rules nobody applies.
				missing = append(missing, inc+" (included by "+src.path+")")
				continue
			}
			body, err := git(dir, "show", originBase+":"+inc)
			if err != nil {
				return nil, nil, fmt.Errorf("read %s, included by %s, at the origin base: %w", inc, src.path, err)
			}
			note.Includes = append(note.Includes, NoteInclude{Path: inc, Body: string(body)})
		}
		notes = append(notes, note)
	}
	return notes, missing, nil
}

// listNotes lists and parses every note the origin base holds.
func listNotes(dir, originBase string) ([]noteSource, error) {
	out, err := git(dir, "ls-tree", "-z", "--full-tree", originBase, "--", review.NotesDir+"/")
	if err != nil {
		return nil, fmt.Errorf("list %s at the origin base: %w", review.NotesDir, err)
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
			return nil, fmt.Errorf("read the note %s at the origin base: %w", name, err)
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

// includeKind reports what the origin base holds at inc: "blob" for a file,
// "" for nothing. A directory, a symlink or a submodule is refused, because
// none of them is a document whose text could be injected.
func includeKind(dir, originBase, note, inc string) (string, error) {
	out, err := git(dir, "ls-tree", "-z", "--full-tree", originBase, "--", inc)
	if err != nil {
		return "", fmt.Errorf("look up %s, included by %s, at the origin base: %w", inc, note, err)
	}
	for _, entry := range parseLsTree(out) {
		if entry.Path != inc {
			continue
		}
		if entry.Type != "blob" || entry.Mode == modeSymlink {
			return "", fmt.Errorf("review note %s: include %s is not a file at the origin base; name each document it holds", note, inc) // [lydite:exclude_from_mutation][callers read the kind only when err is nil]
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
