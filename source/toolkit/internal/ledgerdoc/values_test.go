package ledgerdoc

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

// Every message quotes values as the triage contract's examples do, so a
// loop matching on a message sees the same text whatever type the report used.
func TestReprQuotesEveryJSONValueAsTheContractSpellsIt(t *testing.T) {
	for _, c := range []struct {
		in   any
		want string
	}{
		{nil, "None"},
		{true, "True"},
		{false, "False"},
		{"fp", "'fp'"},
		{json.Number("1.5"), "1.5"},
		{3, "3"},
		{int64(4), "4"},
		{2.5, "2.5"},
		{[]any{"a", nil, true}, "['a', None, True]"},
		{[]string{"a", "b"}, "['a', 'b']"},
		{map[string]any{"b": 1, "a": "x"}, "{'a': 'x', 'b': 1}"},
		{struct{}{}, "{}"},
	} {
		if got := Repr(c.in); got != c.want {
			t.Errorf("repr(%#v) = %s, want %s", c.in, got, c.want)
		}
	}
	if got := Str("plain"); got != "plain" {
		t.Errorf("str of a string is %s, want it unquoted", got)
	}
	if got := Str(7); got != "7" {
		t.Errorf("str(7) = %s", got)
	}
}

// A quoted value is always one token a reader can see the edges of: every
// Quote, backslash and character that does not print is escaped.
func TestQuoteEscapesWhatWouldBlurTheValuesEdges(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"plain", "'plain'"},
		{"it's", `"it's"`},
		{`it's "x"`, `'it\'s "x"'`},
		{`a\b`, `'a\\b'`},
		{"a\nb\rc\td", `'a\nb\rc\td'`},
		{"\x01\x7f", `'\x01\x7f'`},
		{"\u00a0", `'\xa0'`},
		{"\u200b", `'\u200b'`},
		{"\U000e0001", "'\\U000e0001'"},
		{"é ", "'é '"},
		{"\uffff", `'\uffff'`},
	} {
		if got := Quote(c.in); got != c.want {
			t.Errorf("quote(%q) = %s, want %s", c.in, got, c.want)
		}
	}
}

func TestTruthyCountsOnlyAFilledValueAsSet(t *testing.T) {
	set := []any{true, "x", json.Number("1"), json.Number("x"), 1, int64(1), 1.5,
		[]any{1}, []string{"a"}, map[string]any{"a": 1}, struct{}{}}
	unset := []any{nil, false, "", json.Number("0"), 0, int64(0), 0.0,
		[]any{}, []string{}, map[string]any{}}
	for _, v := range set {
		if !Truthy(v) {
			t.Errorf("truthy(%#v) is false", v)
		}
	}
	for _, v := range unset {
		if Truthy(v) {
			t.Errorf("truthy(%#v) is true", v)
		}
	}
}

func TestKindOfNamesEachJSONTypeAndNeverABooleanAsAnInt(t *testing.T) {
	for _, c := range []struct {
		in   any
		want string
	}{
		{nil, KindNone}, {true, KindBool}, {"s", KindStr}, {json.Number("1"), KindInt},
		{json.Number("1e3"), KindFloat}, {json.Number("1.0"), KindFloat}, {2, KindInt},
		{int64(2), KindInt}, {2.0, KindFloat}, {[]any{}, KindList}, {[]string{}, KindList},
		{map[string]any{}, KindDict}, {struct{}{}, "struct {}"},
	} {
		if got := KindOf(c.in); got != c.want {
			t.Errorf("kindOf(%#v) = %s, want %s", c.in, got, c.want)
		}
	}
}

func TestAsIntClampsWhatNoInt64Holds(t *testing.T) {
	for _, c := range []struct {
		in   any
		want int64
	}{
		{3, 3}, {int64(4), 4}, {json.Number("5"), 5},
		{json.Number("99999999999999999999"), math.MaxInt64},
		{json.Number("-99999999999999999999"), math.MinInt64},
		{"6", 0}, {nil, 0},
	} {
		if got := AsInt(c.in); got != c.want {
			t.Errorf("asInt(%#v) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestParseJSONRefusesAnythingButOneUTF8Value(t *testing.T) {
	for in, want := range map[string]string{
		"\xff":      "not UTF-8 text",
		`{} {}`:     "extra data after the JSON value",
		`{} }`:      "invalid character",
		`{`:         "unexpected EOF",
		`{"a": 1}`:  "",
		` [1, 2.5]`: "",
	} {
		_, err := ParseJSON([]byte(in))
		switch {
		case want == "" && err != nil:
			t.Errorf("parseJSON(%q): %v", in, err)
		case want != "" && (err == nil || !strings.Contains(err.Error(), want)):
			t.Errorf("parseJSON(%q) = %v, want an error saying %q", in, err, want)
		}
	}
}

// The ledger and every command's output read the same whatever the
// terminal's encoding: every character outside ASCII is escaped, one outside
// the basic plane as a surrogate pair.
func TestDumpsEscapesEveryCharacterOutsideASCII(t *testing.T) {
	out, err := Dumps(map[string]any{"b": "é😀<", "a": 1})
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"a\": 1,\n  \"b\": \"\\u00e9\\ud83d\\ude00<\"\n}"
	if string(out) != want {
		t.Errorf("dumps = %s, want %s", out, want)
	}
	for in, want := range map[string]string{"\u007f": "\"\u007f\"", "\u0080": `"\u0080"`, "\uffff": `"\uffff"`, "\U00010000": `"\ud800\udc00"`} {
		if out, err := Dumps(in); err != nil || string(out) != want {
			t.Errorf("dumps(%q) = %s, %v, want %s", in, out, err, want)
		}
	}
	if _, err := Dumps(func() {}); err == nil {
		t.Error("dumps encoded a function")
	}
}

func TestListHelpersReadOnlyLists(t *testing.T) {
	if got := AsList([]string{"a"}); len(got) != 1 || got[0] != "a" {
		t.Errorf("asList of strings = %v", got)
	}
	if AsList("a") != nil {
		t.Error("asList of a string is not nil")
	}
	if got := AsStrings([]any{"a", 1, "b"}); strings.Join(got, ",") != "a,b" {
		t.Errorf("asStrings kept %v", got)
	}
	if got := ListOrEmpty(nil); got == nil || len(got) != 0 {
		t.Errorf("listOrEmpty(nil) = %#v", got)
	}
	held := []any{"a"}
	if got := ListOrEmpty(held); len(got) != 1 || got[0] != "a" {
		t.Errorf("listOrEmpty of a list = %#v", got)
	} else if got[0] = "b"; held[0] != "a" {
		t.Error("listOrEmpty returned the list it was given, not a copy")
	}
	if got := SortedKeys(map[string]bool{"b": true, "a": false, "c": true}); strings.Join(got, ",") != "a,b,c" {
		t.Errorf("sortedKeys = %v", got)
	}
	if got := Prefix("abc", 3); got != "abc" {
		t.Errorf("prefix of a string exactly as long = %q", got)
	}
	if got := Prefix("héllo", 2); got != "hé" {
		t.Errorf("prefix = %q", got)
	}
	if got := Prefix("ab", 5); got != "ab" {
		t.Errorf("prefix of a short string = %q", got)
	}
}

func TestARefusalIsItsMessage(t *testing.T) {
	if got := Refuse("no %s", "ledger").Error(); got != "no ledger" {
		t.Errorf("refusal = %q", got)
	}
}
