package reviewloop

import (
	"reflect"
	"strings"
	"testing"
)

// reviewedAt opens the next pass and records in it a review that reported each
// of findings.
func (r *repo) reviewedAt(findings ...FindingLines) {
	r.t.Helper()
	p := r.mustOpenReview()
	fps := []string{}
	for _, f := range findings {
		fps = append(fps, f.Fingerprint)
	}
	if res := r.recordReview(p, Reviewed{Head: p.Head, Available: true, Fingerprints: fps, Findings: findings}); res.code != 0 {
		r.t.Fatalf("the review was not recorded (exit %d):\n%s", res.code, res.stderr)
	}
}

func at(fp string, line int64) FindingLines {
	return FindingLines{Fingerprint: fp, Path: "a.go", Start: line}
}

// fixed is an entry of pass fixed by commit, landing on lands when it is given.
func fixed(pass int64, fp, commit string, lands ...any) obj {
	e := finding(pass, fp, "RED", "fix", "fixed")
	e["commit"] = commit
	if len(lands) > 0 {
		e["lands_on"] = lands[0]
	}
	return e
}

func landing(commit string, fps ...any) map[string]any {
	return map[string]any{"commit": commit, "fingerprints": fps}
}

// openLandings is which fix each finding of the open pass lands on.
func (r *repo) openLandings() any {
	r.t.Helper()
	return r.ledger()["open"].(map[string]any)["reviewed"].(map[string]any)["lands_on"]
}

// chainText is each chain status prints, as its findings' fingerprints and
// what a further finding on it needs.
func chainText(st map[string]any) []string {
	var out []string
	chains, _ := st["chains"].([]any)
	for _, raw := range chains {
		c := raw.(map[string]any)
		var fps []string
		for _, f := range c["findings"].([]any) {
			fps = append(fps, f.(map[string]any)["fingerprint"].(string))
		}
		out = append(out, strings.Join(fps, " > ")+": "+c["next_fix"].(string))
	}
	return out
}

func wantChains(t *testing.T, what string, st map[string]any, want ...string) {
	t.Helper()
	if got := chainText(st); !reflect.DeepEqual(got, want) {
		t.Errorf("%s: the chains are %q, want %q", what, got, want)
	}
}

// A chain grows by the finding that lands on each fix, pass after pass, and
// says what its next fix has to be: a correction, then a redesign.
func TestAChainFollowsEveryFixAFindingLandsOn(t *testing.T) {
	r := newRepo(t)
	r.reviewedAt(at("fp-1", 3))
	if got := r.openLandings(); got != nil {
		t.Errorf("a first pass's finding lands on %v, and no fix is recorded", got)
	}
	c1 := r.commit("a.go", 1)
	r.recordStep([]obj{fixed(1, "fp-1", c1)}, nil, nil)
	wantChains(t, "one fix nothing landed on", r.status())

	r.reviewedAt(at("fp-2", 3))
	if want := map[string]any{"fp-2": landing(c1, "fp-1")}; !reflect.DeepEqual(r.openLandings(), want) {
		t.Errorf("the second pass's landings are %v, want %v", r.openLandings(), want)
	}
	wantChains(t, "a finding on a fix", r.status(), "fp-1 > fp-2: correction")
	c2 := r.commit("a.go", 2)
	r.recordStep([]obj{fixed(2, "fp-2", c2, landing(c1, "fp-1"))}, nil, nil)
	wantChains(t, "a corrected fix", r.status(), "fp-1 > fp-2: redesign")

	r.reviewedAt(at("fp-3", 3))
	wantChains(t, "a finding on a correction", r.status(), "fp-1 > fp-2 > fp-3: redesign")
	last := r.status()["chains"].([]any)[0].(map[string]any)["findings"].([]any)[2].(map[string]any)
	wantFields(t, "the open finding in its chain", last, map[string]any{"pass": 3.0, "lands_on": landing(c2, "fp-2")})
	c3 := r.commit("a.go", 3)
	redesign := fixed(3, "fp-3", c3, landing(c2, "fp-2"))
	redesign["redesign"] = true
	r.recordStep([]obj{redesign}, nil, nil)
	wantChains(t, "a redesigned fix", r.status(), "fp-1 > fp-2 > fp-3: carried")
}

// Only lines a recorded fix wrote start a chain. A finding with no line, on
// code the change wrote before any fix, or on a line the file lacks starts none.
func TestAFindingOnNoFixsLinesStartsNoChain(t *testing.T) {
	r := newRepo(t)
	r.reviewedAt(at("fp-1", 3))
	c1 := r.commitFile("b.go", "one\ntwo\n")
	r.recordStep([]obj{fixed(1, "fp-1", c1)}, nil, nil)
	r.reviewedAt(FindingLines{Fingerprint: "no-line", Path: "b.go"}, FindingLines{Fingerprint: "no-path", Start: 1},
		at("other-code", 3), FindingLines{Fingerprint: "past-the-end", Path: "b.go", Start: 40})
	if got := r.openLandings(); got != nil {
		t.Errorf("findings on no fix's lines land on %v", got)
	}
	wantChains(t, "findings on no fix's lines", r.status())
}

// A commit no finding's fix names can push a fix's lines down the file: the
// finding on them still lands on the fix, and not on that commit.
func TestAFindingLandsOnAFixWhoseLinesALaterCommitMoved(t *testing.T) {
	r := newRepo(t)
	r.reviewedAt(at("fp-1", 1))
	c1 := r.commitFile("b.go", "one\ntwo\n")
	r.recordStep([]obj{fixed(1, "fp-1", c1)}, nil, nil)
	r.commitFile("b.go", "a header\nanother line\none\ntwo\n")
	r.reviewedAt(FindingLines{Fingerprint: "on-the-fix", Path: "b.go", Start: 3, End: 4},
		FindingLines{Fingerprint: "on-the-header", Path: "b.go", Start: 1})
	if want := map[string]any{"on-the-fix": landing(c1, "fp-1")}; !reflect.DeepEqual(r.openLandings(), want) {
		t.Errorf("the landings are %v, want %v", r.openLandings(), want)
	}
}

// A finding over lines several fixes wrote lands on the newest of them, the
// one whose chain is longest.
func TestAFindingOverSeveralFixesLandsOnTheNewest(t *testing.T) {
	r := newRepo(t)
	r.reviewedAt(at("fp-1", 1), at("fp-2", 2))
	c1 := r.commitFile("b.go", "one\ntwo\n")
	c2 := r.commitFile("b.go", "one\ntwo, corrected\n")
	r.recordStep([]obj{fixed(1, "fp-1", c1), fixed(1, "fp-2", c2)}, nil, nil)
	r.reviewedAt(FindingLines{Fingerprint: "fp-3", Path: "b.go", Start: 1, End: 2})
	if want := map[string]any{"fp-3": landing(c2, "fp-2")}; !reflect.DeepEqual(r.openLandings(), want) {
		t.Errorf("the landings are %v, want %v", r.openLandings(), want)
	}
}

// A finding a redesign did not close stands: the phase is carried, neither
// clean nor stalled, and takes no pass until HEAD moves. A later fix of the
// finding, or the owner's acceptance of it, settles it; a later dismissal of
// it does not.
func TestACarriedFindingKeepsThePhaseFromClean(t *testing.T) {
	r := newRepo(t)
	r.reviewedAt(at("fp-1", 3))
	r.recordStep([]obj{finding(1, "fp-1", "RED", "fix", "carried")}, nil, nil)
	wantFields(t, "a phase with a carried finding", r.status(),
		map[string]any{"next": "carried", "standing": []any{"fp-1"}, "carried": []any{"fp-1"}})
	if got := r.mustReport(); !strings.Contains(got, "Carried: no further fix is tried in this phase; the findings stand.") {
		t.Errorf("the report does not say how the phase ended:\n%s", got)
	}
	_, res := r.openReview(nil)
	wantFailure(t, "a review of a carried phase", res,
		"refused: the phase is carried: nothing is left to review but findings a redesign did not close\n")

	for outcome, want := range map[string]string{"dismissed": "carried", "fixed": "clean", "accepted": "clean"} {
		r := newRepo(t)
		r.reviewedAt(at("fp-1", 3))
		r.recordStep([]obj{finding(1, "fp-1", "RED", "fix", "carried")}, nil, nil)
		r.commit("b.go", 1)
		r.mustOpenReview()
		later := finding(2, "fp-1", "RED", "fix", outcome)
		if outcome == "dismissed" {
			later["dismissal_check"] = "agree"
		}
		r.recordStep([]obj{later}, nil, nil)
		if got := r.status()["next"]; got != want {
			t.Errorf("a carried finding later %s leaves the phase %v, want %s", outcome, got, want)
		}
		if listed := strings.Contains(r.mustReport(), "### Carried"); listed != (want == "carried") {
			t.Errorf("a carried finding later %s is listed as carried: %v", outcome, listed)
		}
	}
}

// Commits of the pass that carried a finding are still reviewed, and the
// finding is named beside whatever the phase does next.
func TestACarriedFindingIsNamedWhileThePhaseGoesOn(t *testing.T) {
	r := newRepo(t)
	r.begin(BeginOptions{Max: 1})
	c1 := r.commit("a.go", 1)
	r.recordStep([]obj{finding(1, "fp-1", "RED", "fix", "carried"), fixed(1, "fp-2", c1)}, nil, nil)
	wantFields(t, "a capped phase with a carried finding", r.status(),
		map[string]any{"next": "capped", "carried": []any{"fp-1"}})
}

// The report names each redesign with the fix it replaced, and each finding
// carried or asked.
func TestReportNamesRedesignsAndWhatTheyDidNotClose(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	c1 := r.commit("a.go", 1)
	done := fixed(1, "fp-1", c1, landing(strings.Repeat("b", 40), "fp-0"))
	done["redesign"] = true
	failed := finding(1, "fp-2", "RED", "fix", "carried")
	failed["redesign"] = true
	r.recordStep([]obj{done, failed, finding(1, "fp-3", "AMBER", "fix", "asked")}, nil, nil)
	got := r.mustReport()
	for _, want := range []string{
		"| 1 | 2 | 1 | 0 | 1 | 0 | 0 | 0 | 0 | 1 | 1 | 0 | 0 | 0 |",
		"\n### Redesigns\n\n- `fp-1` at `a.go:3` (pass 1), fixed by `" + c1[:12] + "`, in place of `bbbbbbbbbbbb`\n" +
			"- `fp-2` at `a.go:3` (pass 1), carried\n",
		"\n### Carried\n\n- `fp-2` at `a.go:3` (pass 1)\n",
		"\n### Asked\n\n- `fp-3` at `a.go:3` (pass 1)\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the report has no %q:\n%s", want, got)
		}
	}
}

// What joins two findings in one chain is a fix they share, by making it or by
// landing on it, or the redesign they were carried from. Nothing else does.
func TestAChainHoldsOnlyWhatSharesAFixOrARedesign(t *testing.T) {
	from := func(fp, chain string) obj {
		f := finding(1, fp, "RED", "fix", "unfixed")
		f["redesigned_chain"] = chain
		return f
	}
	ledger := obj{"entries": []any{
		fixed(1, "one", "c1"), fixed(1, "same-commit", "c1"), fixed(1, "alone", "c2"),
		from("carried", "r1"), from("carried-too", "r1"), from("carried-alone", "r2"),
		finding(1, "in-none", "RED", "fix", "unfixed"), fixed(2, "on-one", "c3", landing("c1", "one")),
	}}
	var got []string
	for _, chain := range chains(ledger) {
		var fps []string
		for _, e := range chain {
			fps = append(fps, e["fingerprint"].(string))
		}
		got = append(got, strings.Join(fps, " "))
	}
	want := []string{"alone", "carried carried-too", "carried-alone", "one same-commit on-one"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the chains are %q, want %q", got, want)
	}
}
