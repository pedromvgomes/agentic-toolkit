package tests

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/review"
)

// condition is the one condition cond writes, as a manifest's rule holds it.
func condition(t *testing.T, cond string) review.Condition {
	t.Helper()
	return mustParse(t, rule(cond)).Escalate[0].All[0]
}

// Each operator holds on its own side of the count it names, the count itself included
// only where the operator's name says so.
func TestACountIsComparedAsItsOperatorNames(t *testing.T) {
	for op, holds := range map[string][3]bool{
		"gt": {false, false, true}, "gte": {false, true, true}, "lt": {true, false, false}, "lte": {true, true, false}, "eq": {false, true, false},
	} {
		for i, n := range []int{9, 10, 11} {
			p := profile(n, n, review.AvailableCount(n))
			for _, key := range []string{"changed_lines", "changed_files", "referencing_files"} {
				got, err := review.Evaluate(condition(t, key+": {"+op+": 10}"), p, review.ContextPR)
				if err != nil || got != holds[i] {
					t.Errorf("%s of %d %s 10 is %v, %v; want %v", key, n, op, got, err, holds[i])
				}
			}
		}
	}
}

// A set's operator says how many of its members decide: one is enough to hold `in` and
// to fail `not_in`, and every one is needed for `all_in`.
func TestASetOfSignalsIsTestedAsItsOperatorNames(t *testing.T) {
	both := []review.Signal{review.SignalConcurrency, review.SignalFixRevert}
	for _, c := range []struct {
		op      string
		present []review.Signal
		want    bool
	}{
		{"in", nil, false}, {"in", both[:1], true}, {"in", both, true},
		{"not_in", nil, true}, {"not_in", both[1:], false}, {"not_in", both, false},
		{"all_in", nil, false}, {"all_in", both[:1], false}, {"all_in", both, true},
	} {
		got, err := review.Evaluate(condition(t, "signals: {"+c.op+": [concurrency, fix-revert]}"), profile(1, 1, review.AvailableCount(0), c.present...), review.ContextPR)
		if err != nil || got != c.want {
			t.Errorf("%s with %v present is %v, %v; want %v", c.op, c.present, got, err, c.want)
		}
	}
}

// not_matches negates the whole condition: one matching path among many fails it.
func TestPathsThatMustNotMatchFailOnOneThatDoes(t *testing.T) {
	c := condition(t, `touches: {not_matches: ["docs/**"]}`)
	for want, paths := range map[bool][]string{true: {"a.go", "b.go"}, false: {"a.go", "docs/x.md"}} {
		got, err := review.Evaluate(c, withPaths(profile(2, 2, review.AvailableCount(0)), paths...), review.ContextPR)
		if err != nil || got != want {
			t.Errorf("%v is %v, %v; want %v", paths, got, err, want)
		}
	}
}

// A condition outside the vocabulary is an error. Read as false, it would be a rule
// that silently never fires.
func TestAConditionOutsideTheVocabularyIsAnErrorAndNotFalse(t *testing.T) {
	present := profile(1, 1, review.AvailableCount(0), review.SignalConcurrency)
	for name, c := range map[string]review.Condition{
		"a key":                          {Key: "weather", Operator: review.OpEq},
		"an operator, a signal present":  {Key: review.KeySignals, Operator: review.OpEq, Signals: []review.Signal{review.SignalConcurrency}},
		"an operator, no signals at all": {Key: review.KeySignals, Operator: review.OpEq},
	} {
		if got, err := review.Evaluate(c, present, review.ContextPR); err == nil || got {
			t.Errorf("%s nobody knows is %v, %v; want an error", name, got, err)
		}
	}
	if got, err := review.Evaluate(review.Condition{Key: review.KeyChangedLines, Operator: review.OpMatches, Number: 1}, present, review.ContextPR); got {
		t.Errorf("a count compared by no numeric operator holds: %v, %v", got, err)
	}
}

// Each thing a condition can be written wrong as is refused with what it should be.
func TestAConditionWrittenWrongIsRefusedWithWhatItTakes(t *testing.T) {
	for cond, want := range map[string]string{
		`{}`:                          "this one is empty",
		`[touches]`:                   "a condition is one `key: {operator: value}` mapping",
		`touches: {}`:                 "this one has none",
		`touches: {matches: 3}`:       "takes globs: 3 is neither a string nor a list of strings",
		`touches: {matches: [3]}`:     "3 is not a string",
		`touches: {matches: ""}`:      "the value is empty",
		`touches: {matches: [a, ""]}`: "the list has an empty member",
		`context: {in: 3}`:            "takes context names",
		`changed_lines: {gte: many}`:  "many is not a whole number",
		`changed_lines: {gte: 1.5}`:   "1.5 is not a whole number",
	} {
		if err := refuse(t, rule(cond)); !strings.Contains(err.Error(), want) {
			t.Errorf("%s is refused with %q, want %q", cond, err, want)
		}
	}
}

func TestOneGlobNeedsNoList(t *testing.T) {
	if got := condition(t, `touches: {matches: "a/**"}`).Globs; len(got) != 1 || got[0] != "a/**" {
		t.Errorf("the globs are %q, want the one written", got)
	}
}

// A run that names no CLI or no prompt, a panel that runs nothing and a context with no
// panel are refused where they are written, not when a review reaches them.
func TestAManifestMissingWhatARunNeedsIsRefusedByItsField(t *testing.T) {
	for _, c := range []struct{ old, new, field string }{
		{"judge:     {provider: claudecode, model: opus,   prompt: builtin:judge}", "judge: {prompt: builtin:judge}", "judge.provider"},
		{"validator: {provider: claudecode, model: sonnet, prompt: builtin:validator}", "validator: {provider: claudecode}", "validator.prompt"},
		{"quick:    {reviewers: [correctness]}", "quick: {reviewers: [correctness], quorum: -1}", "panels.quick.quorum"},
		{"quick:    {reviewers: [correctness]}", "quick: {reviewers: [correctness], validator: {provider: claudecode}}", "panels.quick.validator.prompt"},
		{"  worktree: quick\n", "", "defaults.worktree"},
		{"- to: standard\n    all", "- all", "escalate[2].to"},
		{"prompt: builtin:judge", "prompt: [a]", "cannot unmarshal"},
		{"prompt: builtin:judge", "prompt: 'builtin:'", "names no builtin prompt"},
		{"prompt: builtin:judge", "prompt: ''", "judge.prompt"},
	} {
		src := strings.Replace(complete, c.old, c.new, 1)
		if src == complete {
			t.Fatalf("the manifest holds no %q", c.old)
		}
		if err := expectFailure(t, src); !strings.Contains(err.Error(), c.field) {
			t.Errorf("with %q the manifest is refused with %q, want %q", c.new, err, c.field)
		}
	}
	if err := expectFailure(t, "version: 1\nreviewers:\n  a: {provider: claudecode, prompt: builtin:correctness}\n"); !strings.Contains(err.Error(), "at least one panel") {
		t.Errorf("a manifest with no panel is refused with %q", err)
	}
	if _, err := review.ParsePromptRef(""); err == nil {
		t.Error("an empty prompt reference was read")
	}
	if _, err := review.ParseFile(filepath.Join(t.TempDir(), "none.yaml")); err == nil || !strings.Contains(err.Error(), "none.yaml") {
		t.Errorf("a manifest that is not there gave %v", err)
	}
}
