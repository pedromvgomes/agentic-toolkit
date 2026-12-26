package cli

import (
	"context"
	"fmt"
	"os/exec"
	"slices"
	"strings"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewpost"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewrun"
	"github.com/pedromvgomes/agentic-toolkit/internal/triagecheck"
)

// reviewEngine runs a review's panel over the options it is handed.
// reviewrun.Run is the one that starts providers; a caller that has to know
// what a run established without spending a panel hands in one that answers
// on its own.
type reviewEngine func(context.Context, reviewrun.Options) (*reviewrun.Review, error)

// reviewRunResult is what one `code-review run` established, for a caller
// that acts on it rather than reading the output.
//
// It is returned beside the run's error, not instead of it: a run whose panel
// answered and whose post then failed still carries what the panel reached
// and what it spent. A field the run never reached stays at its zero value.
type reviewRunResult struct {
	// HeadSHA is the commit reviewed. On a pull request it is the head
	// GitHub reported, whether a panel reviewed it or it already carried a
	// completed review. On a local run it is the commit the reviewed range
	// ends at, and is empty for a review of the working tree, which ends at
	// no commit.
	HeadSHA string
	// HeadRef is the branch a pull request's head is on, and is empty on a
	// local run.
	HeadRef string
	// DocsBase is the commit the repository's own documents were read at on a
	// pull request, and is empty on a local run and when no panel was prepared.
	DocsBase string
	// RulesBase is the commit the rules are read at when the change is stacked
	// on an unmerged branch, and is empty when it is compared with the branch it
	// lands on. A pull request whose head already carried a review has one too,
	// though no panel ran.
	RulesBase string
	// Scope says how much of a pull request the review read, as the run's
	// own "scope:" line words it. It is empty on a local run, which prints
	// no such line, and when the head already carried a review, since no
	// scope is chosen for a panel that never runs.
	Scope string
	// Available reports that this run's panel reached a verdict. It is false
	// when no reviewer answered, when a judge the panel has failed, when
	// every provider was blocked, on --dry-run, and when no panel ran
	// because the head already carried a review.
	Available bool
	// AlreadyReviewed reports that the pull request's head already carried a
	// completed review by this installation, so no panel ran and nothing was
	// spent or posted. The verdict that review reached is the one on the
	// pull request; this run did not reach one of its own.
	AlreadyReviewed bool
	// CostUSD is what this run's panel spent, and is zero when no panel ran
	// or no provider reported a cost. A relayed run's panel runs here, so its
	// cost is known; what the relay's own run spends is not reported back.
	CostUSD float64
	// Relayed reports that the review was handed to a relay to post rather
	// than posted from here. The returned error says whether the relay's run
	// succeeded.
	Relayed bool
	// Fingerprints is the fingerprints of the findings this run's panel
	// reported that a pass must decide, less, on a pull request, those the
	// review states in its body alone. It is nil when no panel reached a
	// verdict, and empty, not nil, when one did and reported none.
	Fingerprints []string
	// Findings is where each finding of Fingerprints is.
	Findings []reviewloop.FindingLines
}

// absorb records what a finished panel reached and spent.
func (r *reviewRunResult) absorb(review *reviewrun.Review) {
	r.Available = review.Available
	r.CostUSD = review.CostUSD
	if review.Available {
		r.Fingerprints = []string{}
		for _, f := range review.Findings {
			if triagecheck.NeedsDecision(string(f.Severity), f.Category) {
				r.Fingerprints = append(r.Fingerprints, f.Fingerprint())
				at := reviewloop.FindingLines{Fingerprint: f.Fingerprint(), Path: f.Path}
				if f.StartLine != nil {
					at.Start = int64(*f.StartLine)
				}
				if f.EndLine != nil {
					at.End = int64(*f.EndLine)
				}
				r.Findings = append(r.Findings, at)
			}
		}
	}
}

// keepThreaded drops from Fingerprints the findings place gives no thread. A
// pull request pass decides the findings that have a thread to answer on; the
// phase's findings document is built from threads, so a fingerprint with no
// thread would make triage record refuse the pass. That holds for an
// unattachable prompt-injection finding too: approval stays closed for it
// through the placement's deadlock check, which loop run prints.
func (r *reviewRunResult) keepThreaded(place reviewpost.Placement) {
	if r.Fingerprints == nil {
		return
	}
	bodyOnly := map[string]bool{}
	for _, f := range place.Unattachable {
		bodyOnly[f.Fingerprint()] = true
	}
	kept := []string{}
	for _, fp := range r.Fingerprints {
		if !bodyOnly[fp] {
			kept = append(kept, fp)
		}
	}
	r.Fingerprints = kept
	r.Findings = slices.DeleteFunc(r.Findings, func(f reviewloop.FindingLines) bool { return bodyOnly[f.Fingerprint] })
}

// commitOf resolves ref to the commit it names in root. A ref that begins
// with a dash is refused: git would read it as an option.
func commitOf(root, ref string) (string, error) {
	if strings.HasPrefix(ref, "-") {
		return "", fmt.Errorf("resolve %s to a commit: a ref cannot begin with a dash", ref)
	}
	cmd := exec.Command("git", "rev-parse", "--verify", "--quiet", ref+"^{commit}") // #nosec G204 -- fixed argv; ref is refused above when it could be read as an option
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("resolve %s to a commit: %w", ref, err)
	}
	return strings.TrimSpace(string(out)), nil
}
