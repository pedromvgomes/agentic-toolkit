package ledgerdoc

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

var errBroken = errors.New("broken")

// A refusal is told to the person and exits 1, wrapped or not. Any other error is the
// caller's to report, and nothing is printed for it.
func TestOnlyARefusalIsPrintedAsOne(t *testing.T) {
	refusal := Refuse("no %s", "ledger")
	for _, c := range []struct {
		name   string
		err    error
		status int
		stderr string
		left   error
	}{
		{"success", nil, 0, "", nil},
		{"a refusal", refusal, 1, "refused: no ledger\n", nil},
		{"a refusal another error wraps", fmt.Errorf("while saving: %w", refusal), 1, "refused: no ledger\n", nil},
		{"any other error", errBroken, 0, "", errBroken},
	} {
		var stderr strings.Builder
		status, err := Finish(&stderr, c.err)
		if status != c.status || err != c.left || stderr.String() != c.stderr {
			t.Errorf("%s: finished with %d, %v and %q, want %d, %v and %q", c.name, status, err, stderr.String(), c.status, c.left, c.stderr)
		}
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errBroken }

func TestAValueIsPrintedOnALineOfItsOwn(t *testing.T) {
	var out strings.Builder
	if err := Print(&out, Obj{"b": 1, "a": "x"}); err != nil || out.String() != "{\n  \"a\": \"x\",\n  \"b\": 1\n}\n" {
		t.Errorf("printed %q, %v", out.String(), err)
	}
	out.Reset()
	if err := Print(&out, func() {}); err == nil || out.Len() != 0 {
		t.Errorf("a value JSON cannot hold printed %q, %v", out.String(), err)
	}
	if err := Print(brokenWriter{}, 1); !errors.Is(err, errBroken) {
		t.Errorf("a failed write is reported as %v", err)
	}
}
