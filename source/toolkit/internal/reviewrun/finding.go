package reviewrun

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"

	"github.com/pedromvgomes/agentic-toolkit/internal/review"
)

// Severity is how much a finding matters.
//
// An alias rather than a type of its own: the ladder is declared in
// internal/review, where the manifest that names the approval floor can be
// validated against it, and a finding's severity and a manifest's floor are
// rungs of one ladder rather than two vocabularies that happen to agree.
type Severity = review.Severity

const (
	// SeverityRed means a defect serious enough that merging with it is the
	// wrong call.
	SeverityRed = review.SeverityRed
	// SeverityAmber means a defect that is real and smaller, and is the
	// default approval floor.
	SeverityAmber = review.SeverityAmber
	// SeverityGreen is a remark rather than a defect.
	SeverityGreen = review.SeverityGreen
)

// Severities are the severities a finding can carry, ordered most serious
// first, which is the order a triage table lists them in.
var Severities = review.Severities

// Origin says whether the change under review made a finding's defect, or
// only sits beside one that was already there.
//
// Judged against the origin base, the base of the whole change. Introduced is
// the reading every doubt resolves to: a mislabel can then only make the fixer
// fix something it could have deferred, never let a defect the change made be
// deferred as one it found. See ADR 0046.
type Origin string

const (
	// OriginIntroduced means the defect, or the path that reaches it, does
	// not exist at the origin base.
	OriginIntroduced Origin = "introduced"
	// OriginPreexisting means the same input already failed the same way at
	// the origin base.
	OriginPreexisting Origin = "preexisting"
)

// Valid reports whether o is one of the two origins.
func (o Origin) Valid() bool { return o == OriginIntroduced || o == OriginPreexisting }

// mergeOrigin is the origin of one claim two findings make: introduced if
// either is, so a merge never turns a defect the change made into one it
// found.
func mergeOrigin(a, b Origin) Origin {
	if a == OriginPreexisting && b == OriginPreexisting {
		return OriginPreexisting
	}
	return OriginIntroduced
}

// Finding is one issue a reviewer reports.
//
// Line is a range because a defect is often a hunk rather than a statement,
// and it is optional because a claim about a subsystem has no line to attach
// to — that finding goes in the review body rather than inline.
type Finding struct {
	// ID is what the judge answers with. Assigned by agtk, meaningless
	// outside one run, and never persisted: identity across runs is the
	// fingerprint. See ADR 0008.
	ID string `json:"id"`
	// Reviewer is the manifest name of the runner that produced it.
	Reviewer string `json:"reviewer"`
	// Path is the file, relative to the repo root.
	Path string `json:"path"`
	// StartLine and EndLine bound the region, or are nil for a finding with
	// no line.
	StartLine *int `json:"start_line"`
	EndLine   *int `json:"end_line"`
	// Category is the kind of problem, e.g. "correctness" or
	// "security:prompt-injection".
	Category string `json:"category"`
	// Severity is the reviewer's own reading, which the judge may change.
	Severity Severity `json:"severity"`
	// FiledSeverity is the severity an unverified finding was filed at,
	// before agtk lowered it one step, and is empty on every other finding. A
	// reader weighing an unverified finding needs both: the one it counts at
	// and the one its reviewer claimed.
	FiledSeverity Severity `json:"filed_severity,omitempty"`
	// Confidence is how sure the reviewer is.
	Confidence string `json:"confidence"`
	// Origin is whether the change introduced the defect or it was already
	// reachable at the origin base. Outside identity, like the prose: two
	// runs can read one defect's origin differently, and it is still one
	// defect.
	Origin Origin `json:"origin"`
	// Issue is the claim, in prose.
	Issue string `json:"issue"`
	// FailureScenario is the inputs or state that lead the change to a wrong
	// result or a crash. It is what a validator has to show cannot occur to
	// reject the finding, and what an author's reply has to answer. Prose, so
	// it is outside identity: two runs describing one defect word it
	// differently, and hashing it would orphan every thread already posted.
	FailureScenario string `json:"failure_scenario"`
	// Evidence is the quoted code. It is what identity is computed from, so
	// it is carried forward byte for byte and never re-emitted by a later
	// run.
	Evidence string `json:"evidence"`
	// Suggestion is what to do about it, and may be empty.
	Suggestion string `json:"suggestion"`

	// Corroboration is how many distinct reviewer instances reached this
	// finding independently.
	Corroboration int `json:"corroboration"`
	// Verdict is what a validator made of it, and is empty when none ran.
	Verdict *Verdict `json:"verdict,omitempty"`
	// NotValidated means a validator was asked about this finding and gave no
	// usable answer. The finding stands, because a run that never answered is
	// not a rejection, and says that nothing checked it. A finding on a panel
	// that does not validate, and a prompt-injection finding, are never asked
	// and never carry it.
	NotValidated bool `json:"not_validated,omitempty"`
	// Carried is set on a finding the review of the branch before its pull
	// request left open. It is read from that review's ledger, never from a
	// reviewer's answer.
	Carried *Carried `json:"-"`

	// runs are the reviewer instances that reached this finding, by their
	// index within one review. A judge's merge unions them, so a survivor's
	// Corroboration still counts distinct runs when one instance filed both
	// halves of a merge.
	runs []int
	// doubt is what a judge's merges folded into this finding while it started
	// unverified, and is zero until the first merge into such a survivor. The
	// survivor's severity and verdict are settled from it after every merge
	// rather than adjusted step by step, so the survivor a judge's merges leave
	// does not depend on the order they are listed in.
	doubt doubt
}

// doubt is the state an unverified survivor's merges are settled from.
type doubt struct {
	// held is set once the survivor's own unverified reading is recorded.
	held bool
	// at is the most serious unverified severity among the survivor and the
	// unverified findings merged into it: the floor the survivor stands at
	// while it stays unverified.
	at Severity
	// own is the survivor's own unverified verdict, restored whenever no
	// confirmation settles it.
	own Verdict
	// filed is the filed severity of the finding that set at, so the
	// survivor's severity is always its filed severity lowered one step.
	filed Severity
	// confirm is the most serious confirmed merged finding's verdict, its
	// Severity that finding's severity, or nil while none has merged.
	confirm *Verdict
}

// CategoryPromptInjection marks a finding that quotes text in the reviewed
// material addressed at the reviewer rather than at the program.
//
// It is the one category the pipeline treats structurally rather than leaving
// to a model's judgement. ADR 0006 and ADR 0007 both make it block approval
// regardless of the configured severity floor, and a defence that converts an
// injected instruction into a blocked approval is worth nothing if the stages
// between the reviewer and the report can drop it — which, absent a carve-out,
// is exactly what they are told to do: a validator asked to reject a finding
// whose failure scenario the code makes impossible, which an injected
// instruction has none of, and a judge told that dropping is the common case.
// It is never validated, never lowered as unverified and never dropped.
//
// The quote is the whole of the verification. There is no code defect to
// confirm, so the ordinary bars do not apply to it — and no failure scenario
// to state, so it is exempt from that requirement too.
const CategoryPromptInjection = "security:prompt-injection"

// Injected reports whether this finding is one the pipeline may not drop.
//
// The category is a model's text, so it is compared with surrounding
// whitespace trimmed and case ignored: a match keyed on its exact spelling lets
// `Security:Prompt-Injection` or a trailing space walk past every protection.
// It matches the category itself or the category followed by `:` and a
// qualifier, so a reviewer that writes `security:prompt-injection:suppression`
// is still covered and `security:prompt-injectionX` is not. The triage checker
// matches categories the same way.
func (f Finding) Injected() bool {
	category := strings.ToLower(strings.TrimSpace(f.Category))
	return category == CategoryPromptInjection ||
		strings.HasPrefix(category, CategoryPromptInjection+":")
}

// Verdict is one validator's answer about one finding.
type Verdict struct {
	Verdict  string   `json:"verdict"`
	Severity Severity `json:"severity"`
	Reason   string   `json:"reason"`
}

// Validator verdicts.
//
// A validator rejects only by citing the code that makes the failure scenario
// impossible. A finding it can neither confirm nor disprove is unverified,
// which keeps it one severity lower rather than dropping it: the findings
// hardest to prove are races and rare inputs, and dropping them loses exactly
// those.
const (
	VerdictUpheld     = "upheld"
	VerdictRejected   = "rejected"
	VerdictDowngraded = "downgraded"
	VerdictUnverified = "unverified"
)

// knownVerdict reports whether v is one of the validator verdicts.
func knownVerdict(v string) bool {
	switch v {
	case VerdictUpheld, VerdictRejected, VerdictDowngraded, VerdictUnverified:
		return true
	}
	return false
}

// Upheld reports whether a finding survives validation. A finding nobody
// validated survives: the absence of a validator is not a rejection.
func (f Finding) Upheld() bool {
	return f.Verdict == nil || f.Verdict.Verdict != VerdictRejected
}

// Unverified reports whether a validator could neither confirm nor disprove
// this finding. Its severity is already one step lower than the one it was
// filed at, and the judge may reword it or merge it into a finding it names,
// but never drop it, raise it or lower it again.
func (f Finding) Unverified() bool {
	return f.Verdict != nil && f.Verdict.Verdict == VerdictUnverified
}

// lowered is the severity one step below s. GREEN is the bottom of the ladder
// and stays GREEN, and a severity off the ladder is returned as it is rather
// than guessed at.
func lowered(s Severity) Severity {
	r := s.Rank()
	if r+1 >= len(Severities) {
		return s
	}
	return Severities[r+1]
}

// HasLine reports whether this finding can become an inline comment. GitHub
// requires a path and a line, so one without either belongs in the review
// body.
func (f Finding) HasLine() bool { return f.StartLine != nil }

// normaliseEvidence reduces a quote to what identity is computed from: the
// first non-empty line, trimmed, with internal whitespace collapsed.
//
// The first line rather than the whole quote, because a reviewer that quotes
// one line where another quoted three is describing the same defect, and
// identity has to survive that. Whitespace is collapsed because re-indentation
// is not a different bug.
func normaliseEvidence(evidence string) string {
	for _, line := range strings.Split(evidence, "\n") {
		if trimmed := strings.Join(strings.Fields(line), " "); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// identity is what decides that two candidate findings are the same claim:
// the file, the kind of problem, and the code quoted.
//
// Deliberately not the line, which moves on every push, and not the issue
// prose, which is generated and differs between two runs describing one bug.
type identity struct {
	path     string
	category string
	evidence string
}

func (f Finding) identity() identity {
	return identity{
		path:     f.Path,
		category: f.Category,
		evidence: normaliseEvidence(f.Evidence),
	}
}

// FingerprintVersion is the scheme's version, carried in a posted marker.
//
// Load-bearing. A change to what is hashed makes every existing marker
// mismatch, and without a version that reads as "every finding is new" rather
// than as "the scheme moved".
const FingerprintVersion = "v1"

// fingerprintWidth is how much of the digest a marker carries — the same width
// the memory store uses for blob hashes.
const fingerprintWidth = 12

// Fingerprint is what identifies this finding across runs.
func (f Finding) Fingerprint() string {
	id := f.identity()
	sum := sha256.Sum256([]byte(id.path + "\x00" + id.category + "\x00" + id.evidence))
	return hex.EncodeToString(sum[:])[:fingerprintWidth]
}

// corroborate folds every instance's findings into one set of distinct claims,
// counting how many instances reached each.
//
// Agreement between independent instances is the confidence signal a quorum
// exists to produce, so the count is over instances rather than over findings:
// one instance that reports the same defect twice has not corroborated
// anything.
func corroborate(instances [][]Finding) []Finding {
	type group struct {
		finding   Finding
		instances map[int]bool
	}
	groups := map[identity]*group{}
	var order []identity

	for i, findings := range instances {
		for _, f := range findings {
			id := f.identity()
			g, seen := groups[id]
			if !seen {
				g = &group{finding: f, instances: map[int]bool{}}
				groups[id] = g
				order = append(order, id)
			}
			g.instances[i] = true
			// The most serious reading of a claim two instances disagree
			// about is the one that survives to the judge, which is the run
			// whose job is to decide it.
			if f.Severity.Rank() < g.finding.Severity.Rank() {
				g.finding.Severity = f.Severity
			}
			g.finding.Origin = mergeOrigin(g.finding.Origin, f.Origin)
		}
	}

	out := make([]Finding, 0, len(order))
	for _, id := range order {
		g := groups[id]
		f := g.finding
		f.Corroboration = len(g.instances)
		f.runs = make([]int, 0, len(g.instances))
		for i := range g.instances {
			f.runs = append(f.runs, i)
		}
		sort.Ints(f.runs)
		out = append(out, f)
	}
	return out
}

// absorb folds a finding the judge merged into this one.
//
// The merged finding's runs count toward this one's corroboration: an attacker
// and an axis reviewer that describe one defect under different categories
// have still reached it independently, and the merge is the only place that
// is known. Counted over distinct runs where both carry them, so one instance
// that filed both halves corroborates nothing.
//
// The survivor keeps the severity the judge gave it, except where the judge
// could not have set it. A merged unverified finding lends its severity as a
// floor, because the judge may not lower it and folding it into a milder
// survivor would. Anywhere else the judge decided the survivor's severity with
// both findings in front of it, and raising it here would undo that decision.
//
// A survivor that started unverified had its severity set by nobody but the
// validator's doubt, so its merges settle it. It stands at the most serious of
// its own and its merged unverified findings' severities, and reports as filed
// the filed severity of whichever finding set that floor. The most serious
// confirmed finding merged into it confirms it only when that finding is at
// least as serious as that floor: then the defect is no longer in doubt, and
// the survivor takes that finding's severity and verdict and stops counting as
// unverified. A milder confirmation leaves it unverified with its own verdict,
// because a verdict's reason argues for its own severity and posting it beside
// a more serious one claims support the validator never gave. Both are settled
// from every merge so far rather than the latest one, so the survivor is the
// same whatever order the merges arrive in, and a verdict it carries always
// states the severity it ends at.
func (f *Finding) absorb(merged Finding) {
	f.corroborateWith(merged)
	if !f.doubt.held && f.Unverified() {
		f.doubt = doubt{held: true, at: f.Severity, own: *f.Verdict, filed: f.FiledSeverity}
	}
	d := &f.doubt
	if !d.held {
		if merged.Unverified() && merged.Severity.Rank() < f.Severity.Rank() {
			f.Severity = merged.Severity
		}
		return
	}
	switch {
	case merged.Unverified():
		// The floor and the filed severity move together, so the survivor
		// always reads as one step below the severity it says it was filed at.
		// A tie on the floor goes to the more serious filed severity, which
		// keeps the pair the same whatever order the merges arrive in.
		r, at := merged.Severity.Rank(), d.at.Rank()
		if r < at || (r == at && merged.FiledSeverity.Rank() < d.filed.Rank()) {
			d.at = merged.Severity
			d.filed = merged.FiledSeverity
		}
	case merged.confirmed():
		if d.confirm == nil || outranks(merged, *d.confirm) {
			v := *merged.Verdict
			v.Severity = merged.Severity
			d.confirm = &v
		}
	}
	if c := d.confirm; c != nil && c.Severity.Rank() <= d.at.Rank() {
		v := *c
		f.Verdict = &v
		f.Severity = c.Severity
		f.FiledSeverity = ""
		return
	}
	v := d.own
	v.Severity = d.at
	f.Verdict = &v
	f.Severity = d.at
	f.FiledSeverity = d.filed
}

// outranks reports whether a confirmed merged finding is a more serious
// confirmation than held, whose Severity is the severity of the finding it
// came from. A more serious severity wins, then an upheld verdict over a
// downgraded one, then the lesser reason, so the same set of merges picks the
// same verdict in any order.
func outranks(merged Finding, held Verdict) bool {
	r, h := merged.Severity.Rank(), held.Severity.Rank()
	if r < h {
		return true
	}
	if r > h {
		return false
	}
	if m, h := merged.Verdict.Verdict == VerdictUpheld, held.Verdict == VerdictUpheld; m != h {
		return m
	}
	return merged.Verdict.Reason < held.Reason
}

// confirmed reports whether a validator found this finding's defect real:
// upheld it, or upheld it at a lower severity.
func (f Finding) confirmed() bool {
	return f.Verdict != nil && (f.Verdict.Verdict == VerdictUpheld || f.Verdict.Verdict == VerdictDowngraded)
}

// sortFindings puts a set in the order a report reads it: most serious first,
// then by file and line, so two runs over the same change list the same
// findings in the same order.
func sortFindings(findings []Finding) {
	sort.SliceStable(findings, func(i, j int) bool {
		a, b := findings[i], findings[j]
		if a.Severity.Rank() != b.Severity.Rank() {
			return a.Severity.Rank() < b.Severity.Rank()
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return lineOf(a) < lineOf(b)
	})
}

// lineOf is a finding's first line, or zero when it has none — which sorts a
// whole-file claim above the line-anchored ones in the same file.
func lineOf(f Finding) int {
	if f.StartLine == nil {
		return 0
	}
	return *f.StartLine
}
