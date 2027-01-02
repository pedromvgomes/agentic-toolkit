package reviewloop

import (
	"errors"
	"slices"
	"testing"

	"go.pedromvgomes.dev/agentic-toolkit/ledgerdoc"
)

// linear is a history of commits in one line, oldest first, and off beside it. It
// can list no commit of off, as git cannot of one it no longer holds.
type linear struct {
	History
	head      string
	line, off []string
}

func (h linear) Head() (string, error) { return h.head, nil }

func (h linear) IsAncestor(a, b string) (bool, error) {
	from, to := slices.Index(h.line, a), slices.Index(h.line, b)
	return a == b || from >= 0 && from <= to || slices.Contains(h.off, b) && from >= 0, nil
}

func (h linear) ResolveCommit(ref string) (string, error) {
	if slices.Contains(h.line, ref) {
		return ref, nil
	}
	return "", nil
}

func (h linear) CommitsBetween(string, string) ([]string, error) {
	return nil, errors.New("no such commit")
}

// A phase is decided from the ledger and a history alone, with no repository. A
// rejected report whose commit cannot be listed still names it as missing.
func TestAPhaseIsDecidedWithoutARepository(t *testing.T) {
	rejectedAt := func(head string) obj {
		return obj{"step": "pass", "pass": int64(1), "head": "one",
			"violations": []any{obj{"head": head, "errors": []any{"no reason"}}}}
	}
	for name, c := range map[string]struct {
		open    obj
		next    string
		missing []string
	}{
		"a report that can be corrected":         {rejectedAt("two"), "open", nil},
		"a report whose commit left the history": {rejectedAt("gone"), "rejected", []string{"gone"}},
		"a start that left the history":          {obj{"step": "pass", "pass": int64(1), "head": "gone"}, "rejected", []string{"gone"}},
	} {
		h := linear{head: "three", line: []string{"one", "two", "three"}, off: []string{"gone"}}
		l := New(obj{"max": int64(5), "open": c.open}, h)
		st, err := l.State()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if missing := ledgerdoc.AsStrings(st["missing"]); st["next"] != c.next || !slices.Equal(missing, c.missing) {
			t.Errorf("%s: the phase is %v, missing %v; want %s, missing %v", name, st["next"], missing, c.next, c.missing)
		}
	}
}
