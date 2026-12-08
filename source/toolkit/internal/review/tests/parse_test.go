package tests

import (
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/review"
)

// complete is a manifest that parses, used as the base every failure case
// perturbs one field of.
const complete = `
version: 1
reviewers:
  correctness: {provider: claudecode, model: sonnet, prompt: builtin:correctness}
  security:    {provider: claudecode, model: opus,   prompt: builtin:security}
  performance: {provider: claudecode, model: sonnet, prompt: ./prompts/perf.md}
judge:     {provider: claudecode, model: opus,   prompt: builtin:judge}
validator: {provider: claudecode, model: sonnet, prompt: builtin:validator}
panels:
  quick:    {reviewers: [correctness]}
  standard: {reviewers: [correctness, security]}
  deep:     {reviewers: [correctness, security, performance], quorum: 2}
defaults:
  worktree: quick
  pr:       standard
escalate:
  - to: deep
    all:
      - touches: {matches: ["**/auth/**", "**/migrations/**"]}
  - to: deep
    any:
      - signals: {in: [concurrency, crypto, fix-revert]}
  - to: standard
    all:
      - changed_files: {gte: 20}
`

func parse(t *testing.T, src string) (*review.Manifest, error) {
	t.Helper()
	return review.ParseBytes("manifest.yaml", []byte(src))
}

func mustParse(t *testing.T, src string) *review.Manifest {
	t.Helper()
	m, err := parse(t, src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return m
}

func TestACompleteManifestParses(t *testing.T) {
	m := mustParse(t, complete)

	if len(m.Reviewers) != 3 {
		t.Errorf("reviewers = %d, want 3", len(m.Reviewers))
	}
	if m.Panels["deep"].EffectiveQuorum() != 2 {
		t.Errorf("deep quorum = %d, want 2", m.Panels["deep"].EffectiveQuorum())
	}
	// A panel that names no quorum runs one instance of each reviewer, and
	// says so through the accessor rather than leaving every caller to treat
	// zero as one.
	if m.Panels["quick"].EffectiveQuorum() != 1 {
		t.Errorf("quick quorum = %d, want 1", m.Panels["quick"].EffectiveQuorum())
	}
	if got := m.Defaults.Default(review.ContextPR); got != "standard" {
		t.Errorf("pr default = %q, want standard", got)
	}
	if len(m.Escalate) != 3 {
		t.Fatalf("escalate = %d rules, want 3", len(m.Escalate))
	}
}

// A rule's combinator is read off the field that carried it, so no caller has
// to know which of the two it was written under.
func TestARuleReportsItsOwnCombinator(t *testing.T) {
	m := mustParse(t, complete)

	if conds, all := m.Escalate[0].Conditions(); !all || len(conds) != 1 {
		t.Errorf("escalate[0] = (%d conds, all=%v), want (1, true)", len(conds), all)
	}
	if conds, all := m.Escalate[1].Conditions(); all || len(conds) != 1 {
		t.Errorf("escalate[1] = (%d conds, all=%v), want (1, false)", len(conds), all)
	}
}

func TestConditionOperandsDecode(t *testing.T) {
	m := mustParse(t, complete)

	globs := m.Escalate[0].All[0]
	if globs.Key != review.KeyTouches || globs.Operator != review.OpMatches {
		t.Errorf("condition = %s: {%s}, want touches: {matches}", globs.Key, globs.Operator)
	}
	if len(globs.Globs) != 2 || globs.Globs[0] != "**/auth/**" {
		t.Errorf("globs = %q", globs.Globs)
	}

	signals := m.Escalate[1].Any[0]
	if len(signals.Signals) != 3 || signals.Signals[2] != review.SignalFixRevert {
		t.Errorf("signals = %v", signals.Signals)
	}

	count := m.Escalate[2].All[0]
	if count.Key != review.KeyChangedFiles || count.Operator != review.OpGTE || count.Number != 20 {
		t.Errorf("count = %s: {%s: %d}", count.Key, count.Operator, count.Number)
	}
}

// A condition renders back the way it was written, so --explain can name the
// rule that fired without the caller reconstructing it from three fields.
func TestAConditionRendersBackAsWritten(t *testing.T) {
	m := mustParse(t, complete)

	for _, want := range []struct{ got, expect string }{
		{m.Escalate[0].All[0].String(), "touches: {matches: [**/auth/**, **/migrations/**]}"},
		{m.Escalate[1].Any[0].String(), "signals: {in: [concurrency, crypto, fix-revert]}"},
		{m.Escalate[2].All[0].String(), "changed_files: {gte: 20}"},
	} {
		if want.got != want.expect {
			t.Errorf("String() = %q, want %q", want.got, want.expect)
		}
	}
}

// Strict decoding: a key this build does not know is a refusal, not an
// ignored field. A typo silently dropped is a reviewer that never runs on a
// repo that believes it declared one.
func TestAnUnknownKeyIsRefused(t *testing.T) {
	src := strings.Replace(complete, "  quick:    {reviewers: [correctness]}",
		"  quick:    {reviewers: [correctness], quorom: 2}", 1)

	err := expectFailure(t, src)
	if !review.IsKind(err, review.ErrUnknownField) {
		t.Errorf("kind = %v, want unknown_field", err)
	}
}

func TestAnUnreadableVersionIsRefused(t *testing.T) {
	err := expectFailure(t, strings.Replace(complete, "version: 1", "version: 2", 1))
	if !review.IsKind(err, review.ErrUnknownVersion) {
		t.Errorf("kind = %v, want unknown_version", err)
	}
}

// Every name a manifest uses has to be a name it declares, and the refusal
// lists what was declared so the fix does not need the file reopened.
func TestNamesMustResolve(t *testing.T) {
	cases := []struct {
		name     string
		src      string
		mentions []string
	}{
		{
			"panel names an undeclared reviewer",
			strings.Replace(complete, "  quick:    {reviewers: [correctness]}", "  quick:    {reviewers: [corectness]}", 1),
			[]string{"corectness", "correctness, performance, security"},
		},
		{
			"default names an undeclared panel",
			strings.Replace(complete, "  pr:       standard", "  pr:       thorough", 1),
			[]string{"thorough", "deep, quick, standard"},
		},
		{
			"escalation raises to an undeclared panel",
			strings.Replace(complete, "  - to: deep\n    any:", "  - to: deepest\n    any:", 1),
			[]string{"deepest", "deep, quick, standard"},
		},
		{
			"panel falls back to an undeclared panel",
			strings.Replace(complete, "  quick:    {reviewers: [correctness]}", "  quick:    {reviewers: [correctness], fallback: nonexistent}", 1),
			[]string{"nonexistent", "deep, quick, standard"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := expectFailure(t, tc.src)
			if !review.IsKind(err, review.ErrUnknownName) {
				t.Fatalf("kind = %v, want unknown_name", err)
			}
			for _, want := range tc.mentions {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want it to mention %q", err, want)
				}
			}
		})
	}
}

// A panel naming itself as its own fallback would retry forever without
// ever reaching a different provider, so it is refused.
func TestAPanelCannotFallBackToItself(t *testing.T) {
	src := strings.Replace(complete, "  quick:    {reviewers: [correctness]}", "  quick:    {reviewers: [correctness], fallback: quick}", 1)
	err := expectFailure(t, src)
	if !review.IsKind(err, review.ErrInvalidPanel) {
		t.Fatalf("kind = %v, want invalid_panel", err)
	}
}

// A fallback cheaper than the panel declaring it would silently give up
// whatever escalation raised to that panel, so it is refused.
func TestAPanelCannotFallBackToACheaperPanel(t *testing.T) {
	src := strings.Replace(complete,
		"  deep:     {reviewers: [correctness, security, performance], quorum: 2}",
		"  deep:     {reviewers: [correctness, security, performance], quorum: 2, fallback: quick}", 1)
	err := expectFailure(t, src)
	if !review.IsKind(err, review.ErrInvalidPanel) {
		t.Fatalf("kind = %v, want invalid_panel", err)
	}
	if !strings.Contains(err.Error(), "quick") || !strings.Contains(err.Error(), "costs less") {
		t.Errorf("error = %q, want it to name the cheaper panel", err)
	}
}

// A fallback sharing a provider with the panel declaring it would recur into
// the identical block the moment it actually mattered, so it is refused —
// even one that is otherwise a perfectly legal, deeper panel.
func TestAPanelCannotFallBackToAPanelOnTheSameProvider(t *testing.T) {
	src := strings.Replace(complete,
		"  standard: {reviewers: [correctness, security]}",
		"  standard: {reviewers: [correctness, security], fallback: deep}", 1)
	err := expectFailure(t, src)
	if !review.IsKind(err, review.ErrInvalidPanel) {
		t.Fatalf("kind = %v, want invalid_panel", err)
	}
	if !strings.Contains(err.Error(), "claudecode") {
		t.Errorf("error = %q, want it to name the shared provider", err)
	}
}

// A manifest with a panel on each provider, for exercising a fallback that
// legitimately differs.
const twoProviderManifest = `version: 1
reviewers:
  correctness:       {provider: claudecode, model: sonnet, prompt: builtin:correctness}
  correctness-codex:  {provider: codex,      model: gpt-6.2-sol, prompt: builtin:correctness}
judge:     {provider: claudecode, model: opus,   prompt: builtin:judge}
validator: {provider: claudecode, model: sonnet, prompt: builtin:validator}
panels:
  quick:
    reviewers: [correctness]
    fallback: quick-codex
  quick-codex:
    reviewers: [correctness-codex]
    judge:     {provider: codex, model: gpt-6.2-astra, prompt: builtin:judge}
    validator: {provider: codex, model: gpt-6.2-sol, prompt: builtin:validator}
defaults:
  worktree: quick
  pr:       quick
`

// Equal cost is the floor a fallback must clear, not a ceiling: a panel may
// fall back to one at least as deep as itself, as long as it is on a
// different provider.
func TestAPanelMayFallBackToAnEquallyOrMoreExpensivePanelOnAnotherProvider(t *testing.T) {
	if _, err := review.ParseBytes("manifest.yaml", []byte(twoProviderManifest)); err != nil {
		t.Fatalf("a same-cost fallback on a different provider was refused: %v", err)
	}
}

// A solo name the panel does not list is a reviewer its author believes runs
// once and that does not run at all, so it is refused, and the refusal lists
// what the panel does list.
func TestASoloNameMustBeAReviewerOfThePanel(t *testing.T) {
	for _, tc := range []struct{ name, solo string }{
		{"declared but not in the panel", "security"},
		{"not declared at all", "secrity"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := strings.Replace(complete,
				"  quick:    {reviewers: [correctness]}",
				"  quick:    {reviewers: [correctness], solo: ["+tc.solo+"]}", 1)
			err := expectFailure(t, src)
			if !review.IsKind(err, review.ErrUnknownName) {
				t.Fatalf("kind = %v, want unknown_name", err)
			}
			for _, want := range []string{tc.solo, "panels.quick.solo[0]", "listed: correctness"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want it to mention %q", err, want)
				}
			}
		})
	}
}

// A solo reviewer runs once whatever the quorum, so a panel's cost counts it
// once.
func TestASoloReviewerCountsOnceTowardCost(t *testing.T) {
	m := mustParse(t, strings.Replace(complete,
		"  deep:     {reviewers: [correctness, security, performance], quorum: 2}",
		"  deep:     {reviewers: [correctness, security, performance], quorum: 2, solo: [performance]}", 1))
	if got := m.Panels["deep"].Cost(); got != 5 {
		t.Errorf("cost = %d, want 2 reviewers × quorum 2 + 1 solo = 5", got)
	}
	if got := m.Panels["deep"].Instances("performance"); got != 1 {
		t.Errorf("performance instances = %d, want 1", got)
	}
	if got := m.Panels["deep"].Instances("security"); got != 2 {
		t.Errorf("security instances = %d, want the quorum, 2", got)
	}
}

// The fallback check compares what the two panels actually spend. A twin
// that runs one of its reviewers solo spends less than reviewers × quorum
// says, and is refused when that leaves it cheaper than the panel it
// replaces.
func TestAFallbackThatRunsAReviewerSoloIsCostedByWhatItRuns(t *testing.T) {
	const twins = `version: 1
reviewers:
  correctness:       {provider: claudecode, prompt: builtin:correctness}
  attacker:          {provider: claudecode, prompt: builtin:attacker}
  correctness-codex: {provider: codex,      prompt: builtin:correctness}
  attacker-codex:    {provider: codex,      prompt: builtin:attacker}
judge:     {provider: claudecode, prompt: builtin:judge}
validator: {provider: claudecode, prompt: builtin:validator}
panels:
  focused:
    reviewers: [correctness, attacker]
    quorum: 2
    solo: [attacker]
    fallback: focused-codex
  focused-codex:
    reviewers: [correctness-codex, attacker-codex]
    quorum: 2
    solo: [attacker-codex]
    judge:     {provider: codex, prompt: builtin:judge}
    validator: {provider: codex, prompt: builtin:validator}
    fallback: focused
defaults: {worktree: focused, pr: focused}
`
	if _, err := review.ParseBytes("manifest.yaml", []byte(twins)); err != nil {
		t.Fatalf("twins with the same solo reviewer were refused: %v", err)
	}

	cheaper := strings.Replace(twins,
		"    solo: [attacker-codex]",
		"    solo: [correctness-codex, attacker-codex]", 1)
	err := expectFailure(t, cheaper)
	if !review.IsKind(err, review.ErrInvalidPanel) {
		t.Fatalf("kind = %v, want invalid_panel", err)
	}
	if !strings.Contains(err.Error(), "(2 run(s) vs 3)") {
		t.Errorf("error = %q, want it to compare 2 runs against 3", err)
	}
}

// A review that cannot complete is refused when the manifest is read, rather
// than after a panel has been spent.
func TestAManifestThatCannotRunIsRefused(t *testing.T) {
	cases := []struct{ name, src, mentions string }{
		{"no validator", removeLine(complete, "validator:"), "does not set validate: false"},
		{"no reviewers", removeBlock(complete, "reviewers:", "judge:"), "at least one reviewer"},
		{"panel staffs nobody", strings.Replace(complete, "  quick:    {reviewers: [correctness]}", "  quick:    {reviewers: []}", 1), "cannot staff itself"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := expectFailure(t, tc.src)
			if !review.IsKind(err, review.ErrMissingRequired) {
				t.Fatalf("kind = %v, want missing_required", err)
			}
			if !strings.Contains(err.Error(), tc.mentions) {
				t.Errorf("error = %q, want it to mention %q", err, tc.mentions)
			}
		})
	}
}

func expectFailure(t *testing.T, src string) error {
	t.Helper()
	m, err := review.ParseBytes("manifest.yaml", []byte(src))
	if err == nil {
		t.Fatalf("parsed %#v, want a refusal", m)
	}
	return err
}

// removeLine drops the one line beginning with prefix.
func removeLine(src, prefix string) string {
	var out []string
	for _, line := range strings.Split(src, "\n") {
		if !strings.HasPrefix(line, prefix) {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

// removeBlock drops everything from the line starting with from up to the
// line starting with to.
func removeBlock(src, from, to string) string {
	var out []string
	dropping := false
	for _, line := range strings.Split(src, "\n") {
		switch {
		case strings.HasPrefix(line, from):
			dropping = true
		case strings.HasPrefix(line, to):
			dropping = false
		}
		if !dropping {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

// RED and AMBER are both defects and differ in the strength of the claim
// rather than in what they oblige, so the floor sits at AMBER unless a repo
// says otherwise.
func TestAManifestNamingNoApprovalFloorObligesAnAnswerFromAmber(t *testing.T) {
	m := mustParse(t, complete)
	if got := m.Approval.EffectiveFloor(); got != review.SeverityAmber {
		t.Errorf("the default approval floor is %q, want AMBER", got)
	}
}

// A repo that wants only RED to oblige a fix says so, and is read as saying
// it.
func TestARepoCanRaiseItsApprovalFloor(t *testing.T) {
	m := mustParse(t, complete+"\napproval:\n  floor: RED\n")
	if got := m.Approval.EffectiveFloor(); got != review.SeverityRed {
		t.Errorf("the approval floor is %q, want the RED the manifest names", got)
	}
}

// A word off the ladder ranks below every severity, so an unchecked one would
// oblige nothing and grant approval over every finding on the pull request —
// silently, in the repo that took the trouble to set it.
func TestAnApprovalFloorThatIsNotASeverityIsRefused(t *testing.T) {
	_, err := parse(t, complete+"\napproval:\n  floor: CRITICAL\n")
	if err == nil {
		t.Fatal("a floor that names no severity was accepted")
	}
	for _, want := range []string{"approval.floor", "CRITICAL", "RED", "AMBER", "GREEN"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not carry %q: %v", want, err)
		}
	}
}

// A manifest may name no judge: each panel's reviewers' findings are then the
// review, so nothing resolves for EffectiveJudge and nothing is refused.
func TestAManifestWithNoJudgeParses(t *testing.T) {
	m := mustParse(t, removeLine(complete, "judge:"))
	for name := range m.Panels {
		if j := m.EffectiveJudge(name); j != nil {
			t.Errorf("panel %s resolves judge %+v, want none", name, *j)
		}
	}
}

// A panel's own judge still overrides on a manifest that names none, and a
// panel beside it that declares none stays judge-less.
func TestAPanelJudgeOverridesOnAManifestWithNoJudge(t *testing.T) {
	src := strings.Replace(removeLine(complete, "judge:"),
		"  standard: {reviewers: [correctness, security]}",
		"  standard: {reviewers: [correctness, security], judge: {provider: claudecode, prompt: builtin:judge}}", 1)
	m := mustParse(t, src)
	if j := m.EffectiveJudge("standard"); j == nil || j.Prompt.Name != "judge" {
		t.Errorf("standard resolves judge %+v, want its own", j)
	}
	if j := m.EffectiveJudge("quick"); j != nil {
		t.Errorf("quick resolves judge %+v, want none", *j)
	}
}

// A panel that sets validate: false needs no validator, even where the
// context posts: its reviewers' findings are the review, unchecked.
func TestAPanelThatOptsOutOfValidationNeedsNoValidator(t *testing.T) {
	src := strings.NewReplacer(
		"{reviewers: [correctness]}", "{reviewers: [correctness], validate: false}",
		"{reviewers: [correctness, security]}", "{reviewers: [correctness, security], validate: false}",
		"quorum: 2}", "quorum: 2, validate: false}",
	).Replace(removeLine(removeLine(complete, "validator:"), "judge:"))
	m := mustParse(t, src)
	if m.Validator != nil || m.Judge != nil {
		t.Fatalf("the manifest resolved a judge or validator it does not declare")
	}
}

// A panel that leaves validate unset still needs a validator when a context
// posts, whether or not it has a judge.
func TestAnUnsetValidateInAPostingContextStillNeedsAValidator(t *testing.T) {
	src := strings.Replace(removeLine(removeLine(complete, "validator:"), "judge:"),
		"{reviewers: [correctness]}", "{reviewers: [correctness], validate: false}", 1)
	err := expectFailure(t, src)
	if !review.IsKind(err, review.ErrMissingRequired) {
		t.Fatalf("kind = %v, want missing_required", err)
	}
	if !strings.Contains(err.Error(), "panels.deep.validator") {
		t.Errorf("error = %q, want it to name the first panel that validates", err)
	}
}

// validate: true asks for a validator, and one that resolves none is refused
// in every context, including on a judge-less manifest.
func TestAPanelThatAsksForValidationWithNoValidatorIsRefused(t *testing.T) {
	src := strings.NewReplacer(
		"{reviewers: [correctness]}", "{reviewers: [correctness], validate: true}",
		"{reviewers: [correctness, security]}", "{reviewers: [correctness, security], validate: false}",
		"quorum: 2}", "quorum: 2, validate: false}",
	).Replace(removeLine(removeLine(complete, "validator:"), "judge:"))
	err := expectFailure(t, src)
	if !review.IsKind(err, review.ErrMissingRequired) {
		t.Fatalf("kind = %v, want missing_required", err)
	}
	if !strings.Contains(err.Error(), "panels.quick.validate") {
		t.Errorf("error = %q, want it to name panels.quick.validate", err)
	}
}

// Two judge-less panels on disjoint providers may fall back to each other:
// with no judge or validator, a panel's providers are its reviewers'.
func TestJudgeLessPanelsOnDisjointProvidersMayFallBackToEachOther(t *testing.T) {
	const src = `
version: 1
reviewers:
  unified:       {provider: claudecode, model: opus, prompt: builtin:unified}
  unified-codex: {provider: codex, prompt: builtin:unified}
panels:
  solo:       {reviewers: [unified], validate: false, fallback: solo-codex}
  solo-codex: {reviewers: [unified-codex], validate: false, fallback: solo}
defaults: {worktree: solo, pr: solo}
`
	m := mustParse(t, src)
	if got := m.Providers("solo"); len(got) != 1 || !got["claudecode"] {
		t.Errorf("solo runs on %v, want claudecode alone", got)
	}
	if got := m.Providers("solo-codex"); len(got) != 1 || !got["codex"] {
		t.Errorf("solo-codex runs on %v, want codex alone", got)
	}
}
