package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
	"github.com/pedromvgomes/agentic-toolkit/internal/triagecheck"
)

// stackedLoopRepo is a checkout of feature/x, stacked on the unmerged branch
// lower, with the commit main and the commit lower are at.
func stackedLoopRepo(t *testing.T) (work, landing, lower string) {
	t.Helper()
	work, landing, _ = loopRepo(t, "lower")
	lower = commitTo(t, work, "lower.go", "package a\n\nfunc lower() {}\n")
	loopGit(t, work, "checkout", "--quiet", "-b", "feature/x")
	localChange(t, work)
	return work, landing, lower
}

// recordTriage records the open local pass as `triage record` does, from the
// review document a run printed, accounting for commit as one that fixes no
// finding.
func recordTriage(t *testing.T, work, document, commit string) {
	t.Helper()
	report := fmt.Sprintf(`{"entries": [], "other_commits": [{"commit": %q, "reason": "a test"}]}`, commit)
	if code, stderr := triageRecord(t, work, "local", document, report); code != 0 {
		t.Fatalf("the pass was not recorded: %d\n%s", code, stderr)
	}
}

// triageRecord runs `triage record` on work's open pass of phase and returns its
// exit code and what it wrote to stderr.
func triageRecord(t *testing.T, work, phase, document, report string) (int, string) {
	t.Helper()
	dir := t.TempDir()
	doc := func(name, body string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	var out, errOut strings.Builder
	code, err := triagecheck.Record(reviewloop.Options{Dir: work, Stdout: &out, Stderr: &errOut}, triagecheck.RecordOptions{
		Phase: phase, Findings: doc("review.json", document), Report: doc("report.json", report)})
	if err != nil {
		t.Fatal(err)
	}
	return code, errOut.String()
}

// refusesTheLowerBranch fails unless the open pass of phase holds landing as its
// review's rules base, refuses lower.go, which the branch below wrote, as a
// dismissal's evidence, and records landing, all from a document that names no
// rules base.
func refusesTheLowerBranch(t *testing.T, work, phase, landing, lower string) {
	t.Helper()
	if got := openReview(t, work, phase)["rules_base"]; got != landing {
		t.Errorf("the pass's review holds the rules base %v, want %s", got, landing)
	}
	document := fmt.Sprintf(`{"origin_base": %q, "findings": [{"fingerprint": "fp-1", "severity": "AMBER",
		"category": "correctness", "path": "lower.go", "start_line": 1}]}`, lower)
	report := func(gain string) string {
		return `{"entries": [{"fingerprint": "fp-1", "decision": "dismiss", "outcome": "dismissed",
			"evidence": ["lower.go:1"], "reason": "line 1 stops it", "harm": "none"` + gain + `}]}`
	}
	code, stderr := triageRecord(t, work, phase, document,
		report(`, "no_gain": true, "no_gain_because": "only a maintainer edits it, and they already run code", "gap_because": "closing it takes a guard nobody needs"`))
	if code == 0 || !strings.Contains(stderr, "fp-1: dismissed as no gain on evidence the change itself wrote: lower.go") {
		t.Errorf("the lower branch's file as evidence exited %d:\n%s", code, stderr)
	}
	// A dismissal that the code is right may rest on what the change wrote.
	if code, stderr := triageRecord(t, work, phase, document, report("")); code != 0 {
		t.Fatalf("the pass was not recorded: %d\n%s", code, stderr)
	}
	if got := storedLedger(t, work, phase)["rules_base"]; got != landing {
		t.Errorf("the phase holds the rules base %v, want %s", got, landing)
	}
}

// commitTo commits body as the file name and returns the commit.
func commitTo(t *testing.T, work, name, body string) string {
	t.Helper()
	writeTestFile(t, work, name, body)
	loopGit(t, work, "add", "-A")
	loopGit(t, work, "-c", "user.email=t@t", "-c", "user.name=t", "commit", "--quiet", "-m", name)
	return loopGit(t, work, "rev-parse", "HEAD")
}

// The first pass is given both bases, recording it keeps them in the ledger, and
// a later pass takes them from there and refuses to be told again.
func TestLoopRunKeepsTheRulesBaseOfItsFirstPass(t *testing.T) {
	t.Parallel()
	work, landing, lower := stackedLoopRepo(t)
	first := loopGit(t, work, "rev-parse", "HEAD")
	stacked := loopRunArgs{json: true, base: "lower", baseNamed: true, rulesBase: "main", rulesBaseNamed: true}

	// A run that reaches no verdict leaves the pass open, and its rerun takes
	// the flags again.
	engine := &cannedEngine{review: reviewFor(false)}
	if _, _, err := loopRunIn(t, work, stacked, clientSeam{}, engine.run); err == nil {
		t.Fatal("a review with no verdict succeeded")
	}
	engine.review = reviewFor(true)
	engine.review.OriginBase, engine.review.RulesBase = lower, landing
	stdout, stderr, err := loopRunIn(t, work, stacked, clientSeam{}, engine.run)
	if err != nil {
		t.Fatalf("the first pass failed: %v\n%s", err, stderr)
	}
	for _, got := range engine.calls {
		if got.Base != lower || got.OriginBase != lower || got.RulesBase != landing || got.Head != first {
			t.Errorf("the first pass read base %s origin %s rules %s, want %s, %s and %s",
				got.Base, got.OriginBase, got.RulesBase, lower, lower, landing)
		}
	}
	var printed map[string]any
	if err := json.Unmarshal([]byte(stdout), &printed); err != nil || printed["rules_base"] != landing {
		t.Fatalf("the review document's rules_base is %v, want %s (%v)", printed["rules_base"], landing, err)
	}
	fix := commitTo(t, work, "c.go", "package a\n\nfunc four() {}\n")
	recordTriage(t, work, stdout, fix)
	if ledger := storedLedger(t, work, "local"); ledger["origin_base"] != lower || ledger["rules_base"] != landing {
		t.Fatalf("the ledger holds origin base %v and rules base %v", ledger["origin_base"], ledger["rules_base"])
	}

	later := &cannedEngine{review: reviewFor(true)}
	for name, a := range map[string]loopRunArgs{
		"--base":             {base: "lower", baseNamed: true},
		"--rules-base":       {rulesBase: "main", rulesBaseNamed: true},
		"an empty --base":    {baseNamed: true},
		"empty --rules-base": {rulesBaseNamed: true},
	} {
		_, _, err := loopRunIn(t, work, a, clientSeam{}, later.run)
		flag := "--base"
		if a.rulesBaseNamed {
			flag = "--rules-base"
		}
		var usage *flagUsageError
		if !errors.As(err, &usage) || !strings.HasSuffix(err.Error(), "run a later pass without "+flag) {
			t.Errorf("a later pass given %s: %v, want a usage error", name, err)
		}
	}
	if open := storedLedger(t, work, "local")["open"]; open != nil || len(later.calls) != 0 {
		t.Errorf("a refused run opened %v and ran %d reviews", open, len(later.calls))
	}
	if _, stderr, err := loopRunIn(t, work, loopRunArgs{}, clientSeam{}, later.run); err != nil {
		t.Fatalf("the later pass failed: %v\n%s", err, stderr)
	}
	got := later.calls[0]
	if got.Base != first || got.Head != fix || got.OriginBase != lower || got.RulesBase != landing {
		t.Errorf("the later pass read %s..%s, origin %s, rules %s; want %s..%s, %s and %s",
			got.Base, got.Head, got.OriginBase, got.RulesBase, first, fix, lower, landing)
	}
}

// A ledger that holds neither base takes both flags on a later pass: the range
// stays the ledger's, and origin is judged against the branch --base names.
func TestLoopRunTakesTheBasesOnALaterPassWhoseLedgerHoldsNone(t *testing.T) {
	t.Parallel()
	work, landing, lower := stackedLoopRepo(t)
	first := loopGit(t, work, "rev-parse", "HEAD")
	engine := &cannedEngine{review: reviewFor(true)}
	if _, stderr, err := loopRunIn(t, work, loopRunArgs{}, clientSeam{}, engine.run); err != nil {
		t.Fatalf("the first pass failed: %v\n%s", err, stderr)
	}
	if got := engine.calls[0]; got.Base != landing || got.RulesBase != "" {
		t.Errorf("a pass given no bases read base %s rules %q", got.Base, got.RulesBase)
	}
	fix := commitTo(t, work, "c.go", "package a\n\nfunc four() {}\n")
	recordLocalPass(t, work, []string{fix}, "")

	a := loopRunArgs{base: "lower", baseNamed: true, rulesBase: "main", rulesBaseNamed: true}
	if _, stderr, err := loopRunIn(t, work, a, clientSeam{}, engine.run); err != nil {
		t.Fatalf("the later pass failed: %v\n%s", err, stderr)
	}
	if got := engine.calls[1]; got.Base != first || got.OriginBase != lower || got.RulesBase != landing {
		t.Errorf("the later pass read base %s origin %s rules %s, want %s, %s and %s",
			got.Base, got.OriginBase, got.RulesBase, first, lower, landing)
	}
}

// A ledger whose origin base came with no rules base gives a later pass none.
func TestLoopRunGivesALaterPassNoRulesBaseWhenTheLedgerHoldsNone(t *testing.T) {
	t.Parallel()
	work, landing, _ := stackedLoopRepo(t)
	engine := &cannedEngine{review: reviewFor(true)}
	if _, stderr, err := loopRunIn(t, work, loopRunArgs{}, clientSeam{}, engine.run); err != nil {
		t.Fatalf("the first pass failed: %v\n%s", err, stderr)
	}
	recordLocalPass(t, work, []string{commitTo(t, work, "c.go", "package a\n")}, landing)
	if _, stderr, err := loopRunIn(t, work, loopRunArgs{}, clientSeam{}, engine.run); err != nil {
		t.Fatalf("the later pass failed: %v\n%s", err, stderr)
	}
	if got := engine.calls[1]; got.RulesBase != "" || got.OriginBase != landing {
		t.Errorf("the later pass read rules %q and origin %s, want none and %s", got.RulesBase, got.OriginBase, landing)
	}
}

// The document a pass is recorded from may be built by hand and leave the rules
// base out. The one the review was run with still holds.
func TestAStackedPassKeepsTheRulesBaseItsDocumentLeavesOut(t *testing.T) {
	t.Run("local", func(t *testing.T) {
		work, landing, lower := stackedLoopRepo(t)
		engine := &cannedEngine{review: reviewFor(true)}
		a := loopRunArgs{base: "lower", baseNamed: true, rulesBase: "main", rulesBaseNamed: true}
		if _, stderr, err := loopRunIn(t, work, a, clientSeam{}, engine.run); err != nil {
			t.Fatalf("the review failed: %v\n%s", err, stderr)
		}
		refusesTheLowerBranch(t, work, "local", landing, lower)
	})
	t.Run("pull request", func(t *testing.T) {
		s := stackedPRCheckout(t)
		rest := s.upper()
		rest["/repos/acme/widgets/pulls/7/reviews"] = `{"id": 1, "html_url": "https://github.test/r/1", "state": "COMMENTED"}`
		engine := &cannedEngine{review: reviewFor(true)}
		if _, stderr, err := loopRunIn(t, s.work.dir, loopRunArgs{pr: 7}, s.seam(rest, reviewsOf()), engine.run); err != nil {
			t.Fatalf("the review failed: %v\n%s", err, stderr)
		}
		refusesTheLowerBranch(t, s.work.dir, "pr", s.landing, s.lower)
	})
}

// stackedPRCheckout is newStackedPR with its checkout on the pull request's
// branch, at its head.
func stackedPRCheckout(t *testing.T) *stackedPR {
	t.Helper()
	s := newStackedPR(t)
	loopGit(t, s.work.dir, "fetch", "--quiet", "origin", "refs/pull/7/head")
	loopGit(t, s.work.dir, "checkout", "--quiet", "-b", "upper", s.head)
	return s
}

// A head that already carries a completed review runs no panel, and its pass
// holds the stack's rules base all the same.
func TestAnAlreadyReviewedStackedPassKeepsTheRulesBaseItsDocumentLeavesOut(t *testing.T) {
	s := stackedPRCheckout(t)
	engine := &cannedEngine{review: reviewFor(true)}
	if _, stderr, err := loopRunIn(t, s.work.dir, loopRunArgs{pr: 7}, s.seam(s.upper(), reviewedBy(s.head, true)), engine.run); err != nil {
		t.Fatalf("the review failed: %v\n%s", err, stderr)
	}
	if reviewed := openReview(t, s.work.dir, "pr"); len(engine.calls) != 0 || reviewed["already_reviewed"] != true {
		t.Fatalf("the head was reviewed again: %d reviews, %v", len(engine.calls), reviewed)
	}
	refusesTheLowerBranch(t, s.work.dir, "pr", s.landing, s.lower)
}

// A review of a change that is not stacked records no rules base.
func TestAPassThatIsNotStackedHoldsNoRulesBase(t *testing.T) {
	t.Parallel()
	work, landing, _ := stackedLoopRepo(t)
	engine := &cannedEngine{review: reviewFor(true)}
	if _, stderr, err := loopRunIn(t, work, loopRunArgs{}, clientSeam{}, engine.run); err != nil {
		t.Fatalf("the review failed: %v\n%s", err, stderr)
	}
	if got, ok := openReview(t, work, "local")["rules_base"]; ok {
		t.Errorf("the pass's review holds the rules base %v", got)
	}
	if code, stderr := triageRecord(t, work, "local", fmt.Sprintf(`{"origin_base": %q, "findings": []}`, landing), `{"entries": []}`); code != 0 {
		t.Fatalf("the pass was not recorded: %d\n%s", code, stderr)
	}
	if got, ok := storedLedger(t, work, "local")["rules_base"]; ok {
		t.Errorf("the phase holds the rules base %v", got)
	}
}

// Each flag is held to its own recorded base, so a rules base the first pass was
// not given can be named on a later one, whose origin base stays the ledger's.
func TestLoopRunTakesARulesBaseOnALaterPassWhoseLedgerHoldsOnlyAnOriginBase(t *testing.T) {
	t.Parallel()
	work, landing, lower := stackedLoopRepo(t)
	engine := &cannedEngine{review: reviewFor(true)}
	if _, stderr, err := loopRunIn(t, work, loopRunArgs{base: "lower", baseNamed: true}, clientSeam{}, engine.run); err != nil {
		t.Fatalf("the first pass failed: %v\n%s", err, stderr)
	}
	recordLocalPass(t, work, []string{commitTo(t, work, "c.go", "package a\n")}, lower)

	both := loopRunArgs{base: "lower", baseNamed: true, rulesBase: "main", rulesBaseNamed: true}
	_, _, err := loopRunIn(t, work, both, clientSeam{}, engine.run)
	var usage *flagUsageError
	if !errors.As(err, &usage) || !strings.HasSuffix(err.Error(), "run a later pass without --base") {
		t.Errorf("a later pass given both flags: %v, want a usage error naming --base alone", err)
	}
	if open := storedLedger(t, work, "local")["open"]; open != nil || len(engine.calls) != 1 {
		t.Errorf("a refused run opened %v and left %d reviews", open, len(engine.calls))
	}

	if _, stderr, err := loopRunIn(t, work, loopRunArgs{rulesBase: "main", rulesBaseNamed: true}, clientSeam{}, engine.run); err != nil {
		t.Fatalf("the later pass failed: %v\n%s", err, stderr)
	}
	if got := engine.calls[1]; got.RulesBase != landing || got.OriginBase != lower {
		t.Errorf("the later pass read rules %q and origin %s, want %s and %s", got.RulesBase, got.OriginBase, landing, lower)
	}
}
