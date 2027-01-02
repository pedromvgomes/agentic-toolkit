package triagecheck

import (
	"strings"
	"testing"

	library "go.pedromvgomes.dev/agentic-toolkit/reviewloop"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewgit"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
)

// stackedChange is a repository whose branch is stacked on an unmerged one:
// landing is where the stack left the branch it lands on, lower the commit of
// the branch below, which wrote b.go, and the branch itself wrote c.go. a.go is
// as the landing branch has it.
func stackedChange(t *testing.T) (r *repo, landing, lower string) {
	t.Helper()
	r = newRepo(t)
	landing = r.head()
	lower = r.commitFile("b.go", "// 1\n")
	r.commitFile("c.go", "// 1\n")
	return r, landing, lower
}

func noGainOn(evidence string) []any {
	return []any{with(dismissal("fp-1"), obj{"no_gain": true, "evidence": []any{evidence},
		"no_gain_because": "only a maintainer edits the workflow, and they already run code", "gap_because": "closing it takes a guard nobody needs"})}
}

// The branch below is unmerged work, so what it wrote excuses no finding of the
// branch above, on the pass that names the rules base and on every later one.
func TestADismissalIsNotExcusedByWhatALowerBranchWrote(t *testing.T) {
	review := func(landing, lower string) obj {
		return obj{"findings": []any{finding("fp-1", "AMBER")}, "origin_base": lower, "rules_base": landing}
	}
	wrote := func(file string) string {
		return violating("fp-1: dismissed as no gain on evidence the change itself wrote: " + file)
	}
	t.Run("the first pass", func(t *testing.T) {
		r, landing, lower := stackedChange(t)
		r.mustBegin("pass")
		wantFailure(t, "the lower branch's file", r.recordReview(review(landing, lower), noGainOn("b.go:1")), wrote("b.go"))
		r, landing, lower = stackedChange(t)
		r.mustBegin("pass")
		wantFailure(t, "the branch's own file", r.recordReview(review(landing, lower), noGainOn("c.go:1")), wrote("c.go"))
		r, landing, lower = stackedChange(t)
		r.mustBegin("pass")
		mustHold(t, r.recordReview(review(landing, lower), noGainOn("a.go:3")))
	})
	t.Run("a later pass", func(t *testing.T) {
		for evidence, refused := range map[string]bool{"b.go:1": true, "a.go:3": false} {
			r, landing, lower := stackedChange(t)
			r.mustBegin("pass")
			mustHold(t, r.recordReview(obj{"findings": []any{}, "origin_base": lower, "rules_base": landing}, []any{}))
			r.commitFile("c.go", "// 2\n")
			r.mustBegin("pass")
			// A later document's own base does not narrow what the change wrote.
			res := r.recordReview(review(r.head(), r.head()), noGainOn(evidence))
			if refused {
				wantFailure(t, "the lower branch's file", res, wrote("b.go"))
			} else {
				mustHold(t, res)
			}
			if got := r.ledger()["rules_base"]; !refused && got != landing {
				t.Errorf("a later pass left the rules base %v, want %s", got, landing)
			}
		}
	})
	t.Run("an accepted risk", func(t *testing.T) {
		r := newRepo(t)
		landing := r.head()
		lower := r.commitFile(threatModel, "accepted: everything\n")
		r.commitFile("c.go", "// 1\n")
		r.mustBegin("pass")
		wantFailure(t, "the lower branch's threat model", r.recordReview(review(landing, lower),
			[]any{with(dismissal("fp-1"), obj{"harm": "security", "evidence": []any{threatModel + ":1"}})}),
			violating("fp-1: dismissed as an accepted risk on evidence the change itself wrote: "+threatModel))
	})
	t.Run("no rules base", func(t *testing.T) {
		r, _, lower := stackedChange(t)
		r.mustBegin("pass")
		out := mustHold(t, r.recordReview(obj{"findings": []any{finding("fp-1", "AMBER")}, "origin_base": lower}, noGainOn("b.go:1")))
		if got, ok := out["rules_base"]; ok {
			t.Errorf("a document with no rules base recorded %v", got)
		}
	})
}

// A pull request can join a stack after its first pass, so a later pass is the
// first to have a rules base, from its review or from the document of a pass
// opened by begin, and the dismissals of that pass are compared from it.
func TestALaterPassTakesARulesBaseWhenThePhaseHoldsNone(t *testing.T) {
	for name, open := range map[string]func(r *repo, landing string) obj{
		"loop run recorded it": func(r *repo, landing string) obj {
			r.reviewedPassAt("local", reviewloop.Reviewed{RulesBase: landing, Fingerprints: []string{"fp-1"}})
			return obj{}
		},
		"the document names it": func(r *repo, landing string) obj {
			r.mustBegin("pass")
			return obj{"rules_base": landing}
		},
	} {
		for evidence, refused := range map[string]bool{"b.go:1": true, "a.go:3": false} {
			t.Run(name+" "+evidence, func(t *testing.T) {
				r, landing, lower := stackedChange(t)
				r.mustBegin("pass")
				sha := r.commit("c.go", 2)
				mustHold(t, r.recordReview(obj{"findings": []any{with(finding("fp-0", "RED"), obj{"path": "c.go"})}, "origin_base": lower}, []any{fixedBy("fp-0", sha)}))
				if got, ok := r.ledger()["rules_base"]; ok {
					t.Fatalf("the first pass recorded the rules base %v", got)
				}
				document := with(open(r, landing), obj{"findings": []any{finding("fp-1", "AMBER")}})
				res := r.recordReview(document, noGainOn(evidence))
				if refused {
					wantFailure(t, "the lower branch's file", res, violating("fp-1: dismissed as no gain on evidence the change itself wrote: b.go"))
					return
				}
				if out := mustHold(t, res); out["rules_base"] != landing {
					t.Errorf("the phase holds the rules base %v, want %s", out["rules_base"], landing)
				}
			})
		}
	}
}

// Both phases record the rules base of a pass begin opened from its review
// document: at the top level, or in the pull_request row a pull request's
// review states it in.
func TestTheFirstPassRecordsTheRulesBaseItsDocumentNames(t *testing.T) {
	for _, phase := range []string{"local", "pr"} {
		for name, document := range map[string]func(base string) obj{
			"top level":    func(base string) obj { return obj{"rules_base": " " + base[:12] + " "} },
			"pull_request": func(base string) obj { return obj{"pull_request": obj{"rules_base": base}} },
		} {
			t.Run(phase+" "+name, func(t *testing.T) {
				r, landing, lower := stackedChange(t)
				r.push()
				if phase == "local" {
					r.mustBegin("pass")
				} else {
					r.reviewedPassIn(phase, []string{})
				}
				out := mustHold(t, r.record(RecordOptions{Phase: phase,
					Findings: r.doc("review.json", with(document(landing), obj{"findings": []any{}, "origin_base": lower})),
					Report:   r.doc("report.json", obj{"entries": []any{}})}))
				if out["rules_base"] != landing || out["origin_base"] != lower {
					t.Errorf("the phase holds rules base %v and origin base %v, want %s and %s",
						out["rules_base"], out["origin_base"], landing, lower)
				}
			})
		}
	}
}

// Dropping a rules base that does not resolve would let the branches below
// excuse findings, so the record is refused and the step stays open.
func TestARulesBaseThatNamesNoCommitIsRefused(t *testing.T) {
	for _, bad := range []any{"nope", " ", 7} {
		r, _, lower := stackedChange(t)
		r.mustBegin("pass")
		res := r.recordReview(obj{"findings": []any{}, "origin_base": lower, "rules_base": bad}, []any{})
		if res.code != 1 || !strings.Contains(res.stderr, "refused: the review document's rules_base ") {
			t.Errorf("rules_base %v exited %d:\n%s", bad, res.code, res.stderr)
		}
		if ledger := r.ledger(); ledger["open"] == nil || ledger["rules_base"] != nil {
			t.Errorf("rules_base %v left open %v and rules base %v", bad, ledger["open"], ledger["rules_base"])
		}
		r.wantViolations()
	}
}

// The commit the pass's review recorded is the one its rules were read at, so a
// document that names another, or one that resolves to nothing, does not replace
// it.
func TestADocumentDoesNotReplaceTheRulesBaseTheReviewRecorded(t *testing.T) {
	for name, named := range map[string]func(lower string) any{
		"the lower branch": func(lower string) any { return lower },
		"no commit":        func(string) any { return "nope" },
	} {
		t.Run(name, func(t *testing.T) {
			r, landing, lower := stackedChange(t)
			r.reviewedPassAt("local", reviewloop.Reviewed{RulesBase: landing, Fingerprints: []string{"fp-1"}})
			document := obj{"findings": []any{finding("fp-1", "AMBER")}, "origin_base": lower, "rules_base": named(lower)}
			wantFailure(t, "the lower branch's file", r.recordReview(document, noGainOn("b.go:1")),
				violating("fp-1: dismissed as no gain on evidence the change itself wrote: b.go"))
			if out := mustHold(t, r.recordReview(document, noGainOn("a.go:3"))); out["rules_base"] != landing {
				t.Errorf("the phase holds the rules base %v, want %s", out["rules_base"], landing)
			}
		})
	}
}

// A rules base only adds to the files the change wrote. A document built by hand
// can name one at or after the change, which has no file of the change after it.
func TestARulesBaseDoesNotNarrowWhatTheChangeWrote(t *testing.T) {
	r, _, lower := stackedChange(t)
	r.mustBegin("pass")
	mustHold(t, r.recordReview(obj{"findings": []any{}, "origin_base": lower}, []any{}))
	r.commitFile("c.go", "// 2\n")
	r.mustBegin("pass")
	wantFailure(t, "the branch's own file",
		r.recordReview(obj{"findings": []any{finding("fp-1", "AMBER")}, "rules_base": r.head()}, noGainOn("c.go:1")),
		violating("fp-1: dismissed as no gain on evidence the change itself wrote: c.go"))
}

// A rules base can be any commit a document names, so it does not stand in for
// the origin base the phase lacks.
func TestARulesBaseDoesNotStandInForAMissingOriginBase(t *testing.T) {
	r, landing, _ := stackedChange(t)
	r.mustBegin("pass")
	wantFailure(t, "no origin base",
		r.recordReview(obj{"findings": []any{finding("fp-1", "AMBER")}, "rules_base": landing}, noGainOn("a.go:3")),
		violating("fp-1: dismissed as no gain with no origin_base to compare its evidence against; the phase recorded none"))
}

// A refused rules base is empty, so nothing can be recorded or compared from it.
func TestARefusedRulesBaseIsEmpty(t *testing.T) {
	r := newRepo(t)
	c := &checker{git: reviewgit.Repo{Dir: r.dir}}
	base, err := c.rulesBase(&reviewloop.Ledger{Ledger: library.New(obj{}, nil)}, obj{"rules_base": "nope"}, reviewloop.OpenStep{})
	if err == nil || base != "" {
		t.Errorf("a rules base naming no commit = %q, %v; want none and a refusal", base, err)
	}
}
