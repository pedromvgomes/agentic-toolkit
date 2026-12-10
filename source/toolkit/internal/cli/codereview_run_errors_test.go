package cli

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewrun"
)

// failingEngine is a panel that cannot be started.
func failingEngine(context.Context, reviewrun.Options) (*reviewrun.Review, error) {
	return nil, errors.New("no provider is installed")
}

func reviewWithEngine(t *testing.T, work string, target reviewTarget, flags runFlags, seam clientSeam, engine reviewEngine) (reviewRunResult, error) {
	t.Helper()
	env := &Env{Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: io.Discard, WorkDir: work}
	return reviewChange(context.Background(), env, target, flags, seam, engine)
}

// A panel that cannot be started fails the review of a local change, and
// records no verdict.
func TestReviewChangeReturnsThePanelsErrorForALocalChange(t *testing.T) {
	work := initRepo(t)
	localChange(t, work)

	res, err := reviewWithEngine(t, work, reviewTarget{context: "worktree"}, runFlags{}, clientSeam{}, failingEngine)
	if err == nil || !strings.Contains(err.Error(), "no provider is installed") {
		t.Errorf("the panel's error was not returned: %v", err)
	}
	if res.Available {
		t.Errorf("a panel that did not start reached a verdict: %+v", res)
	}
}

// A head naming no commit fails the review of a local change before a panel
// runs, and resolves to no commit.
func TestReviewChangeRefusesALocalHeadThatNamesNoCommit(t *testing.T) {
	work := initRepo(t)
	localChange(t, work)
	engine := &cannedEngine{review: reviewFor(true)}

	res, err := reviewWithEngine(t, work, reviewTarget{context: "worktree", head: "no-such-ref"}, runFlags{}, clientSeam{}, engine.run)
	if err == nil {
		t.Error("a head naming no commit was reviewed")
	}
	if res.HeadSHA != "" || len(engine.calls) != 0 {
		t.Errorf("a head naming no commit resolved to %q and ran %d panels", res.HeadSHA, len(engine.calls))
	}
}

// A review of a pull request fails, before reading it, outside a repository.
func TestReviewChangeOfAPullRequestFailsOutsideAGitRepository(t *testing.T) {
	_, err := reviewWithEngine(t, t.TempDir(), reviewTarget{pr: 7}, runFlags{noPost: true}, clientSeam{}, failingEngine)
	if err == nil || !strings.Contains(err.Error(), "locate the repository") {
		t.Errorf("a directory outside a repository: %v", err)
	}
}

// A panel that cannot be started fails the review of a pull request, which
// posts nothing.
func TestReviewChangeReturnsThePanelsErrorForAPullRequest(t *testing.T) {
	work, baseSHA, headSHA := prRepo(t)
	doer := postingDoer(baseSHA, headSHA, reviewsOf())
	posts := &capturingDoer{next: doer}

	_, err := reviewWithEngine(t, work, reviewTarget{pr: 7}, runFlags{}, clientSeam{dir: registration(t), doer: posts}, failingEngine)
	if err == nil || !strings.Contains(err.Error(), "no provider is installed") {
		t.Errorf("the panel's error was not returned: %v", err)
	}
	if len(posts.bodies) != 0 {
		t.Errorf("a review that never ran was posted: %q", posts.bodies)
	}
}

// A pull request GitHub does not return fails the read, whichever credential
// reads it.
func TestReviewChangeFailsWhenThePullRequestCannotBeRead(t *testing.T) {
	work, baseSHA, headSHA := prRepo(t)
	missing := func() *graphQLDoer {
		d := prDoer(baseSHA, headSHA, reviewsOf(), noThreads)
		delete(d.rest, "/repos/acme/widgets/pulls/7")
		return d
	}
	flags := runFlags{noPost: true}
	engine := &cannedEngine{review: reviewFor(true)}

	_, _, err := reviewWith(t, work, reviewTarget{pr: 7}, flags, clientSeam{dir: registration(t), doer: missing()}, engine)
	if err == nil {
		t.Error("a pull request GitHub does not return was read as the App")
	}

	token := clientSeam{dir: unregistered(t), doer: missing(), getenv: environment(map[string]string{"GH_TOKEN": "ghp_test"})}
	_, _, err = reviewWith(t, work, reviewTarget{pr: 7}, flags, token, engine)
	if err == nil || !strings.Contains(err.Error(), "with the token in GH_TOKEN") {
		t.Errorf("a pull request a token cannot read did not name the token: %v", err)
	}
	if len(engine.calls) != 0 {
		t.Errorf("an unreadable pull request ran a panel: %+v", engine.calls)
	}
}

// A pull request whose head the remote does not hold cannot be anchored
// locally, and no panel runs.
func TestReviewChangeFailsWhenThePullRequestHeadCannotBeFetched(t *testing.T) {
	work, baseSHA, _ := prRepo(t)
	engine := &cannedEngine{review: reviewFor(true)}
	doer := prDoer(baseSHA, strings.Repeat("1", 40), reviewsOf(), noThreads)

	_, _, err := reviewWith(t, work, reviewTarget{pr: 7}, runFlags{noPost: true}, clientSeam{dir: registration(t), doer: doer}, engine)
	if err == nil {
		t.Error("a pull request whose head the remote lacks was reviewed")
	}
	if len(engine.calls) != 0 {
		t.Errorf("an unanchored pull request ran a panel: %+v", engine.calls)
	}
}

// A pull request is refused when it is not open, is on another branch, or
// has a head other than the one the pass began at, and each refusal says so.
func TestAtExpectedHeadRefusesWhatTheCallerDidNotExpect(t *testing.T) {
	target := reviewTarget{pr: 7, prHead: strings.Repeat("a", 40), prBranch: "feature/x"}
	for _, c := range []struct {
		name, sha, ref, state, want string
	}{
		{"closed", target.prHead, "feature/x", "closed", "pull request #7 is closed"},
		{"moved branch", target.prHead, "feature/y", "open", "pull request #7 moved to feature/y"},
		{"moved head", strings.Repeat("b", 40), "feature/x", "open", "head moved to " + strings.Repeat("b", 12)},
	} {
		err := atExpectedHead(target, c.sha, c.ref, c.state)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want it to say %q", c.name, err, c.want)
		}
	}
	if err := atExpectedHead(target, target.prHead, "feature/x", "open"); err != nil {
		t.Errorf("the expected pull request was refused: %v", err)
	}
	if err := atExpectedHead(reviewTarget{pr: 7}, "anything", "any", "closed"); err != nil {
		t.Errorf("a caller expecting nothing refused a pull request: %v", err)
	}
}
