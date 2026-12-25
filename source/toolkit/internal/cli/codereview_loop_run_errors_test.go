package cli

import (
	"context"
	"errors"
	"strings"
	"testing"

	"go.vipengele.org/cli/spec"
)

// A run outside a git repository fails before it opens a pass or runs a panel.
func TestLoopRunFailsOutsideAGitRepositoryWithoutRunningAPanel(t *testing.T) {
	engine := &cannedEngine{review: reviewFor(true)}

	_, _, err := loopRunIn(t, t.TempDir(), loopRunArgs{}, clientSeam{}, engine.run)
	if err == nil {
		t.Fatal("a run outside a repository succeeded")
	}
	if len(engine.calls) != 0 {
		t.Errorf("a run outside a repository ran a panel: %+v", engine.calls)
	}
}

// The whole branch's base is named only for a repository the command can
// locate, whose default branch it finds, and whose review base it can anchor to.
func TestWholeBranchOriginNamesWhyItCannotAnchorTheBranch(t *testing.T) {
	if origin, err := wholeBranchOrigin(t.TempDir(), "", "main"); err == nil || !strings.Contains(err.Error(), "locate the repository") || origin != "" {
		t.Errorf("a directory outside a repository: origin %q: %v", origin, err)
	}

	work := initRepo(t)
	loopGit(t, work, "checkout", "--quiet", "-b", "feature/x")
	loopGit(t, work, "commit", "--quiet", "--allow-empty", "-m", "first")
	if origin, err := wholeBranchOrigin(work, "", "HEAD"); err == nil || !strings.Contains(err.Error(), "the branch's own base is not found") || origin != "" {
		t.Errorf("a repository with no default branch: origin %q: %v", origin, err)
	}

	work, _, _ = loopRepo(t, "feature/x")
	if origin, err := wholeBranchOrigin(work, "", "no-such-ref"); err == nil || !strings.Contains(err.Error(), "anchor the whole branch's base") || origin != "" {
		t.Errorf("a review base naming nothing: origin %q: %v", origin, err)
	}
	origin, err := wholeBranchOrigin(work, "", "HEAD")
	if err != nil || origin == "" {
		t.Errorf("a review base on the branch: origin %q: %v", origin, err)
	}
}

// A review recorded where the pass is no longer open is refused with the
// ledger's status, and one made outside a repository fails.
func TestRecordLoopPassRefusesAPassTheLedgerDoesNotHold(t *testing.T) {
	work, _, _ := loopRepo(t, "feature/x")
	localChange(t, work)
	var errOut strings.Builder
	env := &Env{Stdout: &errOut, Stderr: &errOut, WorkDir: work}
	o := loopOptions(env)
	p, err := openLoopPass(context.Background(), env, o, loopRunArgs{}, "local", clientSeam{})
	if err != nil {
		t.Fatalf("the pass did not open: %v", err)
	}
	p.Number++

	err = recordLoopPass(env, o, "local", p, reviewRunResult{Available: true, HeadSHA: p.Head})
	var coded *spec.CodedError
	if !errors.As(err, &coded) || coded.Code() != 1 || !strings.Contains(errOut.String(), "pass 2 is no longer open") {
		t.Errorf("a pass the ledger does not hold was recorded: %v\n%s", err, errOut.String())
	}

	env.WorkDir = t.TempDir()
	if err := recordLoopPass(env, loopOptions(env), "local", p, reviewRunResult{}); err == nil {
		t.Error("a review recorded outside a repository succeeded")
	}
}

// A pull request is checked against a branch only in a repository the command
// can locate.
func TestPullRequestOnBranchFailsOutsideAGitRepository(t *testing.T) {
	env := &Env{Stdout: &strings.Builder{}, Stderr: &strings.Builder{}, WorkDir: t.TempDir()}
	err := pullRequestOnBranch(context.Background(), env, 7, "feature/x", clientSeam{})
	if err == nil || !strings.Contains(err.Error(), "locate the repository") {
		t.Errorf("a directory outside a repository: %v", err)
	}
}
