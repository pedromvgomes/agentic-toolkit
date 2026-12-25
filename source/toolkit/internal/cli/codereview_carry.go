package cli

import (
	"encoding/json"
	"fmt"

	"github.com/pedromvgomes/agentic-toolkit/internal/gitremote"
	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewgit"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewrun"
)

// carriedFindings is what the local review phase of the pull request's branch
// left open and no review of the pull request has posted, for the next one to
// post beside its own findings.
//
// The ledger is the record of that rather than the pull request: a run that
// reads with a token never learns which reviews are the App's, and has to know
// all the same not to add them twice. A clone with no ledger has nothing to
// add.
//
// What cannot be added is said on stderr, never dropped quietly: the pull
// request would read as holding everything that is known to be wrong.
//
// A fork's pull request is given nothing: its author names its branch, and could
// name one whose private findings are on this machine.
//
// kept is the same findings as the ledger holds them, for carryIn and handOver.
func carriedFindings(env *Env, root string, t *pullRequestTarget) (out []reviewrun.Finding, kept []reviewloop.OpenFinding, err error) {
	if t.pr.Fork {
		return nil, nil, nil
	}
	open, lost, err := reviewloop.OpenFindings(root, t.pr.HeadRef, t.pr.HeadSHA, t.pr.Number)
	if err != nil {
		return nil, nil, fmt.Errorf("read what the local review of %s left open: %w", t.pr.HeadRef, err)
	}
	if lost != "" {
		fmt.Fprintf(env.Stderr, "agtk: the local review's ledger of %s is lost (%s): any finding it left open is not added to this review\n", t.pr.HeadRef, lost)
	}
	git := reviewgit.Repo{Dir: root}
	for _, o := range open {
		f, err := findingOf(o)
		if err != nil {
			fmt.Fprintf(env.Stderr, "agtk: the local review left %s open, and it is not added to this review: %v\n", o.Fingerprint, err)
			continue
		}
		if body, ok := git.FileAt(t.pr.HeadSHA, f.Path); ok {
			f = f.At(string(body))
		}
		out, kept = append(out, f), append(kept, o)
	}
	return out, kept, nil
}

// findingOf is o as a review states it. The ledger holds what `run --json`
// printed, so it is read back through the same shape. A ledger that does not
// hold the finding's own words whole gives another fingerprint, and nothing
// that could be posted under this one.
func findingOf(o reviewloop.OpenFinding) (reviewrun.Finding, error) {
	raw, err := ledgerdoc.Dumps(o.Finding)
	if err != nil {
		return reviewrun.Finding{}, err
	}
	var row findingJSON
	if err := json.Unmarshal(raw, &row); err != nil {
		return reviewrun.Finding{}, err
	}
	f := reviewrun.Finding{
		Reviewer: row.Reviewer, Path: row.Path, StartLine: row.StartLine, EndLine: row.EndLine,
		Category: row.Category, Severity: reviewrun.Severity(row.Severity), FiledSeverity: reviewrun.Severity(row.FiledSeverity),
		Confidence: row.Confidence, Origin: reviewrun.Origin(row.Origin),
		Issue: row.Issue, FailureScenario: row.FailureScenario, Evidence: row.Evidence, Suggestion: row.Suggestion,
		Corroboration: row.Corroboration, NotValidated: row.NotValidated,
		Carried: &reviewrun.Carried{Outcome: o.Outcome, Reason: o.Reason, Redesigned: o.Redesigned},
	}
	if row.Verdict != "" {
		f.Verdict = &reviewrun.Verdict{Verdict: row.Verdict, Severity: f.Severity, Reason: row.VerdictReason}
	}
	if f.Fingerprint() != o.Fingerprint {
		return reviewrun.Finding{}, fmt.Errorf("its ledger does not hold it as its review reported it")
	}
	for _, e := range o.Chain {
		finding, _ := e["finding"].(map[string]any)
		f.Carried.Tried = append(f.Carried.Tried, reviewrun.Tried{
			Pass: ledgerdoc.AsInt(e["pass"]), Path: ledgerdoc.AsString(e["path"]), Line: ledgerdoc.AsInt(e["line"]),
			Issue: ledgerdoc.AsString(finding["issue"]), Outcome: ledgerdoc.AsString(e["outcome"]),
			Commit: ledgerdoc.Prefix(ledgerdoc.AsString(e["commit"]), 12), WasRedesigned: ledgerdoc.Truthy(e["redesign"]),
		})
	}
	return f, nil
}

// carryIn writes the carried findings and every earlier attempt at each into the
// pr phase's ledger. It runs before the review is posted, since nothing takes a
// posted review back: a ledger that cannot be written leaves the findings unposted
// and the local phase holding them, and a rerun does both.
func carryIn(root string, t *pullRequestTarget, kept []reviewloop.OpenFinding) error {
	if err := reviewloop.CarryIn(root, t.pr.HeadRef, kept); err != nil {
		return fmt.Errorf("the review was not posted to %s#%d: %w", t.slug, t.pr.Number, err)
	}
	return nil
}

// handOver records that the review just posted holds the findings of kept. A
// ledger that cannot be written fails nothing: the review is on the pull
// request, and the next one withholds a finding whose thread it can see.
func handOver(env *Env, root string, t *pullRequestTarget, kept []reviewloop.OpenFinding) {
	fingerprints := make([]string, len(kept))
	for i, o := range kept {
		fingerprints[i] = o.Fingerprint
	}
	if err := reviewloop.HandOver(root, t.pr.HeadRef, t.pr.HeadSHA, t.pr.Number, fingerprints); err != nil {
		fmt.Fprintf(env.Stderr, "agtk: the local ledger does not record that the carried findings were posted, so the next review may add them again: %v\n", err)
	}
}

// forkRefused is the refusal of a loop on a fork's pull request: the ledger is
// kept for a branch of the repository, which a fork's branch of the same name is
// not.
func forkRefused(slug gitremote.Slug, number int) error {
	return fmt.Errorf("%s#%d comes from a fork, and the review loop runs only on a branch of %s", slug, number, slug)
}
