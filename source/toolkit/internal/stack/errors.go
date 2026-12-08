package stack

import (
	"errors"
	"fmt"
)

// ParseError is returned for any failure when reading or validating a stack
// manifest. It carries the source path and (when known) line/column inside
// the file.
type ParseError struct {
	Path    string
	Line    int
	Column  int
	Kind    ErrorKind
	Message string
	Wrapped error
}

// ErrorKind classifies parser failures so callers (and tests) can branch
// without string-matching messages.
type ErrorKind string

const (
	ErrIO              ErrorKind = "io"
	ErrYAMLSyntax      ErrorKind = "yaml_syntax"
	ErrUnknownField    ErrorKind = "unknown_field"
	ErrMissingRequired ErrorKind = "missing_required"
	ErrInvalidEntry    ErrorKind = "invalid_entry"
	ErrInvalidExtends  ErrorKind = "invalid_extends"
	ErrLegacyConfig    ErrorKind = "legacy_config"
	// ErrLegacyLayout is a working tree holding the entry manifest or its
	// lockfile at the repository root, beside the Toolkit namespace rather
	// than inside it. Reading it there would keep two layouts alive; finding
	// none would treat a managed repo as unmanaged. Its message names the
	// commands that move the files.
	ErrLegacyLayout    ErrorKind = "legacy_layout"
	ErrUnknownPlatform ErrorKind = "unknown_platform"
	ErrRepoOnlyField   ErrorKind = "repo_only_field"
	// ErrInvalidAction is an entry's action list that is malformed: an
	// unknown action or field, a missing from/to, an unsupported variable,
	// a path that escapes its root, or actions on a category whose rendered
	// form is not a directory.
	ErrInvalidAction ErrorKind = "invalid_action"
)

func (e *ParseError) Error() string {
	loc := e.Path
	if e.Line > 0 {
		if e.Column > 0 {
			loc = fmt.Sprintf("%s:%d:%d", e.Path, e.Line, e.Column)
		} else {
			loc = fmt.Sprintf("%s:%d", e.Path, e.Line)
		}
	}
	return fmt.Sprintf("%s: %s: %s", loc, e.Kind, e.Message)
}

func (e *ParseError) Unwrap() error { return e.Wrapped }

// IsKind reports whether err (or any wrapped error) is a *ParseError of the
// given kind.
func IsKind(err error, kind ErrorKind) bool {
	var pe *ParseError
	if errors.As(err, &pe) {
		return pe.Kind == kind
	}
	return false
}

func newErr(path string, kind ErrorKind, format string, args ...interface{}) *ParseError {
	return &ParseError{
		Path:    path,
		Kind:    kind,
		Message: fmt.Sprintf(format, args...),
	}
}
