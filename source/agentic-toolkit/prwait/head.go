package prwait

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"go.pedromvgomes.dev/agentic-toolkit/github"
)

// HeadReading is what one reading of a pull request's head found.
type HeadReading struct {
	// HeadSHA is the head every other field describes.
	HeadSHA string
	// Failing and Pending are the check runs, commit statuses and bare GitHub
	// Actions workflow runs that are not green. A pending lydite/referral is in
	// neither. When NoChecks is set, Pending holds the placeholder Item of kind "none",
	// so a bare head never has two empty lists.
	Failing []Item
	Pending []Item
	// NoChecks reports that the head has no check run that is not skipped, no
	// workflow run without check runs and no status other than lydite/referral.
	NoChecks bool
	// ReferralPending reports that lydite/referral is pending.
	ReferralPending bool
	// UnresolvedThreads is every unresolved review thread, outdated and answered ones
	// included, except those wholly by lydite's bot. A thread whose every author
	// cannot be read is included.
	UnresolvedThreads []Thread
}

// ReadHead reads the checks and review threads of an open pull request's head once,
// without waiting for anything still running. lyditeApp is Options.LyditeApp.
//
// It is the whole reading or an error, so empty lists always mean nothing was found. A pull
// request that is not open, or whose head moved during the reads, is an error, and so is
// every failed read. That includes workflow runs GitHub forbids the token, which a
// poll does without: a queued run with no check runs yet would go unseen.
//
// A wholly skipped workflow run ran nothing, so for this reading it supersedes
// nothing: the newest run of its workflow and event that is not skipped is judged.
func ReadHead(ctx context.Context, reader Reader, number int, lyditeApp string) (HeadReading, error) {
	pr, err := reader.ReadPullRequest(ctx, number)
	if err != nil {
		return HeadReading{}, fmt.Errorf("read pull request %d: %w", number, err)
	}
	if pr.State != "open" {
		return HeadReading{}, fmt.Errorf("pull request %d is %s, not open", number, pr.State)
	}
	var p polled
	if p.workflows, err = reader.ReadWorkflowRuns(ctx, pr.HeadSHA); err != nil {
		return HeadReading{}, fmt.Errorf("read the GitHub Actions workflow runs on %s: %w", pr.HeadSHA, err)
	}
	p.workflows = slices.DeleteFunc(p.workflows, func(w github.WorkflowRun) bool { return w.Conclusion == "skipped" })
	if p.runs, err = reader.ReadCheckRuns(ctx, pr.HeadSHA); err != nil {
		return HeadReading{}, fmt.Errorf("read the check runs on %s: %w", pr.HeadSHA, err)
	}
	if p.statuses, err = reader.ReadCommitStatuses(ctx, pr.HeadSHA); err != nil {
		return HeadReading{}, fmt.Errorf("read the commit statuses on %s: %w", pr.HeadSHA, err)
	}
	if p.threads, err = reader.ReadReviewThreads(ctx, number); err != nil {
		return HeadReading{}, fmt.Errorf("read the review threads on pull request %d: %w", number, err)
	}
	after, err := reader.ReadPullRequest(ctx, number)
	if err != nil {
		return HeadReading{}, fmt.Errorf("read pull request %d again: %w", number, err)
	}
	if after.State != "open" {
		return HeadReading{}, fmt.Errorf("pull request %d became %s while it was read", number, after.State)
	}
	if after.HeadSHA != pr.HeadSHA {
		return HeadReading{}, fmt.Errorf("the head of pull request %d moved from %s to %s while it was read", number, pr.HeadSHA, after.HeadSHA)
	}
	// An empty viewer answers no thread, so every unresolved one is waiting.
	app := cmp.Or(lyditeApp, DefaultLyditeApp)
	j := judge(p, "", func(t github.ReviewThread) bool { return t.SoleAuthor && lyditeThread(t, app) }, Options{})
	// A skipped check run and lydite/referral, which asks a person, run nothing, so
	// they leave the head bare. A check run with no conclusion yet counts.
	runs, bare := current(p.runs, p.workflows)
	other := func(s github.CommitStatus) bool { return s.Context != referralContext }
	ran := func(r github.CheckRun) bool { return r.Conclusion != "skipped" }
	if !j.empty && !slices.ContainsFunc(runs, ran) && len(bare) == 0 && !slices.ContainsFunc(p.statuses.Statuses, other) {
		j.markEmpty()
	}
	return HeadReading{
		HeadSHA: pr.HeadSHA, Failing: j.failing, Pending: j.pending, NoChecks: j.empty,
		ReferralPending: j.referral, UnresolvedThreads: j.waiting,
	}, nil
}
