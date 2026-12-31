package reviewpost

import (
	"errors"
	"maps"
	"slices"

	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
)

// Asking is what the pr phase's ledger leaves to the owner.
type Asking struct {
	Branch    string
	Questions []Question
}

// Waits reports whether the loop still waits for an answer to q.
func (a Asking) Waits(q reviewloop.Question) bool {
	return slices.ContainsFunc(a.Questions, func(o Question) bool { return o.Saved().Subject() == q.Subject() })
}

// Saved is q as the ledger holds it before it is posted.
func (q Question) Saved() reviewloop.Question {
	return reviewloop.Question{Finding: q.Finding, Step: q.Step, Pass: q.Pass, Options: q.Options}
}

// AskingOf is what ledger leaves to the owner. A question the owner answered is
// asked no longer, and a stopped phase asks none.
func AskingOf(ledger *reviewloop.Ledger) (Asking, error) {
	status, err := ledger.Summary(nil)
	if err != nil {
		return Asking{}, err
	}
	a := Asking{Branch: ledgerdoc.AsString(status["branch"])}
	if status["next"] == "stopped" {
		return a, nil
	}
	if status["next"] == "rejected" {
		open, ok := ledger.Open()
		if !ok {
			return Asking{}, errors.New("the ledger is rejected and holds no open step")
		}
		a.Questions = append(a.Questions, stepQuestion(open, status))
	}
	entries := ledger.Entries()
	// The findings that stand, each with the entry that last left it standing.
	standing := map[string]int{}
	for _, fp := range ledgerdoc.AsStrings(status["asked"]) {
		standing[fp] = -1
	}
	if status["next"] == "stalled" {
		for _, fp := range ledgerdoc.AsStrings(status["standing"]) {
			standing[fp] = -1
		}
	}
	for n, e := range entries {
		fp := ledgerdoc.AsString(e["fingerprint"])
		_, stands := standing[fp]
		switch {
		case reviewloop.Remark(e):
		case stands && (e["outcome"] == "asked" || e["outcome"] == "unfixed"), e["outcome"] == "left" && !ledger.Cleared(fp):
			standing[fp] = n
		}
	}
	for _, n := range slices.Sorted(maps.Values(standing)) {
		a.Questions = append(a.Questions, findingQuestion(entries[n], entries, status))
	}
	return a, nil
}

// stepQuestion asks what happens to the open step, which takes no further report.
func stepQuestion(open reviewloop.OpenStep, status map[string]any) Question {
	q := Question{QuestionRef: QuestionRef{Pass: open.Pass, Options: []string{OptionMore, OptionStop}},
		About: AskRejected, Step: open.Step,
		Why:   "The review loop takes no further step: " + ledgerdoc.AsString(status["reason"]) + ".",
		Loses: "nothing this step decided is recorded, so its findings stay undecided and its fixes unreviewed until you answer.",
	}
	for _, raw := range ledgerdoc.AsList(status["violations"]) {
		q.Errors = append(q.Errors, ledgerdoc.AsStrings(raw.(map[string]any)["errors"])...)
	}
	return q
}

// findingQuestion asks about the finding e left standing.
func findingQuestion(e map[string]any, entries []map[string]any, status map[string]any) Question {
	finding, _ := e["finding"].(map[string]any)
	q := Question{
		QuestionRef: QuestionRef{Finding: ledgerdoc.AsString(e["fingerprint"]), Pass: ledgerdoc.AsInt(e["pass"])},
		About:       AskBug, Redesigned: ledgerdoc.AsString(e["redesigned_chain"]),
		Path: ledgerdoc.AsString(e["path"]), Line: int(ledgerdoc.AsInt(e["line"])),
	}
	if e["outcome"] == "left" {
		q.About, q.Options = AskInjection, []string{OptionCleared, OptionStop}
		q.Why = "The change holds text here that reads as an instruction to whoever reviews it, which only a person may judge. " +
			"This question does not repeat it; the finding's own thread does."
		q.Loses = "a reviewer that obeys such text misses what it was told to miss, so approval stays closed until you decide."
		return q
	}
	q.Issue, q.Trigger = ledgerdoc.AsString(finding["issue"]), ledgerdoc.AsString(finding["failure_scenario"])
	q.ReachableBy, q.Loses = ledgerdoc.AsString(e["reachable_by"]), ledgerdoc.AsString(e["loses"])
	switch {
	case e["outcome"] == "unfixed" && e["same_as"] != nil && e["dismissal_check"] == "overturn":
		q.Why = "It was taken for a risk you accepted earlier in this review, and the last check did not agree that it is the same one. " +
			"No fix landed, so the review loop has stopped for you to decide."
	case e["outcome"] == "unfixed":
		q.Why = "The last review pass left it unfixed, so the review loop has stopped."
	case ledgerdoc.Truthy(e["redesign"]):
		q.Why = "Its fixes kept causing new bugs, and a redesign that was to replace them failed."
	default:
		q.Why = "It is in code that was already redesigned once because its fixes kept causing new bugs."
	}
	q.Options = []string{OptionDefer, OptionDirect, OptionStop}
	if !reviewloop.RoomToDirect(ledgerdoc.AsInt(status["passes"])) {
		q.Options = []string{OptionDefer, OptionStop}
	}
	for _, tried := range chainOf(e, entries, status) {
		commit := ledgerdoc.Prefix(ledgerdoc.AsString(tried["commit"]), 12)
		attempt := Attempt{Pass: ledgerdoc.AsInt(tried["pass"]), Path: ledgerdoc.AsString(tried["path"]),
			Line: ledgerdoc.AsInt(tried["line"]), Outcome: attemptOutcome(tried, commit)}
		// The question has already said what this bug is.
		if tried["fingerprint"] != e["fingerprint"] {
			said, _ := tried["finding"].(map[string]any)
			attempt.Issue = ledgerdoc.AsString(said["issue"])
		}
		q.Tried = append(q.Tried, attempt)
	}
	return q
}

// chainOf is the entries of e's chain of fixes, oldest first, and e alone when
// it is in none.
func chainOf(e map[string]any, entries []map[string]any, status map[string]any) []map[string]any {
	is := func(f map[string]any) func(map[string]any) bool {
		return func(o map[string]any) bool { return o["fingerprint"] == f["fingerprint"] && o["pass"] == f["pass"] }
	}
	for _, raw := range ledgerdoc.AsList(status["chains"]) {
		var chain []map[string]any
		for _, f := range ledgerdoc.AsList(raw.(map[string]any)["findings"]) {
			if n := slices.IndexFunc(entries, is(f.(map[string]any))); n >= 0 {
				chain = append(chain, entries[n])
			}
		}
		if slices.ContainsFunc(chain, is(e)) {
			return chain
		}
	}
	return []map[string]any{e}
}

// attemptOutcome says what became of one finding of a chain.
func attemptOutcome(e map[string]any, commit string) string {
	how := map[string]string{"fixed": "fixed", "unfixed": "no fix landed", "asked": "no fix tried"}[ledgerdoc.AsString(e["outcome"])]
	if ledgerdoc.Truthy(e["redesign"]) {
		how = map[bool]string{true: "redesigned", false: "the redesign failed"}[commit != ""]
	}
	if commit != "" {
		return how + " in " + commit
	}
	// A dismissal the Dismissal check overturned keeps the reason it was made
	// for, which is not why its fix failed: the check's is the one that stands.
	if e["dismissal_check"] == "overturn" {
		if said := ledgerdoc.AsString(e["check_reason"]); said != "" {
			how += "; the check of its dismissal said: " + said
		}
	} else if reason := ledgerdoc.AsString(e["reason"]); reason != "" {
		how += ": " + reason
	}
	return how
}
