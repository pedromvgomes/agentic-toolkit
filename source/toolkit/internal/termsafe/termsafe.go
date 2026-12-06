// Package termsafe makes text safe to write to a terminal.
package termsafe

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Visible replaces every control character in s other than tab and newline
// with its escape — \x1b for a C0 control or DEL, \u009b for a C1 control —
// and every byte that is not valid UTF-8 with its \x escape, so text from an
// unreviewed source cannot move the cursor, erase a line or set a title.
func Visible(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&b, "\\x%02x", s[i])
		case r == '\t' || r == '\n':
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, "\\x%02x", r)
		case r >= 0x80 && r <= 0x9f:
			fmt.Fprintf(&b, "\\u%04x", r)
		default:
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	return b.String()
}

// JSONControls rewrites DEL and the C1 controls in marshalled JSON as \u
// escapes. encoding/json already escapes the C0 controls, and a raw DEL or
// C1 character inside a string is valid JSON, so the rewrite keeps it valid
// and decodes to the same value.
func JSONControls(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			fmt.Fprintf(&b, "\\u%04x", r)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
