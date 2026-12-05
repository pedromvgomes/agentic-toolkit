package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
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
		"each of agtk:queued, agtk:in-progress and agtk:in-review the item carries\n" +
		"except the target, in that order, then adds the target when the item does\n" +
		"not carry it. --to is one of agtk:in-progress, agtk:in-review,\n" +
		"agtk:failed, agtk:needs-human or agtk:needs-info, or `none`, which removes\n" +
		"and adds nothing more.\n" +
		"\n" +
		"agtk:queued is never a target and is never applied: the trust check\n" +
		"judges who queued an item (ADR 0028). Removing it is what keeps the\n" +
		"Factory from dispatching the item again.\n" +
		"\n" +
		"It writes with the token in GH_TOKEN, then GITHUB_TOKEN, then gh's login\n" +
		"for github.com, never as an App registration. A label it cannot write is\n" +
		"recorded and the rest are still attempted. Each change is one line on\n" +
		"stdout, `removed <label>` or `added <label>`; each failure is a line on\n" +
		"stderr, and the command exits non-zero. An item that still carries\n" +
		"agtk:queued, or ends with no state label, is named on stderr. With\n" +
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
		Description: backlogStateLong,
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

func newBacklogStateCmd(env *Env, seam clientSeam) *cobra.Command {
	var (
		to      string
		jsonOut bool
	)
	cmd := &cobra.Command{
		Use:   "state owner/repo#N --to <label|none>",
		Short: backlogStateSummary,
		Long:  backlogStateLong,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runBacklogState(cmd.Context(), env, seam, args[0], to, jsonOut)
		},
	}
	cmd.Flags().StringVar(&to, "to", "", backlogStateToUsage)
	cmd.Flags().BoolVar(&jsonOut, "json", false, backlogStateJSONUsage)
	_ = cmd.MarkFlagRequired("to")
	return cmd
}

func runBacklogState(ctx context.Context, env *Env, seam clientSeam, ref, to string, jsonOut bool) error {
	repo, number, err := parseBacklogItem(ref)
	if err != nil {
		return err
	}
	if !backlog.ValidState(to) {
		return fmt.Errorf("--to %q is not a state: want agtk:in-progress, agtk:in-review, agtk:failed, agtk:needs-human, agtk:needs-info or none", to)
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
		fmt.Fprintf(env.Stderr, "%s#%d has no %s: it waits for a person\n", repo, number, to)
	}
	return setErr
}

func newBacklogClosesSpec(seam clientSeam) *spec.Command {
	jsonOut := spec.BoolFlag("json", backlogClosesJSONUsage)
	return &spec.Command{
		Name:        "closes",
		Summary:     backlogClosesSummary,
		Description: backlogClosesLong,
		Args:        spec.ExactArgs(1),
		Flags:       []spec.Flag{jsonOut},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			return runBacklogCloses(ctx, invocationEnv(inv), seam, inv.Args[0], jsonOut.Get(inv))
		},
	}
}

func newBacklogClosesCmd(env *Env, seam clientSeam) *cobra.Command {
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "closes owner/repo#N",
		Short: backlogClosesSummary,
		Long:  backlogClosesLong,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runBacklogCloses(cmd.Context(), env, seam, args[0], jsonOut)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, backlogClosesJSONUsage)
	return cmd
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
