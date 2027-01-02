package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"time"

	"go.pedromvgomes.dev/agentic-toolkit/github"
	"go.pedromvgomes.dev/agentic-toolkit/prwait"
	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/gitremote"
	"github.com/pedromvgomes/agentic-toolkit/internal/review"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewgit"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewrun"
	"github.com/pedromvgomes/agentic-toolkit/internal/riskassess"
	"github.com/pedromvgomes/agentic-toolkit/internal/stack"
	"github.com/pedromvgomes/agentic-toolkit/internal/termsafe"
)

// prAssessGitTimeout bounds all of a rating's reads through git. It is sized for
// fetching the history a shallow clone of a large repository leaves out.
const prAssessGitTimeout = 30 * time.Minute

// The provider and model that rate a pull request when the merge block names
// none.
const (
	prAssessProvider = "claudecode"
	prAssessModel    = "sonnet"
)

const (
	prAssessSummary = "Rate the risk of merging a pull request, and print the rating as JSON"
	prAssessLong    = "Rates an open pull request low, medium or high, from facts and from a model's\n" +
		"reading of the change, and prints one JSON object. The level is the higher of\n" +
		"the two. Nothing is written to GitHub.\n" +
		"\n" +
		"The facts rate it high when a check or status of the head is not green or there\n" +
		"is none (lydite/referral and skipped checks alone are none), a check of a\n" +
		"pull_request workflow run created before the base branch last changed still\n" +
		"counts, a review thread is unresolved, the review App has not approved the\n" +
		"head since the base branch last changed, a dangerous path changed, or a\n" +
		"changed file's contents are left out of the model's diff, and low otherwise.\n" +
		"A thread wholly by the --lydite-app App's bot is left out, and a\n" +
		"pending lydite/referral is reported without raising the level.\n" +
		"\n" +
		"The model is Claude Sonnet through the claude CLI, which must be installed and\n" +
		"signed in. It reads the title, description, whole diff and a copy of the code,\n" +
		"with no credential and no write access. The diff names a binary file, one\n" +
		"whose diff is not valid UTF-8 or holds a NUL byte, without its contents, an\n" +
		"added, moved or removed submodule by its commit ids, without its code, and an\n" +
		"added, changed or removed Git LFS pointer without the file it stands for. Each\n" +
		"one rates the pull request high, a real image or Latin-1 text included. A\n" +
		"provider that cannot be granted tools one by one, codex among them, is refused\n" +
		"as a failed run is: it could read any file you can. A diff too large to give\n" +
		"the model whole is not cut: the level is high. A run that fails, is blocked or\n" +
		"gives no usable answer is no rating, except where the facts already rate high:\n" +
		"the rating is then printed, with the failure in model_error.\n" +
		"\n" +
		"A re-run keeps its run's creation time. After a change of base, close and\n" +
		"reopen the pull request or push a commit to run its checks again.\n" +
		"\n" +
		"The review App, the repository's dangerous paths and the model's provider,\n" +
		"model and prompt come from the merge: block of\n" +
		".agentic-toolkit/manifest.yaml at the tip of the branch the change lands on, a\n" +
		"stack's base branch for a stacked pull request. No flag chooses another. A\n" +
		"branch with no manifest or no block rates high.\n" +
		"\n" +
		"A stacked pull request's changed files and diff include those of the unmerged\n" +
		"pull requests below it. Approval, checks and threads are only the named pull\n" +
		"request's, so rate each lower one on its own.\n" +
		"\n" +
		"Run it in a checkout whose origin is owner/repo: the changes are read with git,\n" +
		"which fetches the commits it lacks. Inside a CI job of the same pull request,\n" +
		"that job's own check is still running, so the rating is high.\n" +
		"\n" +
		"It reads GitHub with the token in GH_TOKEN, then GITHUB_TOKEN, then gh's\n" +
		"login for github.com (`gh auth token`). The token needs read access to\n" +
		"contents, pull requests, checks, commit statuses and actions.\n" +
		"\n" +
		"The object is {version, repo, number, head, base, level, reasons,\n" +
		"referral_pending, model_level, model_reasons, model_error}: head is the rated\n" +
		"commit, base the branch the change lands on, and each reason is {rule, level,\n" +
		"detail}. reasons holds what the facts forced, model_reasons what the model\n" +
		"said. model_level and model_reasons are left out when the model gave no\n" +
		"rating, and model_error is there only when a run failed.\n" +
		"\n" +
		"Exit codes:\n" +
		"  0  rated, whatever the level\n" +
		"  1  no rating: a malformed pull request reference, a pull request that is\n" +
		"     not open or changed while it was read, a failed read, an invalid merge:\n" +
		"     block, a checkout of another repository, or a model that gave no rating\n" +
		"     where the facts do not rate high\n" +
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

// runPRAssess rates the pull request ref names. The change is read and rated by
// the model first, and the facts are read after that run. Every fact is about the
// head the model read, and a pull request that moved, closed or was retargeted
// meanwhile gets no rating.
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

	pr, err := reader.ReadPullRequest(ctx, number)
	if err != nil {
		return fmt.Errorf("read pull request %d: %w", number, err)
	}
	if pr.State != "open" {
		return fmt.Errorf("pull request %d is %s, not open", number, pr.State)
	}
	// A pull request's description is its issue's body.
	issue, err := reader.ReadIssue(ctx, number)
	if err != nil {
		return fmt.Errorf("read the description of pull request %d: %w", number, err)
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
	mergeBases, files, err := pullRequestChanges(git, number, tip, pr.HeadSHA)
	if err != nil {
		return err
	}
	diff, hidden, err := pullRequestDiff(git, mergeBases, pr.HeadSHA)
	if err != nil {
		return err
	}

	gitDeadline, _ := gitCtx.Deadline()

	// The run copies the code, fetching any blob the clone lacks, and then
	// withholds the GitHub tokens from this process's environment. So the token
	// is resolved before it, and no git call after it reaches a remote.
	rated, modelErr := assessWithModel(ctx, env, git, settings, tip, landing, reviewrun.AssessOptions{
		Dir: root, Head: pr.HeadSHA, GitDeadline: gitDeadline, Title: pr.Title, Description: issue.Body, Diff: diff,
	})
	if err := ctx.Err(); err != nil {
		return err
	}

	// Read after the run and the git reads, so the facts are at least as new as
	// the tip the change was measured from.
	head, err := prwait.ReadHead(ctx, reader, number, lyditeApp)
	if err != nil {
		return err
	}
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
	if head.HeadSHA != pr.HeadSHA || after.State != "open" || after.HeadSHA != pr.HeadSHA ||
		after.BaseRef != pr.BaseRef || after.StackBaseRef != pr.StackBaseRef {
		return fmt.Errorf("pull request %d changed while it was read: run the command again", number)
	}

	assessment := riskassess.Assess(riskassess.Facts{
		Settings: settings, Head: head, Reviews: reviews, BaseChangedAt: baseChangedAt, ChangedFiles: files,
	})
	// Before the switch, so a run that fails still prints a rating these force.
	assessment.AddHiddenContents(hidden)
	switch {
	case modelErr == nil:
		level, ok := riskassess.ParseLevel(rated.Level)
		if !ok {
			return fmt.Errorf("the model answered with an unknown level %q", rated.Level)
		}
		assessment.AddModel(level, rated.Reasons)
	case errors.Is(modelErr, reviewrun.ErrDiffTooLarge):
		assessment.AddDiffTooLarge(modelErr.Error())
	case assessment.Level == riskassess.High:
		assessment.ModelError = modelErr.Error()
	default:
		// The error can quote what a model's CLI printed.
		return fmt.Errorf("the model gave no rating of pull request %d: %s", number, termsafe.Visible(modelErr.Error()))
	}
	return writeSafeJSON(env, prAssessJSON{
		Version: 1, Repo: repo, Number: number, Head: pr.HeadSHA, Base: landing, Assessment: assessment,
	})
}

// assessWithModel has the model settings names rate the change in opts. The
// provider, the model and the prompt are the merge block's, read at tip, and the
// defaults where it names none.
func assessWithModel(ctx context.Context, env *Env, git reviewgit.Repo, settings *stack.MergeConfig,
	tip, landing string, opts reviewrun.AssessOptions,
) (*reviewrun.Assessment, error) {
	var configured stack.MergeAssessment
	if settings != nil && settings.Assessment != nil {
		configured = *settings.Assessment
	}
	opts.Provider = cmp.Or(configured.Provider, prAssessProvider)
	opts.Model = cmp.Or(configured.Model, prAssessModel)
	if configured.Prompt != "" {
		prompt, err := assessmentPrompt(git, tip, landing, settings)
		if err != nil {
			return nil, err
		}
		opts.Prompt = prompt
	}
	opts.Monitor = sessionMonitor(ctx, env)
	return reviewrun.Assess(ctx, opts)
}

// assessmentPrompt is the body of the prompt the merge block names, at tip. An
// empty file is an error, since a run with no prompt takes the built-in one. A
// symlink counts as missing: its blob is the path it points at, not a prompt.
func assessmentPrompt(repo reviewgit.Repo, tip, landing string, settings *stack.MergeConfig) (string, error) {
	file := riskassess.PromptPath(settings)
	if file == "" {
		return "", fmt.Errorf("merge.assessment.prompt %q is not a file under .agentic-toolkit/", settings.Assessment.Prompt)
	}
	raw, found, err := repo.Blob(tip, file)
	if found {
		var entry string
		entry, err = repo.Git("ls-tree", "--full-tree", "--end-of-options", tip, "--", file)
		found = !strings.HasPrefix(entry, "120000 ")
	}
	if err == nil && !found {
		err = fs.ErrNotExist
	}
	if err != nil {
		return "", fmt.Errorf("read the assessment prompt %s on %s: %w", file, landing, err)
	}
	if strings.TrimSpace(string(raw)) == "" {
		return "", fmt.Errorf("the assessment prompt %s on %s is empty", file, landing)
	}
	return string(raw), nil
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

// pullRequestChanges is where the pull request left base, and every path it
// changes between there and head, sorted. Branches merged into each other can have several merge
// bases, and a path counts when it differs from any of them: one merge base alone
// can hold the same file as head and hide a change to what base holds.
func pullRequestChanges(repo reviewgit.Repo, number int, base, head string) (mergeBases, files []string, err error) {
	if _, err := review.FetchPullRequest(repo.Context, repo.Dir, number, head); err != nil {
		return nil, nil, err
	}
	if err := review.FetchCommit(repo.Context, repo.Dir, base); err != nil {
		return nil, nil, err
	}
	// A shallow clone lacks the history the merge bases are found in.
	if err := repo.CompleteHistory(gitremote.DefaultRemote); err != nil {
		return nil, nil, err
	}
	listed, err := repo.Git("merge-base", "--all", base, head)
	if err != nil {
		return nil, nil, fmt.Errorf("find where pull request %d left its base: %w", number, err)
	}
	mergeBases = strings.Fields(listed)
	for _, mergeBase := range mergeBases {
		changed, err := repo.ChangedBetween(mergeBase, head)
		if err != nil {
			return nil, nil, err
		}
		files = append(files, changed...)
	}
	slices.Sort(files)
	return mergeBases, slices.Compact(files), nil
}

// pullRequestDiff is the diff to head from each of mergeBases in turn, so a
// change measured from any of them is in it. hidden names, sorted and once each,
// the files whose contents it leaves out.
func pullRequestDiff(repo reviewgit.Repo, mergeBases []string, head string) (diff string, hidden []string, err error) {
	var b strings.Builder
	for _, mergeBase := range mergeBases {
		patch, left, err := repo.Patch(mergeBase, head)
		if err != nil {
			return "", nil, err
		}
		b.WriteString(patch)
		hidden = append(hidden, left...)
	}
	slices.Sort(hidden)
	return b.String(), slices.Compact(hidden), nil
}
