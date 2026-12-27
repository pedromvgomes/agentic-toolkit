package cli

import (
	"os"
	"testing"
	"testing/synctest"

	"github.com/pedromvgomes/agentic-toolkit/internal/config"
	"github.com/pedromvgomes/agentic-toolkit/internal/provider"
)

// A local review and a pull request review both hand the panel the Monitor of
// the session agtk runs inside.
func TestAReviewHandsItsRunsTheSessionItRunsInside(t *testing.T) {
	t.Setenv("AGTK_SESSION_ID", "parent")
	work, baseSHA, headSHA := prRepo(t)
	// Two Monitors are equal only when made at the same time, and time stands
	// still in the bubble.
	synctest.Test(t, func(t *testing.T) {
		want := provider.NewMonitor(os.Getenv, work, config.Default().Usage.CollectorPort)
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
	})
}
