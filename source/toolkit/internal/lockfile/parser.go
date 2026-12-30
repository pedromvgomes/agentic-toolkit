package lockfile

import (
	"bytes"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml"
)

// ParseFile reads and decodes a lockfile. It validates the version tag,
// rejects unknown fields, and requires url/ref/sha on every source.
func ParseFile(path string) (*Lockfile, error) {
	raw, err := os.ReadFile(path) // #nosec G304 -- parses the lockfile at the path the invoker named
	if err != nil {
		return nil, &ParseError{Path: path, Kind: ErrIO, Message: err.Error(), Wrapped: err}
	}
	return parseBytes(path, raw)
}

// ParseBytes decodes a lockfile already read into raw, with the checks
// ParseFile applies. path names the file in every error and is never opened,
// so a lockfile read from somewhere other than disk — a commit's tree, say —
// is reported under the path it has there.
func ParseBytes(path string, raw []byte) (*Lockfile, error) {
	return parseBytes(path, raw)
}

func parseBytes(path string, raw []byte) (*Lockfile, error) {
	var lf Lockfile
	dec := yaml.NewDecoder(bytes.NewReader(raw), yaml.Strict())
	if err := dec.Decode(&lf); err != nil {
		line, col := extractYAMLPos(err)
		kind := classifyYAMLError(err)
		return nil, &ParseError{
			Path:    path,
			Line:    line,
			Column:  col,
			Kind:    kind,
			Message: cleanYAMLMessage(err),
			Wrapped: err,
		}
	}
	if lf.Version == 0 {
		return nil, newErr(path, ErrMissingRequired, "version is required")
	}
	if lf.Version != Version {
		hint := ""
		if lf.Version == 1 {
			hint = " (v1 was the consumer-config + preset schema; run `agtk lock` to regenerate as v2)"
		}
		return nil, newErr(path, ErrUnsupportedVersion,
			"lockfile version %d is not supported (this build supports %d)%s", lf.Version, Version, hint)
	}
	for i, s := range lf.Sources {
		if s.URL == "" {
			return nil, newErr(path, ErrMissingRequired, "sources[%d].url is required", i)
		}
		if s.Ref == "" {
			return nil, newErr(path, ErrMissingRequired, "sources[%d].ref is required", i)
		}
		if s.SHA == "" {
			return nil, newErr(path, ErrMissingRequired, "sources[%d].sha is required", i)
		}
		if !IsCommitSHA(s.SHA) {
			return nil, newErr(path, ErrInvalidValue, "sources[%d].sha %q is not a 40 or 64 character hex commit SHA", i, s.SHA)
		}
	}
	return &lf, nil
}

func classifyYAMLError(err error) ErrorKind {
	msg := err.Error()
	if strings.Contains(msg, "unknown field") {
		return ErrUnknownField
	}
	return ErrYAMLSyntax
}

var yamlPosRE = regexp.MustCompile(`\[(\d+):(\d+)\]`)

func extractYAMLPos(err error) (int, int) {
	if se, ok := err.(*yaml.SyntaxError); ok {
		if t := se.Token; t != nil && t.Position != nil {
			return t.Position.Line, t.Position.Column
		}
	}
	m := yamlPosRE.FindStringSubmatch(err.Error())
	if len(m) == 3 {
		var l, c int
		l, _ = strconv.Atoi(m[1]) // #nosec G104 -- best-effort cleanup; the parse error already returned is what matters
		c, _ = strconv.Atoi(m[2]) // #nosec G104 -- best-effort cleanup; the parse error already returned is what matters
		return l, c
	}
	return 0, 0
}

func cleanYAMLMessage(err error) string {
	s := err.Error()
	if i := strings.Index(s, "\n"); i > 0 {
		return strings.TrimSpace(s[:i])
	}
	return strings.TrimSpace(s)
}

// IsCommitSHA reports whether s is a full SHA-1 or SHA-256 commit id in
// lower-case hex. A value that passes cannot be read by git as an option.
func IsCommitSHA(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}
