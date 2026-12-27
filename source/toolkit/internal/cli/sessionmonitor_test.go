package cli

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/pedromvgomes/agentic-toolkit/internal/config"
	"github.com/pedromvgomes/agentic-toolkit/internal/provider"
)

// A Monitor places its runs at the time the command started, however long after
// that it is made.
func TestASessionMonitorCarriesTheTimeTheCommandStarted(t *testing.T) {
	t.Setenv("AGTK_SESSION_ID", "parent")
	old := commandStarted
	commandStarted = time.Now().Add(-time.Hour)
	t.Cleanup(func() { commandStarted = old })
	env := &Env{WorkDir: t.TempDir()}
	want := provider.NewMonitor(os.Getenv, env.WorkDir, config.Default().Usage.CollectorPort, commandStarted)
	if got := sessionMonitor(context.Background(), env); got != want {
		t.Errorf("monitor = %+v, want %+v", got, want)
	}
}

// A local review and a pull request review both hand the panel the Monitor of
// the session agtk runs inside.
func TestAReviewHandsItsRunsTheSessionItRunsInside(t *testing.T) {
	t.Setenv("AGTK_SESSION_ID", "parent")
	work, baseSHA, headSHA := prRepo(t)
	want := provider.NewMonitor(os.Getenv, work, config.Default().Usage.CollectorPort, commandStarted)
	if want == (provider.Monitor{}) {
		t.Fatal("the Monitor under a parent session is the zero value")
	}

	pr := &cannedEngine{review: reviewFor(true)}
	seam := clientSeam{dir: registration(t), doer: postingDoer(baseSHA, headSHA, reviewsOf())}
	if _, _, err := reviewWith(t, work, reviewTarget{pr: 7, prNamed: true}, runFlags{}, seam, pr); err != nil {
		t.Fatal(err)
	}
	local := &cannedEngine{review: reviewFor(true)}
	localChange(t, work)
	if _, _, err := reviewWith(t, work, reviewTarget{context: "worktree"}, runFlags{}, clientSeam{}, local); err != nil {
		t.Fatal(err)
	}

	for name, engine := range map[string]*cannedEngine{"pull request": pr, "local": local} {
		if len(engine.calls) != 1 || engine.calls[0].Monitor != want {
			t.Errorf("%s: calls = %d, want one carrying %+v", name, len(engine.calls), want)
		}
	}
}
