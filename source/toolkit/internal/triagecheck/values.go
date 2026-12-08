package triagecheck

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// obj is a JSON object as the checker reads and writes it. The ledger and every
// document a step hands the checker stay generic JSON values, so a key the
// checker does not read survives a load and a save unchanged.
type obj = map[string]any

// The names a JSON value's type is given in the checker's messages, and the
// kinds a field may be required to hold.
const (
	kindNone  = "NoneType"
	kindBool  = "bool"
	kindStr   = "str"
	kindInt   = "int"
	kindFloat = "float"
	kindList  = "list"
	kindDict  = "dict"
)

// kindOf names the type of a decoded JSON value. A number is an int when its
// literal has no fraction or exponent, and a float otherwise; a boolean is
// never an int.
func kindOf(v any) string {
	switch x := v.(type) {
	case nil:
		return kindNone
	case bool:
		return kindBool
	case string:
		return kindStr
	case json.Number:
		if strings.ContainsAny(string(x), ".eE") {
			return kindFloat
		}
		return kindInt
	case int, int64:
		return kindInt
	case float64:
		return kindFloat
	case []any, []string:
		return kindList
	case map[string]any:
		return kindDict
	default:
		return fmt.Sprintf("%T", v)
	}
}

// parseJSON decodes data as one JSON value, numbers kept as their literals. A
// document that is not UTF-8, or that holds anything after its value, is
// refused.
func parseJSON(data []byte) (any, error) {
	if !utf8.Valid(data) {
		return nil, errors.New("not UTF-8 text")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, errors.New("extra data after the JSON value")
		}
		return nil, err
	}
	return v, nil
}

// dumps renders v as indented JSON with sorted keys and every character
// outside ASCII escaped, so the ledger and each command's output read the same
// whatever the terminal's encoding.
func dumps(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	raw := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	var out bytes.Buffer
	for len(raw) > 0 {
		r, size := utf8.DecodeRune(raw)
		if r < utf8.RuneSelf {
			out.WriteByte(raw[0])
		} else if r > 0xFFFF {
			hi, lo := utf16.EncodeRune(r)
			fmt.Fprintf(&out, `\u%04x\u%04x`, hi, lo)
		} else {
			fmt.Fprintf(&out, `\u%04x`, r)
		}
		raw = raw[size:]
	}
	return out.Bytes(), nil
}

// truthy reports whether v counts as set: not null, false, zero, an empty
// string, an empty list or an empty object.
func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case json.Number:
		f, err := x.Float64()
		return err != nil || f != 0
	case int:
		return x != 0
	case int64:
		return x != 0
	case float64:
		return x != 0
	case []any:
		return len(x) > 0
	case []string:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	default:
		return true
	}
}

// asInt reads an integer the ledger holds. One too large for an int64 is
// clamped, which no pass number or cap reaches.
func asInt(v any) int64 {
	switch x := v.(type) {
	case int:
		return int64(x)
	case int64:
		return x
	case json.Number:
		n, err := strconv.ParseInt(string(x), 10, 64)
		if err != nil {
			if strings.HasPrefix(string(x), "-") {
				return math.MinInt64
			}
			return math.MaxInt64
		}
		return n
	}
	return 0
}

// asString is v when it is a string, and "" otherwise.
func asString(v any) string {
	s, _ := v.(string)
	return s
}

// asList is v when it is a list, and nil otherwise.
func asList(v any) []any {
	switch x := v.(type) {
	case []any:
		return x
	case []string:
		return strsToAny(x)
	}
	return nil
}

// asStrings is the strings v holds when it is a list; anything else in it is
// left out.
func asStrings(v any) []string {
	var out []string
	for _, item := range asList(v) {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// strsToAny is items as a JSON list, never null.
func strsToAny(items []string) []any {
	out := make([]any, 0, len(items))
	for _, s := range items {
		out = append(out, s)
	}
	return out
}

// listOrEmpty is v when it is a list, and an empty list when it is unset.
func listOrEmpty(v any) []any {
	if l := asList(v); l != nil {
		return append([]any{}, l...)
	}
	return []any{}
}

// sortedKeys is the keys of set, sorted.
func sortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// prefix is s's first n characters, or s when it is shorter.
func prefix(s string, n int) string {
	r := []rune(s)
	return string(r[:min(n, len(r))])
}

// repr renders a value as the checker's messages quote it: a string in
// quotes, null as None, booleans as True and False, lists and objects with
// their items quoted the same way.
func repr(v any) string {
	switch x := v.(type) {
	case nil:
		return "None"
	case bool:
		if x {
			return "True"
		}
		return "False"
	case string:
		return quote(x)
	case json.Number:
		return string(x)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case []any:
		parts := make([]string, len(x))
		for i, item := range x {
			parts[i] = repr(item)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case []string:
		return repr(strsToAny(x))
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, len(keys))
		for i, k := range keys {
			parts[i] = quote(k) + ": " + repr(x[k])
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return fmt.Sprint(v)
}

// str renders a value as a message interpolates it: a string as itself,
// anything else as repr does.
func str(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return repr(v)
}

// quote puts s in single quotes, or in double quotes when it holds a single
// quote and no double one, escaping the backslash, the quote and every
// character that does not print.
func quote(s string) string {
	q := byte('\'')
	if strings.ContainsRune(s, '\'') && !strings.ContainsRune(s, '"') {
		q = '"'
	}
	var b strings.Builder
	b.WriteByte(q)
	for _, r := range s {
		switch {
		case r == '\\':
			b.WriteString(`\\`)
		case r == rune(q):
			b.WriteByte('\\')
			b.WriteByte(q)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case !unicode.IsPrint(r) && r != ' ':
			if r <= 0xff { // [lydite:exclude_from_mutation][U+00FF prints, so no rune at the boundary reaches this case]
				fmt.Fprintf(&b, `\x%02x`, r)
			} else if r <= 0xffff {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				fmt.Fprintf(&b, `\U%08x`, r)
			}
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte(q)
	return b.String()
}

// splitLines splits text at each line break, a carriage return included.
func splitLines(text string) []string {
	if text == "" {
		return nil
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
}
