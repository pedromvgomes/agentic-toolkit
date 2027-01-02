package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"

	"go.pedromvgomes.dev/agentic-toolkit/backlog"
	"go.pedromvgomes.dev/agentic-toolkit/github"
	"go.pedromvgomes.dev/agentic-toolkit/reviewanswers"
	"go.vipengele.org/cli/spec"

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
		"  more          the count of the step's refused reports starts again\n" +
		"  cleared       the prompt-injection finding is cleared by its owner\n" +
		"  stop          the loop ends\n" +
		"\n" +
		"defer and direct give the phase the passes they take, never past ten.\n" +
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
		"written, or there is no ledger, 2 a usage error. A question waits while the\n" +
		"access of a reply's author, newer than any answer, could not be read. That\n" +
		"exits 1 with the answers to the other questions applied: run it again."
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
	ledger, asking, err := loadAsking(env, root)
	if err != nil {
		return err
	}
	defer ledger.Release()
	waiting, unread, err := applyAnswers(ctx, env, ledger, asking, apply, read)
	if err == nil && apply {
		if err = ledger.Save(); err != nil {
			err = fmt.Errorf("no answer was applied: %w", err)
		}
	}
	if err != nil || !apply || waiting || len(ledger.Questions()) == 0 {
		return errors.Join(err, unread)
	}
	return unlabelNeedsHuman(ctx, env, read, seam)
}

// applyAnswers says what the thread of each question decides, records it in ledger,
// and reports whether a question still waits. unread is the failed reads of a
// permission that leave a question waiting. The caller saves the ledger when the
// answers are to be applied, whatever unread holds.
func applyAnswers(ctx context.Context, env *Env, ledger *reviewloop.Ledger, asking reviewanswers.Asking, apply bool, read unanchoredRead) (waiting bool, unread, err error) {
	before := ledger.Answers()
	for _, a := range before {
		fmt.Fprintf(env.Stdout, "already applied: %s %s, by %s: %s\n", questionName(a.Question, cmp.Or(a.Finding, a.Step)), a.Option, a.By, a.URL)
	}
	if len(asking.Questions) == 0 {
		if len(before) == 0 {
			fmt.Fprintln(env.Stdout, "Nothing to apply: the loop waits for no answer on this pull request.")
		}
		return false, nil, nil
	}
	threads, err := read.reader.ReadCommentThreads(ctx, read.pr.Number)
	if err != nil {
		return waiting, nil, fmt.Errorf("read the answers on %s#%d: %w", read.slug, read.pr.Number, err)
	}
	verb := map[bool]string{true: "applied", false: "would apply"}[apply]
	// What was decided before an error is printed all the same.
	decisions, waiting, err := reviewpost.DecideAnswers(ctx, ledger.Ledger, asking, threads, read.reader)
	for _, d := range decisions {
		printDecision(env, d, verb, read.pr.Number)
		if !waiting {
			continue
		}
		for _, r := range d.Refused {
			if r.Unreadable != nil {
				unread = errors.Join(unread, fmt.Errorf("%s: %s: %w", questionName(d.ID, d.Subject), r.Reason, r.Unreadable))
			}
		}
	}
	return waiting, unread, err
}

// printDecision says what the thread of one question decides.
func printDecision(env *Env, d reviewpost.Decision, verb string, number int) {
	if !d.Asked {
		fmt.Fprintf(env.Stdout, "not asked: %s is on no thread: run `agtk code-review ask --pr %d`\n", d.Subject, number)
		return
	}
	name := questionName(d.ID, d.Subject)
	for _, r := range d.Refused {
		fmt.Fprintf(env.Stdout, "refused: %s: %s: %s\n", name, r.Reason, r.Reply.URL)
	}
	if d.Answer == nil {
		fmt.Fprintf(env.Stdout, "no answer yet: %s\n", name)
		return
	}
	if !d.Recorded {
		return
	}
	how := ""
	if d.Answer.How != "" {
		how = " " + reviewanswers.QuoteAnswer(d.Answer.How)
	}
	reply := d.Answer.Reply
	fmt.Fprintf(env.Stdout, "%s: %s %s%s, by %s at %s: %s\n", verb, name, d.Answer.Option, how, reply.Author, reply.CreatedAt, reply.URL)
	if d.Answer.Option == reviewanswers.OptionStop {
		fmt.Fprintf(env.Stdout, "The owner stops the loop. Its backlog item, if it has one, is to be labelled %s; the pull request stays open.\n", backlog.LabelFailed)
	}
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
	writer := github.NewLabelClient(slug, github.StaticToken(token), seam.options()...)
	if err := writer.RemoveLabelFromIssue(ctx, number, backlog.LabelNeedsHuman); err != nil {
		return failed(err)
	}
	fmt.Fprintf(env.Stdout, "%s is off %s#%d: no question waits for an answer.\n", backlog.LabelNeedsHuman, slug, number)
	return nil
}
