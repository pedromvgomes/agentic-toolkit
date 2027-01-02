package cli

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.pedromvgomes.dev/agentic-toolkit/github"
	"go.pedromvgomes.dev/agentic-toolkit/prwait"
	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/gitremote"
	"github.com/pedromvgomes/agentic-toolkit/internal/review"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewgit"
	"github.com/pedromvgomes/agentic-toolkit/internal/riskassess"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
)

// prAssessGitTimeout bounds all of a rating's reads through git. It is sized for
// fetching the history a shallow clone of a large repository leaves out.
const prAssessGitTimeout = 30 * time.Minute

const (
	prAssessSummary = "Rate the risk of merging a pull request, and print the rating as JSON"
	prAssessLong    = "Rates an open pull request low, medium or high from facts, and prints one\n" +
		"JSON object. No model runs and nothing is written to GitHub.\n" +
		"\n" +
		"The level is high when a check or status of the head is not green or there\n" +
		"is none (lydite/referral and skipped checks alone are none), a check of a\n" +
		"pull_request workflow run created before the base branch last changed still\n" +
		"counts, a review thread is unresolved, the review App has not approved the\n" +
		"head since the base branch last changed, or a dangerous path changed, and low\n" +
		"otherwise. A thread wholly by the --lydite-app App's bot is left out, and a\n" +
		"pending lydite/referral is reported without raising the level.\n" +
		"\n" +
		"A re-run keeps its run's creation time. After a change of base, close and\n" +
		"reopen the pull request or push a commit to run its checks again.\n" +
		"\n" +
		"The review App and the repository's dangerous paths come from the merge:\n" +
		"block of .agentic-toolkit/manifest.yaml at the tip of the branch the change\n" +
		"lands on, a stack's base branch for a stacked pull request. No flag chooses\n" +
		"another. A branch with no manifest or no block rates high.\n" +
		"\n" +
		"A stacked pull request's changed files include those of the unmerged pull\n" +
		"requests below it. Approval, checks and threads are only the named pull\n" +
		"request's, so rate each lower one on its own.\n" +
		"\n" +
		"Run it in a checkout whose origin is owner/repo: the changed files are read\n" +
		"with git, which fetches the commits it lacks. Inside a CI job of the same\n" +
		"pull request, that job's own check is still running, so the rating is high.\n" +
		"\n" +
		"It reads GitHub with the token in GH_TOKEN, then GITHUB_TOKEN, then gh's\n" +
		"login for github.com (`gh auth token`). The token needs read access to\n" +
		"contents, pull requests, checks, commit statuses and actions.\n" +
		"\n" +
		"The object is {version, repo, number, head, base, level, reasons,\n" +
		"referral_pending}: head is the rated commit, base the branch the change\n" +
		"lands on, and each reason is {rule, level, detail}.\n" +
		"\n" +
		"Exit codes:\n" +
		"  0  rated, whatever the level\n" +
		"  1  no rating: a malformed pull request reference, a pull request that is\n" +
		"     not open or changed while it was read, a failed read, an invalid merge:\n" +
		"     block, or a checkout of another repository\n" +
		"  2  a flag or argument-count error"
	prAssessLyditeAppUsage = "the slug of lydite's GitHub App; threads wholly by <slug>[bot] or <slug> are left out"
)

// prAssessJSON is the one object `agtk pr assess` writes.
type prAssessJSON struct {
	Version int    `json:"version"`
	Repo    string `json:"repo"`
	Number  int    `json:"number"`
	Head    string `json:"head"`
	Base    string `json:"base"`
	riskassess.Assessment
}

func newPRAssessSpec(seam clientSeam) *spec.Command {
	lyditeApp := spec.StringFlag("lydite-app", prAssessLyditeAppUsage, spec.Default(prwait.DefaultLyditeApp))
	return &spec.Command{
		Name:        "assess",
		Summary:     prAssessSummary,
		Description: synopsis("agtk pr assess owner/repo#N", prAssessLong),
		Args:        spec.ExactArgs(1),
		Flags:       []spec.Flag{lyditeApp},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			return runPRAssess(ctx, invocationEnv(inv), seam, inv.Args[0], lyditeApp.Get(inv))
		},
	}
}

// runPRAssess rates the pull request ref names. Every fact is about one head, and
// a pull request that moved, closed or was retargeted during the reads gets no
// rating.
func runPRAssess(ctx context.Context, env *Env, seam clientSeam, ref, lyditeApp string) error {
	repo, number, err := parsePullRequestRef(ref)
	if err != nil {
		return err
	}
	if strings.TrimSpace(lyditeApp) == "" {
		return fmt.Errorf("--lydite-app must name a GitHub App slug")
	}
	root, err := review.RepoRoot(env.WorkDir)
	if err != nil {
		return fmt.Errorf("locate the repository: %w", err)
	}
	origin, err := gitremote.RemoteSlugContext(ctx, root, gitremote.DefaultRemote)
	if err != nil {
		return err
	}
	if !strings.EqualFold(origin.String(), repo) {
		return fmt.Errorf("this checkout's %s is %s, not %s: run it in a checkout of %s", gitremote.DefaultRemote, origin, repo, repo)
	}
	token, _, lookupErr := seam.token()
	if token == "" {
		return fmt.Errorf("no GitHub token to read %s#%d with: set GH_TOKEN or GITHUB_TOKEN to a token that can read its contents, pull requests, checks, commit statuses and actions, or run `gh auth login`%s",
			repo, number, ghLookupNote(lookupErr))
	}
	reader := github.NewReadClient(repo, github.StaticToken(token), seam.options()...)

	head, err := prwait.ReadHead(ctx, reader, number, lyditeApp)
	if err != nil {
		return err
	}
	pr, err := reader.ReadPullRequest(ctx, number)
	if err != nil {
		return fmt.Errorf("read pull request %d: %w", number, err)
	}
	landing := cmp.Or(pr.StackBaseRef, pr.BaseRef)
	gitCtx, cancel := context.WithTimeout(ctx, prAssessGitTimeout)
	defer cancel()
	git := reviewgit.Repo{Dir: root, Context: gitCtx}
	tip, err := baseTip(gitCtx, root, landing)
	if err != nil {
		return err
	}
	settings, err := mergeSettings(git, tip, landing)
	if err != nil {
		return err
	}
	// Measured from the landing branch as it is now: GitHub's stored base stays put
	// when that branch is rewound, and in a stack it is an unmerged branch.
	files, err := pullRequestFiles(git, number, tip, head.HeadSHA)
	if err != nil {
		return err
	}
	// Read after the git reads, so approval is judged on facts at least as new as
	// the tip the files were measured from.
	reviews, err := reader.ReadSubmittedReviews(ctx, number)
	if err != nil {
		return fmt.Errorf("read the reviews of pull request %d: %w", number, err)
	}
	baseChangedAt, err := reader.ReadLatestBaseChange(ctx, number)
	if err != nil {
		return fmt.Errorf("read when the base branch of pull request %d last changed: %w", number, err)
	}

	after, err := reader.ReadPullRequest(ctx, number)
	if err != nil {
		return fmt.Errorf("read pull request %d again: %w", number, err)
	}
	if after.State != "open" || after.HeadSHA != head.HeadSHA || after.BaseRef != pr.BaseRef || after.StackBaseRef != pr.StackBaseRef {
		return fmt.Errorf("pull request %d changed while it was read: run the command again", number)
	}

	return writeSafeJSON(env, prAssessJSON{
		Version: 1, Repo: repo, Number: number, Head: head.HeadSHA, Base: landing,
		Assessment: riskassess.Assess(riskassess.Facts{
			Settings: settings, Head: head, Reviews: reviews, BaseChangedAt: baseChangedAt, ChangedFiles: files,
		}),
	})
}

// mergeSettings is the merge block of the entry manifest at tip, the commit
// branch is at on origin, and nil when that commit has no manifest or the
// manifest no block.
func mergeSettings(repo reviewgit.Repo, tip, branch string) (*stack.MergeConfig, error) {
	raw, found, err := repo.Blob(tip, ConfigFileName)
	if err != nil {
		return nil, fmt.Errorf("read %s on %s: %w", ConfigFileName, branch, err)
	}
	if !found {
		return nil, nil
	}
	return stack.ParseMergeBytes(branch+":"+ConfigFileName, raw)
}

// pullRequestFiles is every path the pull request changes between where it left
// base and head, sorted. Branches merged into each other can have several merge
// bases, and a path counts when it differs from any of them: one merge base alone
// can hold the same file as head and hide a change to what base holds.
func pullRequestFiles(repo reviewgit.Repo, number int, base, head string) ([]string, error) {
	if _, err := review.FetchPullRequest(repo.Context, repo.Dir, number, head); err != nil {
		return nil, err
	}
	if err := review.FetchCommit(repo.Context, repo.Dir, base); err != nil {
		return nil, err
	}
	// A shallow clone lacks the history the merge bases are found in.
	if err := repo.CompleteHistory(gitremote.DefaultRemote); err != nil {
		return nil, err
	}
	mergeBases, err := repo.Git("merge-base", "--all", base, head)
	if err != nil {
		return nil, fmt.Errorf("find where pull request %d left its base: %w", number, err)
	}
	var files []string
	for _, mergeBase := range strings.Fields(mergeBases) {
		changed, err := repo.ChangedBetween(mergeBase, head)
		if err != nil {
			return nil, err
		}
		files = append(files, changed...)
	}
	slices.Sort(files)
	return slices.Compact(files), nil
}
