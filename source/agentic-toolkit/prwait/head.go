package prwait

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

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
	// OldestPullRequestCheckAt is the earliest creation time among the workflow runs
	// a pull_request* event triggered that hold a check run judged here and not
	// skipped, and zero when there is none. Such a run tests the head against the
	// base branch of that time, and a re-run keeps its creation time.
	OldestPullRequestCheckAt time.Time
}

// HeadReader is every read ReadHead makes. A token's github.ReadClient satisfies
// it, and nothing in it writes.
type HeadReader interface {
	Reader
	// ReadPullRequestsAtHead is the number of every pull request, open or closed,
	// from owner's branch headRef whose head is sha.
	ReadPullRequestsAtHead(ctx context.Context, owner, headRef, sha string) ([]int, error)
}

// ReadHead reads the checks and review threads of an open pull request's head once,
// without waiting for anything still running. lyditeApp is Options.LyditeApp.
//
// It is the whole reading or an error, so empty lists always mean nothing was found. A pull
// request that is not open, or whose head moved during the reads, is an error, and so is
// every failed read. That includes workflow runs GitHub forbids the token, which a
// poll does without: a queued run with no check runs yet would go unseen.
//
// A workflow run does not say which of its jobs ran, so a newer one hides an older
// one's check runs name by name, and only when both runs are known to be this pull
// request's: see standing and ownRuns. Every other check run is judged as it is.
func ReadHead(ctx context.Context, reader HeadReader, number int, lyditeApp string) (HeadReading, error) {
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
	// Listed after the runs, so a pull request opened between the two reads is seen.
	sole := false
	if pr.HeadOwner != "" {
		at, err := reader.ReadPullRequestsAtHead(ctx, pr.HeadOwner, pr.HeadRef, pr.HeadSHA)
		if err != nil {
			return HeadReading{}, fmt.Errorf("read the pull requests from %s:%s: %w", pr.HeadOwner, pr.HeadRef, err)
		}
		sole = slices.Equal(at, []int{number})
	}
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
	runs, bare := standing(p.runs, p.workflows, ownRuns(pr, sole))
	j := judge(p, runs, bare, "", func(t github.ReviewThread) bool { return t.SoleAuthor && lyditeThread(t, app) }, Options{})
	// A skipped check run and lydite/referral, which asks a person, run nothing, so
	// they leave the head bare. A check run with no conclusion yet counts.
	other := func(s github.CommitStatus) bool { return s.Context != referralContext }
	ran := func(r github.CheckRun) bool { return r.Conclusion != "skipped" }
	if !j.empty && !slices.ContainsFunc(runs, ran) && len(bare) == 0 && !slices.ContainsFunc(p.statuses.Statuses, other) {
		j.markEmpty()
	}
	return HeadReading{
		HeadSHA: pr.HeadSHA, Failing: j.failing, Pending: j.pending, NoChecks: j.empty,
		ReferralPending: j.referral, UnresolvedThreads: j.waiting,
		OldestPullRequestCheckAt: oldestPullRequestCheck(runs, p.workflows),
	}, nil
}

// oldestPullRequestCheck is HeadReading.OldestPullRequestCheckAt for the check runs
// standing kept.
//
// Known limit: commit statuses and other Apps' check runs are not dated.
func oldestPullRequestCheck(kept []github.CheckRun, workflows []github.WorkflowRun) time.Time {
	var oldest time.Time
	for _, w := range workflows {
		counts := strings.HasPrefix(w.Event, "pull_request") && slices.ContainsFunc(kept, func(run github.CheckRun) bool {
			return run.CheckSuiteID == w.CheckSuiteID && run.Conclusion != "skipped"
		})
		if counts && (oldest.IsZero() || w.CreatedAt.Before(oldest)) {
			oldest = w.CreatedAt
		}
	}
	return oldest
}

// standing is the check runs and bare workflow runs a reading judges, in the order
// GitHub listed them. A check run is left out only when a newer workflow run with the
// same key holds one of the same name that is not skipped, still running or not.
// bare is every workflow run that holds no check run on the head and is not skipped,
// except a cancelled one under a newer run with the same key that succeeded and
// holds check runs, none of them skipped.
//
// Known limit: a cancelled check with no same-named successor, and a cancelled bare
// run with no such successor, fail the head until a re-run or a new commit.
func standing(runs []github.CheckRun, workflows []github.WorkflowRun, keyOf func(github.WorkflowRun) workflowKey) (kept []github.CheckRun, bare []github.WorkflowRun) {
	bySuite := map[int64]github.WorkflowRun{}
	for _, w := range workflows {
		bySuite[w.CheckSuiteID] = w
	}
	holding := map[int64]bool{}
	for _, run := range runs {
		holding[run.CheckSuiteID] = true
		w, known := bySuite[run.CheckSuiteID]
		replaced := known && slices.ContainsFunc(runs, func(other github.CheckRun) bool {
			by, known := bySuite[other.CheckSuiteID]
			return known && other.Name == run.Name && other.Conclusion != "skipped" && keyOf(by) == keyOf(w) && newer(by, w)
		})
		if !replaced {
			kept = append(kept, run)
		}
	}
	for _, w := range workflows {
		superseded := w.Conclusion == "cancelled" && slices.ContainsFunc(workflows, func(by github.WorkflowRun) bool {
			return by.Conclusion == "success" && keyOf(by) == keyOf(w) && newer(by, w) && ranEveryCheck(by, runs)
		})
		if !holding[w.CheckSuiteID] && w.Conclusion != "skipped" && !superseded {
			bare = append(bare, w)
		}
	}
	return kept, bare
}

// ranEveryCheck reports that w holds a check run and none that is skipped.
func ranEveryCheck(w github.WorkflowRun, runs []github.CheckRun) bool {
	held := false
	for _, run := range runs {
		if run.CheckSuiteID != w.CheckSuiteID {
			continue
		}
		if run.Conclusion == "skipped" {
			return false
		}
		held = true
	}
	return held
}

// ownRuns is the key that lets a run's check runs hide another's only when both
// runs are for the head branch of pr. A run names its branch and not its pull request, so unless
// sole says pr is the only one from that branch at its head, a run a pull request
// event triggered stands alone too. A push is the branch's, whoever shares it.
func ownRuns(pr github.PullRequest, sole bool) func(github.WorkflowRun) workflowKey {
	return func(w github.WorkflowRun) workflowKey {
		key := byWorkflowAndEvent(w)
		own := pr.HeadRepo != "" && w.HeadRepo == pr.HeadRepo && w.HeadBranch == pr.HeadRef
		if !own || (!sole && strings.HasPrefix(w.Event, "pull_request")) {
			key.alone = w.ID
		}
		return key
	}
}
