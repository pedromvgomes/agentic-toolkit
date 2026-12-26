package cli

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/backlog"
	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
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

// stackReader is the backlog.StackReader the command layer hands DecideStack: a
// token's read client, and what the review loops' state says.
type stackReader struct{ *githubapp.ReadClient }

func (r stackReader) HasStandingInjection(ctx context.Context, branch string) (bool, error) {
	data, found, err := readLoopState(ctx, r.ReadClient, branch)
	if !found || err != nil {
		return false, err
	}
	standing, err := reviewloop.ParseInjections(data, branch)
	return len(standing) > 0, err
}

const (
	backlogStateSummary = "Move a backlog item to a state label, taking its session labels off"
	backlogStateLong    = "Moves one item to a state (ADR 0034). It reads the item's labels, removes\n" +
		"agtk:queued, adds the target when the item does not carry it, then removes\n" +
		"agtk:in-progress and agtk:in-review, except the target. A target that\n" +
		"cannot be added leaves those two on, because a detailed item with no state\n" +
		"label reads as ready to queue (ADR 0064). A move to agtk:in-progress also\n" +
		"removes agtk:blocked, agtk:built, agtk:failed and agtk:needs-human. A move\n" +
		"to agtk:failed, agtk:needs-human or agtk:needs-info also removes\n" +
		"agtk:built. No other move takes those off. --to is one of\n" +
		"agtk:in-progress, agtk:built, agtk:in-review, agtk:failed,\n" +
		"agtk:needs-human or agtk:needs-info, or\n" +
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
		"{\"number\",\"feature\",\"initiative\",\"closes\"}.\n" +
		"\n" +
		"--stack-on names the pull request the item's own goes on top of. An open\n" +
		"sub-issue of the Feature whose pull request is that one, or below it in\n" +
		"its stack, then does not keep the Feature open. Its pull request is\n" +
		"recognised as `agtk backlog stack` does. A pull request or a stack that\n" +
		"cannot be read or built on is an error."
	backlogClosesJSONUsage    = "emit the answer as JSON on stdout"
	backlogClosesStackOnUsage = "the number of the pull request this item's own goes on top of"

	backlogStackSummary = "Decide whether a backlog item may build on another item's pull request, and on which branch"
	backlogStackLong    = "Reads the item, its predecessors, the pull request --stack-on names and\n" +
		"that pull request's stack, and writes nothing (ADR 0069). The item may\n" +
		"build on it when each predecessor is closed as completed or has its own\n" +
		"pull request at or below the named one, merged or still open. When the\n" +
		"named one has merged, only merged ones count. When it is in no stack, only\n" +
		"that pull request counts.\n" +
		"\n" +
		"An item's pull request is recognised by its branch,\n" +
		"feat/backlog-<number>-<name>, and never by its title or body. A\n" +
		"predecessor in another repository never matches one.\n" +
		"\n" +
		"It refuses while a suspected prompt injection stands on an open pull\n" +
		"request it would build on, until the owner answers `agtk: cleared` on the\n" +
		"question about it. It reads that from the review loops' state on the\n" +
		"repository's agtk-state branch. A pull request not reviewed yet, a failing\n" +
		"check, another question of the loop and a label refuse nothing.\n" +
		"\n" +
		"It reads with the token in GH_TOKEN, then GITHUB_TOKEN, then gh's login\n" +
		"for github.com, never as an App registration. The token needs read access\n" +
		"to contents, where the loops' state is.\n" +
		"\n" +
		"Allowed, it exits 0 and prints one `<field> <value>` line for each of:\n" +
		"number and stack_on, the item and the pull request; stack_on_state, open\n" +
		"or merged; base, the branch to build on; lands_on, the branch the stack\n" +
		"lands on; stack, the stack's number or 0; above, the pull requests above\n" +
		"the named one from the bottom up, `[]` when there are none. With --json,\n" +
		"stdout is one object with those fields.\n" +
		"\n" +
		"Refused, it exits 1 and stderr names the reason and what was found: fork,\n" +
		"closed (without merging), predecessor-not-in-stack, suspected-injection,\n" +
		"or could-not-determine when a read failed or GitHub's answers do not fit\n" +
		"together. With --json, stdout also carries the refusal as\n" +
		"{\"repo\",\"number\",\"stack_on\",\"kind\",\"reason\",\"message\"}, where kind is\n" +
		"\"not-trusted\" or \"could-not-determine\", and predecessor-not-in-stack adds\n" +
		"\"predecessors\", the numbers of the ones that refuse the item, and\n" +
		"suspected-injection adds \"pull_requests\", the numbers of those it stands on."
	backlogStackStackOnUsage = "the number of the pull request to build on"
	backlogStackJSONUsage    = "emit the answer, allowed or refused, as JSON on stdout"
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
	stackOn := spec.StringFlag("stack-on", backlogClosesStackOnUsage)
	jsonOut := spec.BoolFlag("json", backlogClosesJSONUsage)
	return &spec.Command{
		Name:        "closes",
		Summary:     backlogClosesSummary,
		Description: synopsis("agtk backlog closes owner/repo#N [--stack-on <PR>]", backlogClosesLong),
		Args:        spec.ExactArgs(1),
		Flags:       []spec.Flag{stackOn, jsonOut},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			below := 0
			// An empty value is an unset variable in the caller's shell, and
			// must not read as a run that named no pull request.
			if stackOn.IsSet(inv) {
				var err error
				if below, err = parseStackOn(stackOn.Get(inv)); err != nil {
					return err
				}
			}
			return runBacklogCloses(ctx, invocationEnv(inv), seam, inv.Args[0], below, jsonOut.Get(inv))
		},
	}
}

// parseStackOn reads the number of a pull request, written in plain decimal.
func parseStackOn(s string) (int, error) {
	number, err := strconv.Atoi(s)
	if err != nil || !backlogNumRE.MatchString(s) {
		return 0, &flagUsageError{msg: fmt.Sprintf("--stack-on %q is not a pull request number: want a positive integer", s)}
	}
	return number, nil
}

// runBacklogCloses prints what the item's pull request closes. stackOn is the
// pull request it goes on top of, 0 when there is none.
func runBacklogCloses(ctx context.Context, env *Env, seam clientSeam, ref string, stackOn int, jsonOut bool) error {
	repo, number, err := parseBacklogItem(ref)
	if err != nil {
		return err
	}
	reader, variable, err := backlogReader(seam, repo)
	if err != nil {
		return err
	}
	var res backlog.ClosesResult
	if stackOn == 0 {
		res, err = backlog.Closes(ctx, reader, number)
	} else {
		res, err = backlog.ClosesOnStack(ctx, reader, repo, number, stackOn)
	}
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

// backlogStackRefusedJSON is stack's answer for an item that may not build on
// the pull request.
type backlogStackRefusedJSON struct {
	Repo         string              `json:"repo"`
	Number       int                 `json:"number"`
	StackOn      int                 `json:"stack_on"`
	Kind         backlog.Kind        `json:"kind"`
	Reason       backlog.StackReason `json:"reason"`
	Message      string              `json:"message"`
	Predecessors []int               `json:"predecessors,omitempty"`
	PullRequests []int               `json:"pull_requests,omitempty"`
}

func newBacklogStackSpec(seam clientSeam) *spec.Command {
	stackOn := spec.StringFlag("stack-on", backlogStackStackOnUsage)
	jsonOut := spec.BoolFlag("json", backlogStackJSONUsage)
	return &spec.Command{
		Name:        "stack",
		Summary:     backlogStackSummary,
		Description: synopsis("agtk backlog stack owner/repo#N --stack-on <PR>", backlogStackLong),
		Args:        spec.ExactArgs(1),
		Flags:       []spec.Flag{stackOn, jsonOut},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			if err := requiredFlag(inv, stackOn, "<PR>"); err != nil {
				return err
			}
			below, err := parseStackOn(stackOn.Get(inv))
			if err != nil {
				return err
			}
			return runBacklogStack(ctx, invocationEnv(inv), seam, inv.Args[0], below, jsonOut.Get(inv))
		},
	}
}

func runBacklogStack(ctx context.Context, env *Env, seam clientSeam, ref string, stackOn int, jsonOut bool) error {
	repo, number, err := parseBacklogItem(ref)
	if err != nil {
		return err
	}
	reader, _, err := backlogReader(seam, repo)
	if err != nil {
		return err
	}
	res, refusal := backlog.DecideStack(ctx, stackReader{reader}, repo, number, stackOn)
	if refusal != nil {
		if jsonOut {
			if err := writeJSON(env, backlogStackRefusedJSON{
				Repo: repo, Number: number, StackOn: stackOn, Kind: refusal.Reason.Kind(),
				Reason: refusal.Reason, Message: refusal.Message, Predecessors: refusal.Predecessors, PullRequests: refusal.PullRequests,
			}); err != nil {
				return err
			}
		}
		verdict := "may not build on"
		if refusal.Reason == backlog.StackUndetermined {
			verdict = "could not determine whether it may build on"
		}
		return fmt.Errorf("%s#%d: %s #%d (%s): %q", repo, number, verdict, stackOn, refusal.Reason, refusal.Message)
	}
	if jsonOut {
		return writeJSON(env, res)
	}
	_, err = fmt.Fprintf(env.Stdout, "number %d\nstack_on %d\nstack_on_state %s\nbase %s\nlands_on %s\nstack %d\nabove %v\n",
		res.Number, res.StackOn, res.StackOnState, res.Base, res.LandsOn, res.Stack, res.Above)
	return err
}
