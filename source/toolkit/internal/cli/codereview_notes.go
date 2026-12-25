package cli

import (
	"context"
	"fmt"
	"strings"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/review"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewrun"
)

const (
	codeReviewNotesSummary = "Print the review notes a repository is reviewed against"
	codeReviewNotesLong    = "Prints every review note at --ref as Markdown, with everything each includes:\n" +
		"the ones its stacks carry first, then the repo's own. Each is headed by where\n" +
		"it came from and the paths it applies to.\n" +
		"\n" +
		"A review of a change gets only the notes that apply to the paths it touches.\n" +
		"This prints all of them, for a reader with no change to match them against.\n" +
		"They are read the way a review reads them: from git at --ref, with remote\n" +
		"stacks at the pins of that ref's lockfile, from the source cache only.\n" +
		"Nothing is printed when the repository has no notes."
)

func newCodeReviewNotesSpec() *spec.Command {
	ref := spec.StringFlag("ref", "commit the notes are read at", spec.Default("HEAD"))
	return &spec.Command{
		Name:        "notes",
		Summary:     codeReviewNotesSummary,
		Description: codeReviewNotesLong,
		Flags:       []spec.Flag{ref},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			return runCodeReviewNotes(invocationEnv(inv), ref.Get(inv))
		},
	}
}

func runCodeReviewNotes(env *Env, ref string) error {
	root, err := review.RepoRoot(env.WorkDir)
	if err != nil {
		return fmt.Errorf("locate the repository: %w", err)
	}
	commit, err := commitOf(root, ref)
	if err != nil {
		return err
	}
	stackNotes, warnings, err := stackNotesAndWarningsAtBase(root, commit)
	if err != nil {
		return err
	}
	printStackNoteWarnings(env, warnings)
	notes, missing, err := reviewrun.AllNotes(root, commit, stackNotes)
	if err != nil {
		return err
	}
	for _, m := range missing {
		fmt.Fprintf(env.Stderr, "warning: %s does not hold %s\n", ref, m)
	}
	for _, n := range notes {
		scope := "every path"
		if len(n.Paths) > 0 {
			scope = strings.Join(n.Paths, ", ")
		}
		fmt.Fprintf(env.Stdout, "# %s\n\nApplies to: %s\n\n%s\n\n", n.Path, scope, strings.TrimSpace(n.Body))
		for _, inc := range n.Includes {
			fmt.Fprintf(env.Stdout, "## Included: %s\n\n%s\n\n", inc.Path, strings.TrimSpace(inc.Body))
		}
	}
	return nil
}
