package cli

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/backlog"
	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
	"github.com/pedromvgomes/agentic-toolkit/internal/review"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewgit"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewpost"
)

const (
	codeReviewAnswersSummary = "Read the owner's answers on a pull request and apply them to its review loop"
	codeReviewAnswersLong    = "Reads the newest reply starting `agtk: <option>` on the thread of each question\n" +
		"`code-review ask` posted, and says what it decides. With --apply it writes\n" +
		"the effect to the pr phase's ledger, so the loop goes on:\n" +
		"\n" +
		"  defer         the finding is its owner's deferral; the next pass records\n" +
		"                it with its issue and reverts nothing\n" +
		"  direct <how>  the next pass fixes it as directed, and one more reviews that\n" +
		"  more          the count of the step's refused reports starts again, or a\n" +
		"                phase that reached its cap gets two more passes\n" +
		"  cleared       the prompt-injection finding is cleared by its owner\n" +
		"  stop          the loop ends\n" +
		"\n" +
		"No answer gives the phase more than ten passes.\n" +
		"\n" +
		"Any account that can push to the repository may answer, except the App. A\n" +
		"reply from another account, one whose access could not be read, and one\n" +
		"naming an option the question does not offer are reported and never applied.\n" +
		"The ledger says which threads hold the questions and which of them wait, and\n" +
		"keeps the reply each answer came from, so an answer is applied once.\n" +
		"\n" +
		"Once no question waits for an answer, --apply takes agtk:needs-human off the\n" +
		"pull request, with the token in GH_TOKEN, GITHUB_TOKEN or gh's login; it\n" +
		"writes nothing else to GitHub. The label tells people and is never read. Run\n" +
		"it from a checkout of the pull request's head branch, which the ledger is\n" +
		"kept for.\n" +
		"\n" +
		"Exit status: 0 every answer was read, 1 something could not be read or\n" +
		"written, or there is no ledger, 2 a usage error."
	codeReviewAnswersPRUsage    = "pull request whose owner was asked"
	codeReviewAnswersApplyUsage = "write each answer's effect to the ledger; without it, only say what would be written"
)

func newCodeReviewAnswersSpec(seam clientSeam) *spec.Command {
	number := spec.IntFlag("pr", codeReviewAnswersPRUsage)
	apply := spec.BoolFlag("apply", codeReviewAnswersApplyUsage)
	return &spec.Command{
		Name:        "answers",
		Summary:     codeReviewAnswersSummary,
		Description: codeReviewAnswersLong,
		Flags:       []spec.Flag{number, apply},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			return codeReviewAnswers(ctx, invocationEnv(inv), number.Get(inv), apply.Get(inv), seam)
		},
	}
}

func codeReviewAnswers(ctx context.Context, env *Env, number int, apply bool, seam clientSeam) error {
	if number < 1 {
		return fmt.Errorf("%d is not a pull request number", number)
	}
	root, err := review.RepoRoot(env.WorkDir)
	if err != nil {
		return fmt.Errorf("locate the repository: %w", err)
	}
	read, err := readUnanchored(ctx, root, number, seam)
	if err != nil {
		return err
	}
	if read.pr.State != "open" {
		return fmt.Errorf("%s#%d is %s: no answer was read", read.slug, number, read.pr.State)
	}
	if read.pr.Fork {
		return forkRefused(read.slug, number)
	}
	if branch := (reviewgit.Repo{Dir: root}).GitQuiet("symbolic-ref", "--quiet", "--short", "HEAD"); branch != read.pr.HeadRef {
		return fmt.Errorf("%s#%d is on %s, not %s: check out its head branch, which the ledger is kept for", read.slug, number, read.pr.HeadRef, branch)
	}
	ledger, asking, err := loadAsking(root)
	if err != nil {
		return err
	}
	defer ledger.Release()
	if err := applyAnswers(ctx, env, ledger, asking, apply, read); err != nil || !apply {
		return err
	}
	if err := ledger.Save(); err != nil {
		return fmt.Errorf("no answer was applied: %w", err)
	}
	// What still waits is read off the ledger the answers were applied to, as the next
	// run reads it, so both decide the same about the label.
	left, err := askingOf(ledger)
	if err != nil || left.waits() || !slices.ContainsFunc(ledger.Questions(), labelled) {
		return err
	}
	return unlabelNeedsHuman(ctx, env, read, seam)
}

// labelled reports whether asking q put agtk:needs-human on the pull request, closed
// since or not: a removal that failed is tried again. The offer of more passes never
// labels it.
func labelled(q reviewloop.Question) bool {
	return q.Step != reviewloop.StepCap
}

// applyAnswers says what the thread of each question decides and records it in
// ledger. The caller saves the ledger when the answers are to be applied.
func applyAnswers(ctx context.Context, env *Env, ledger *reviewloop.Ledger, asking asking, apply bool, read unanchoredRead) error {
	before := ledger.Answers()
	for _, a := range before {
		fmt.Fprintf(env.Stdout, "already applied: %s %s, by %s: %s\n", questionName(a.Question, cmp.Or(a.Finding, a.Step)), a.Option, a.By, a.URL)
	}
	if len(asking.questions) == 0 {
		if len(before) == 0 {
			fmt.Fprintln(env.Stdout, "Nothing to apply: the loop waits for no answer on this pull request.")
		}
		return nil
	}
	threads, err := read.reader.ReadCommentThreads(ctx, read.pr.Number)
	if err != nil {
		return fmt.Errorf("read the answers on %s#%d: %w", read.slug, read.pr.Number, err)
	}
	verb := map[bool]string{true: "applied", false: "would apply"}[apply]
	perms := reviewpost.ReadPermissionsOnce(read.reader)
	for _, q := range asking.questions {
		subject := savedQuestion(q).Subject()
		saved, _ := ledger.OpenQuestion(subject)
		n := slices.IndexFunc(threads, func(t githubapp.CommentThread) bool { return t.ID == saved.Thread })
		if n < 0 {
			fmt.Fprintf(env.Stdout, "not asked: %s is on no thread: run `agtk code-review ask --pr %d`\n", subject, read.pr.Number)
			continue
		}
		name := questionName(saved.ID, subject)
		answer, refused := reviewpost.ReadAnswer(ctx, q.Options, threads[n].Replies, saved.Bot, perms)
		for _, r := range refused {
			fmt.Fprintf(env.Stdout, "refused: %s: %s: %s\n", name, r.Reason, r.Reply.URL)
		}
		if answer == nil {
			fmt.Fprintf(env.Stdout, "no answer yet: %s\n", name)
			continue
		}
		reply := answer.Reply
		if err := ledger.ApplyAnswer(reviewloop.Answer{Question: saved.ID, Option: answer.Option, Finding: q.Finding, Step: q.Step,
			How: answer.How, By: reply.Author, URL: reply.URL, At: reply.CreatedAt}); err != nil {
			return err
		}
		how := ""
		if answer.How != "" {
			how = " " + reviewpost.QuoteAnswer(answer.How)
		}
		fmt.Fprintf(env.Stdout, "%s: %s %s%s, by %s at %s: %s\n", verb, name, answer.Option, how, reply.Author, reply.CreatedAt, reply.URL)
		if answer.Option == reviewpost.OptionStop {
			fmt.Fprintf(env.Stdout, "The owner stops the loop. Its backlog item, if it has one, is to be labelled %s; the pull request stays open.\n", backlog.LabelFailed)
			// Its owner ended it, so whatever else was asked waits for nothing.
			return nil
		}
	}
	return nil
}

// unlabelNeedsHuman takes agtk:needs-human off the pull request, with a token:
// the App writes no label. Whatever there was to apply is in the ledger by now,
// so running the command again after a failure only takes the label off.
func unlabelNeedsHuman(ctx context.Context, env *Env, read unanchoredRead, seam clientSeam) error {
	slug, number := read.slug.String(), read.pr.Number
	failed := func(err error) error {
		return fmt.Errorf("no question waits for an answer, and %s is still on %s#%d: %w", backlog.LabelNeedsHuman, slug, number, err)
	}
	token, _, lookupErr := seam.token()
	if token == "" {
		return failed(fmt.Errorf("there is no token to remove it with: set GH_TOKEN or GITHUB_TOKEN, or run `gh auth login`%s", ghLookupNote(lookupErr)))
	}
	writer, err := githubapp.NewLabelClient(token, slug, seam.options()...)
	if err != nil {
		return failed(err)
	}
	if err := writer.RemoveLabelFromIssue(ctx, number, backlog.LabelNeedsHuman); err != nil {
		return failed(err)
	}
	fmt.Fprintf(env.Stdout, "%s is off %s#%d: no question waits for an answer.\n", backlog.LabelNeedsHuman, slug, number)
	return nil
}
