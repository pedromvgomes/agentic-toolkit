//go:build unix

package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewrun"
)

// A second run on the same branch and phase, started while the first is
// reviewing, is refused before it reviews: one panel runs, and the first run
// records its review.
func TestLoopRunRefusesASecondRunWhileTheFirstIsReviewing(t *testing.T) {
	work, _, _ := loopRepo(t, "feature/x")
	localChange(t, work)
	second := &cannedEngine{review: reviewFor(true)}
	var secondStderr string
	var secondErr error
	first := &cannedEngine{review: reviewFor(true)}
	engine := func(ctx context.Context, opts reviewrun.Options) (*reviewrun.Review, error) {
		_, secondStderr, secondErr = loopRunIn(t, work, loopRunArgs{}, clientSeam{}, second.run)
		return first.run(ctx, opts)
	}

	_, stderr, err := loopRunIn(t, work, loopRunArgs{}, clientSeam{}, engine)
	if err != nil || !strings.HasSuffix(stderr, "agtk: loop run: pass 1 of 5, review recorded\n") {
		t.Fatalf("the first run did not record its review: %v\n%s", err, stderr)
	}
	wantRefused(t, "a run started while another reviews", secondErr, secondStderr, "a review of this pass is already running")
	if len(second.calls) != 0 {
		t.Errorf("the refused run ran a panel: %+v", second.calls)
	}
	if len(first.calls) != 1 {
		t.Errorf("the first run's panel ran %d times, want 1", len(first.calls))
	}
	if openReview(t, work, "local") == nil {
		t.Error("the first run's review is not in the pass")
	}
}
