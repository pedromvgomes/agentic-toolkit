// Package posttext makes text somebody else wrote safe to quote in a comment or
// on a line of output.
package posttext

import "strings"

// Prose renders a finding's own words, with nothing in them able to open an
// HTML comment.
//
// A body carries exactly one fingerprint marker, and a later run reads
// identity back off the pull request from it. The words around it are written
// by a model that read a diff somebody else wrote, so text arriving as an
// issue or a suggestion can carry a marker of its own choosing — and a reader
// that found two would have no way to tell which one this review meant.
// Breaking the opening delimiter is enough: what is left renders as the four
// characters a person sees, and matches nothing.
func Prose(s string) string {
	return strings.ReplaceAll(strings.TrimSpace(s), "<!--", "&lt;!--")
}

// Label renders a short model-supplied field — a category or a path — for a
// heading or a code span: on one line, through Prose, and with no backtick
// that could close the span it sits in. A category and a path are as much a
// model's words as an issue is, and either can carry a marker of its own.
func Label(s string) string {
	return Prose(strings.ReplaceAll(strings.Join(strings.Fields(s), " "), "`", "'"))
}

// Clip cuts s to n characters, marking the cut. A negative n keeps s whole and
// zero cuts s to nothing, which an empty s already is.
// Cut after Prose, which leaves nothing a cut could reopen as an HTML comment.
//
// A cut field is also put on one line with no backtick and no `<`: a cut can
// fall inside a code fence or an HTML element the field opened, and one left
// open swallows or mis-renders everything after it in the body.
func Clip(s string, n int) string {
	if n < 0 {
		return s
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	cut := strings.Join(strings.Fields(string(r[:n])), " ")
	cut = strings.ReplaceAll(strings.ReplaceAll(cut, "`", "'"), "<", "&lt;")
	return cut + "…"
}

// OneLine is s on one line, through Prose and cut to n characters.
func OneLine(s string, n int) string {
	return Clip(Prose(strings.Join(strings.Fields(s), " ")), n)
}
