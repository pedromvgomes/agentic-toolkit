package cli

import (
	"context"
	"fmt"
	"strings"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/backlog"
	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
)

// issueLabelStore is the backlog.StateStore the command layer hands SetState:
// reads through the token's read client, label writes through the label
// client, and nothing else.
type issueLabelStore struct {
	reader *githubapp.ReadClient
	writer *githubapp.LabelClient
}

func (s issueLabelStore) ReadItemLabels(ctx context.Context, number int) ([]string, error) {
	issue, err := s.reader.ReadIssue(ctx, number)
	if err != nil {
		return nil, err
	}
	return issue.Labels, nil
}

func (s issueLabelStore) AddLabel(ctx context.Context, number int, label string) error {
	return s.writer.AddLabelToIssue(ctx, number, label)
}

func (s issueLabelStore) RemoveLabel(ctx context.Context, number int, label string) error {
	return s.writer.RemoveLabelFromIssue(ctx, number, label)
}

const (
	backlogStateSummary = "Move a backlog item to a state label, taking its session labels off"
	backlogStateLong    = "Moves one item to a state (ADR 0034). It reads the item's labels, removes\n" +
		"agtk:queued, adds the target when the item does not carry it, then removes\n" +
		"agtk:in-progress and agtk:in-review, except the target. A target that\n" +
		"cannot be added leaves those two on, because a detailed item with no state\n" +
		"label reads as ready to queue (ADR 0064). A move to agtk:in-progress also\n" +
		"removes agtk:blocked, agtk:built, agtk:failed and agtk:needs-human; any\n" +
		"other move leaves those on. --to is one of agtk:in-progress, agtk:built,\n" +
		"agtk:in-review, agtk:failed, agtk:needs-human or agtk:needs-info, or\n" +
		"`none`, which removes and adds nothing more.\n" +
		"\n" +
		"agtk:queued is never a target and is never applied: the trust check\n" +
		"judges who queued an item (ADR 0028). Removing it is what keeps the\n" +
		"Factory from dispatching the item again.\n" +
		"\n" +
		"It writes with the token in GH_TOKEN, then GITHUB_TOKEN, then gh's login\n" +
		"for github.com, never as an App registration. A label it cannot write is\n" +
		"recorded, and the command exits non-zero. Each change is one line on\n" +
		"stdout, `removed <label>` or `added <label>`; each failure is a line on\n" +
		"stderr. An item that still carries agtk:queued, or ends with no state\n" +
		"label, is named on stderr. With\n" +
		"--json, stdout is {\"number\",\"to\",\"added\",\"removed\",\"failed\",\n" +
		"\"still_queued\",\"no_state_label\"}."
	backlogStateToUsage   = "the state to move the item to: a state label, or none"
	backlogStateJSONUsage = "emit what was written as JSON on stdout"

	backlogClosesSummary = "Name the issues a pull request for a backlog item closes when it merges"
	backlogClosesLong    = "Prints one `Closes #N` line for the item, then for its Feature when the\n" +
		"item is the Feature's last open sub-issue, then for that Feature's\n" +
		"Initiative when the Feature is the Initiative's last open sub-issue. A\n" +
		"stub still waiting is an open sub-issue, so the slice before it is never\n" +
		"the last. It only reads, with the token in GH_TOKEN, then GITHUB_TOKEN,\n" +
		"then gh's login for github.com. With --json, stdout is\n" +
		"{\"number\",\"feature\",\"initiative\",\"closes\"}."
	backlogClosesJSONUsage = "emit the answer as JSON on stdout"
)

func newBacklogStateSpec(seam clientSeam) *spec.Command {
	to := spec.StringFlag("to", backlogStateToUsage)
	jsonOut := spec.BoolFlag("json", backlogStateJSONUsage)
	return &spec.Command{
		Name:        "state",
		Summary:     backlogStateSummary,
		Description: synopsis("agtk backlog state owner/repo#N --to <label|none>", backlogStateLong),
		Args:        spec.ExactArgs(1),
		Flags:       []spec.Flag{to, jsonOut},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			if err := requiredFlag(inv, to, "<label|none>"); err != nil {
				return err
			}
			return runBacklogState(ctx, invocationEnv(inv), seam, inv.Args[0], to.Get(inv), jsonOut.Get(inv))
		},
	}
}

func runBacklogState(ctx context.Context, env *Env, seam clientSeam, ref, to string, jsonOut bool) error {
	repo, number, err := parseBacklogItem(ref)
	if err != nil {
		return err
	}
	if !backlog.ValidState(to) {
		return fmt.Errorf("--to %q is not a state: want agtk:in-progress, agtk:built, agtk:in-review, agtk:failed, agtk:needs-human, agtk:needs-info or none", to)
	}
	token, _, err := backlogToken(seam, repo, "write the labels of", "write its labels")
	if err != nil {
		return err
	}
	reader, err := githubapp.NewReadClient(token, repo, seam.options()...)
	if err != nil {
		return err
	}
	writer, err := githubapp.NewLabelClient(token, repo, seam.options()...)
	if err != nil {
		return err
	}
	res, setErr := backlog.SetState(ctx, issueLabelStore{reader: reader, writer: writer}, number, to)
	if jsonOut {
		if err := writeJSON(env, res); err != nil {
			return err
		}
	} else {
		for _, l := range res.Removed {
			fmt.Fprintf(env.Stdout, "removed %s\n", l)
		}
		for _, l := range res.Added {
			fmt.Fprintf(env.Stdout, "added %s\n", l)
		}
	}
	for _, f := range res.Failed {
		fmt.Fprintf(env.Stderr, "could not %s %s: %q\n", f.Op, f.Label, f.Error)
	}
	if res.StillQueued {
		fmt.Fprintf(env.Stderr, "%s#%d STILL CARRIES agtk:queued: the Factory dispatches it again until a person takes the label off\n", repo, number)
	}
	if res.NoStateLabel {
		fmt.Fprintf(env.Stderr, "%s#%d has no %s and no other state label: a detailed item in that state reads as ready to queue until a person labels it\n", repo, number, to)
	}
	return setErr
}

func newBacklogClosesSpec(seam clientSeam) *spec.Command {
	jsonOut := spec.BoolFlag("json", backlogClosesJSONUsage)
	return &spec.Command{
		Name:        "closes",
		Summary:     backlogClosesSummary,
		Description: synopsis("agtk backlog closes owner/repo#N", backlogClosesLong),
		Args:        spec.ExactArgs(1),
		Flags:       []spec.Flag{jsonOut},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			return runBacklogCloses(ctx, invocationEnv(inv), seam, inv.Args[0], jsonOut.Get(inv))
		},
	}
}

func runBacklogCloses(ctx context.Context, env *Env, seam clientSeam, ref string, jsonOut bool) error {
	repo, number, err := parseBacklogItem(ref)
	if err != nil {
		return err
	}
	reader, variable, err := backlogReader(seam, repo)
	if err != nil {
		return err
	}
	res, err := backlog.Closes(ctx, reader, number)
	if err != nil {
		return fmt.Errorf("work out what %s#%d closes with the token in %s: %w", repo, number, variable, err)
	}
	if jsonOut {
		return writeJSON(env, res)
	}
	var b strings.Builder
	for _, n := range res.Closes {
		fmt.Fprintf(&b, "Closes #%d\n", n)
	}
	_, err = env.Stdout.Write([]byte(b.String()))
	return err
}
