package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/backlog"
	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
	"github.com/pedromvgomes/agentic-toolkit/internal/review"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewgit"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewpost"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewrun"
)

const (
	codeReviewAnswersSummary = "Read the owner's answers on a pull request and apply them to its review loop"
	codeReviewAnswersLong    = "Reads the newest reply starting `agtk: <option>` on each question\n" +
		"`code-review ask` posted, and says what it decides. With --apply it writes\n" +
		"the effect to the pr phase's ledger, so the loop goes on:\n" +
		"\n" +
		"  defer         the finding is its owner's deferral; the next pass removes\n" +
		"                its patches and records it with its issue\n" +
		"  direct <how>  the next pass fixes it as directed, and one more reviews that\n" +
		"  more          the count of the step's refused reports starts again\n" +
		"  cleared       the prompt-injection finding is cleared by its owner\n" +
		"  stop          the loop ends\n" +
		"\n" +
		"defer and direct give the phase the passes they take, never past ten.\n" +
		"\n" +
		"Any account that can push to the repository may answer, except the App. A\n" +
		"reply from another account, or naming an option the question does not offer,\n" +
		"is reported and never applied, and so is an answer to a question the ledger\n" +
		"has moved past. An answer is applied once.\n" +
		"\n" +
		"With no ledger on this machine, the part of it the questions state is rebuilt\n" +
		"from the pull request. A defer, direct or more given before a commit on\n" +
		"the branch may be carried out already: it is reported and not applied, and\n" +
		"answering again has it applied. Merging the base branch in does not count.\n" +
		"Whether agtk:needs-human is still on decides nothing, so an owner may take it\n" +
		"off to say the answer is ready.\n" +
		"\n" +
		"Once no question waits for an answer, --apply takes agtk:needs-human off the\n" +
		"pull request, with the token in GH_TOKEN, GITHUB_TOKEN or gh's login; it\n" +
		"writes nothing else to GitHub. Run it from a checkout of the pull request's\n" +
		"head branch, which the ledger is kept for.\n" +
		"\n" +
		"Exit status: 0 every answer was read, 1 something could not be read or\n" +
		"written, 2 a usage error."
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

// postedQuestion is a question the App posted and what its thread answers.
type postedQuestion struct {
	// on is the thread's index among those read.
	on  int
	ref reviewpost.QuestionRef
	// offered is the options it was posted with; ref holds those offered now.
	offered []string
	thread  githubapp.AnsweredThread
	answer  *reviewpost.Answer
	refused []reviewpost.RefusedReply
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
	git := reviewgit.Repo{Dir: root}
	if branch := git.GitQuiet("symbolic-ref", "--quiet", "--short", "HEAD"); branch != read.pr.HeadRef {
		return fmt.Errorf("%s#%d is on %s, not %s: check out its head branch, which the ledger is kept for", read.slug, number, read.pr.HeadRef, branch)
	}
	threads, err := read.reader.ReadAnsweredThreads(ctx, number)
	if err != nil {
		return fmt.Errorf("read the answers on %s#%d: %w", read.slug, number, err)
	}
	ledger, lost, err := reviewloop.Load(root, "pr")
	if err != nil {
		return err
	}
	defer func() { ledger.Release() }()
	rebuilt := ledger == nil
	if rebuilt {
		posted := readQuestions(ctx, threads, loginOfApp(threads, nil), read.reader, nil)
		asked, unsure, err := liveQuestions(env, git, read.pr, posted)
		if err != nil {
			return err
		}
		if len(asked) == 0 {
			fmt.Fprintf(env.Stdout, "Nothing to apply: this machine has no ledger of the pr phase (%s), and no question on %s#%d is open.\n",
				cmp.Or(lost, "absent"), read.slug, number)
			if err := unreadable(posted); err != nil {
				return err
			}
			if apply && len(posted) > 0 && !unsure && read.pr.HasLabel(backlog.LabelNeedsHuman) {
				return unlabelNeedsHuman(ctx, env, read, seam)
			}
			return nil
		}
		if !git.IsAncestor(read.pr.HeadSHA, "HEAD") {
			return fmt.Errorf("the ledger is not rebuilt: %s, the head of %s#%d, is not in this branch's history: check out the pull request's head",
				ledgerdoc.Prefix(read.pr.HeadSHA, 12), read.slug, number)
		}
		if ledger, err = rebuildLedger(root, asked, git.GitQuiet("merge-base", read.pr.BaseSHA, "HEAD")); err != nil {
			return err
		}
		fmt.Fprintf(env.Stdout, "This machine has no ledger of the pr phase (%s). Rebuilt from %d question(s): the passes taken, the last commit reviewed, "+
			"and each finding asked about with its chain of fixes. Not rebuilt: every other finding and its decision, "+
			"what a refused report had settled, and a cap the owner raised.\n", cmp.Or(lost, "absent"), len(asked))
	}
	asking, err := askingOf(ledger)
	if err != nil {
		return err
	}
	posted := readQuestions(ctx, threads, loginOfApp(threads, asking.known), read.reader, asking.offers())
	if rebuilt {
		// What the ledger was not rebuilt from is reported already.
		open := asking.open(posted)
		posted = slices.DeleteFunc(posted, func(q postedQuestion) bool { on, ok := open[dueKey(q.ref)]; return !ok || on.on != q.on })
	}
	return applyAnswers(ctx, env, ledger, asking, posted, apply, read, seam)
}

// applyAnswers says what each question's thread decides and, when apply is set,
// writes it to ledger.
func applyAnswers(ctx context.Context, env *Env, ledger *reviewloop.Ledger, asking asking, asked []postedQuestion, apply bool,
	read unanchoredRead, seam clientSeam) error {
	open, before := asking.open(asked), map[string]reviewloop.Answer{}
	for _, a := range ledger.Answers() {
		before[a.Question] = a
	}
	verb := map[bool]string{true: "applied", false: "would apply"}[apply]
	settled, waiting, stop := 0, 0, false
	for _, q := range asked {
		if a, ok := before[q.ref.ID]; ok {
			settled++
			fmt.Fprintf(env.Stdout, "already applied: %s %s, by %s: %s\n", q.ref.ID, a.Option, a.By, a.URL)
			if q.answer != nil && q.answer.Reply.URL != a.URL {
				fmt.Fprintf(env.Stdout, "not applied: %s: the question is answered, and a later reply changes nothing: %s\n", q.ref.ID, q.answer.Reply.URL)
			}
			continue
		}
		if on, ok := open[dueKey(q.ref)]; !ok || on.on != q.on {
			if q.answer != nil {
				fmt.Fprintf(env.Stdout, "not applied: %s %s: the loop has moved past this question: %s\n", q.ref.ID, q.answer.Option, q.answer.Reply.URL)
			}
			continue
		}
		for _, r := range q.refused {
			fmt.Fprintf(env.Stdout, "refused: %s: %s: %s\n", q.ref.ID, r.Reason, r.Reply.URL)
		}
		if q.thread.Truncated {
			fmt.Fprintf(env.Stdout, "refused: %s: its thread holds more than the %d comments that are read, so the newest answer is not known; delete some of them\n",
				q.ref.ID, githubapp.CommentsPerThread)
			waiting++
			continue
		}
		if q.answer == nil {
			fmt.Fprintf(env.Stdout, "no answer yet: %s\n", q.ref.ID)
			waiting++
			continue
		}
		a := q.answer
		if err := ledger.ApplyAnswer(reviewloop.Answer{Question: q.ref.ID, Option: a.Option, Finding: q.ref.Finding, Step: q.ref.Step,
			How: a.How, By: a.Reply.Author, URL: a.Reply.URL, At: a.Reply.CreatedAt}); err != nil {
			return err
		}
		settled++
		stop = stop || a.Option == reviewpost.OptionStop
		how := ""
		if a.How != "" {
			how = " " + reviewpost.QuoteAnswer(a.How)
		}
		fmt.Fprintf(env.Stdout, "%s: %s %s%s, by %s at %s: %s\n", verb, q.ref.ID, a.Option, how, a.Reply.Author, a.Reply.CreatedAt, a.Reply.URL)
	}
	if settled+waiting == 0 {
		fmt.Fprintln(env.Stdout, "Nothing to apply: the loop waits for no answer on this pull request.")
	}
	if stop {
		fmt.Fprintf(env.Stdout, "The owner stops the loop. Its backlog item, if it has one, is to be labelled %s; the pull request stays open.\n", backlog.LabelFailed)
	}
	if !apply {
		return unreadable(asked)
	}
	if err := ledger.Save(); err != nil {
		return fmt.Errorf("no answer was applied: %w", err)
	}
	// A question the loop moved past waits for nobody either.
	past := len(asked) > 0 && len(asking.questions) == 0 && read.pr.HasLabel(backlog.LabelNeedsHuman)
	if (settled > 0 || past) && waiting == 0 {
		if err := unlabelNeedsHuman(ctx, env, read, seam); err != nil {
			return err
		}
	}
	return unreadable(asked)
}

// dueKey is what a posted question and the ledger's are matched by: a finding by
// itself, whichever pass asked, and a rejected step by its question.
func dueKey(q reviewpost.QuestionRef) string { return cmp.Or(q.Finding, q.ID) }

// unreadable is the first permission that could not be read, once everything
// that could be judged was.
func unreadable(asked []postedQuestion) error {
	for _, q := range asked {
		if err := q.unreadable(); err != nil {
			return fmt.Errorf("an answer to %s was not judged: %w", q.ref.ID, err)
		}
	}
	return nil
}

// unreadable is why who wrote a reply on q's thread could not be judged, and nil
// when everyone was.
func (q postedQuestion) unreadable() error {
	for _, r := range q.refused {
		if r.Unreadable != nil {
			return r.Unreadable
		}
	}
	return nil
}

// loginOfApp is the review App's login as threads give it, for a reader no
// ByViewer speaks for, and "" when it cannot be told.
//
// known is what the ledger's findings and questions are named by, and the App is
// the App's account that posted one of them. With no ledger known is nil, and it
// is the one App's account that posts findings here: two such accounts leave
// nothing to choose between them by.
func loginOfApp(threads []githubapp.AnsweredThread, known map[string]bool) string {
	app := ""
	for _, t := range threads {
		_, fp, ok := reviewrun.ParseFingerprintMarker(t.Body)
		if q, asks := reviewpost.ParseQuestionMarker(t.Body); asks && !ok {
			fp, ok = q.ID, known != nil
		}
		switch {
		case t.ByViewer:
			return t.RootAuthor
		case !ok || !t.RootBot:
		case known[fp]:
			return t.RootAuthor
		case known != nil:
		case app != "" && !githubapp.SameLogin(app, t.RootAuthor):
			return ""
		default:
			app = t.RootAuthor
		}
	}
	return app
}

// readQuestions is every question the App posted with what its thread answers. A
// marker anybody else wrote asks nothing.
//
// offers is the options of each question the ledger asks. They replace the ones
// its thread was posted with, which a later pass can have left no room for.
func readQuestions(ctx context.Context, threads []githubapp.AnsweredThread, app string, perms reviewpost.PermissionReader, offers map[string][]string) []postedQuestion {
	var out []postedQuestion
	for i, t := range threads {
		ref, ok := reviewpost.ParseQuestionMarker(t.Body)
		if !ok || !reviewpost.AskedByApp(t, app) {
			continue
		}
		q := postedQuestion{on: i, ref: ref, offered: ref.Options, thread: t}
		if now, ok := offers[dueKey(ref)]; ok {
			q.ref.Options = now
		}
		q.answer, q.refused = reviewpost.ReadAnswer(ctx, q.ref, t, app, perms)
		out = append(out, q)
	}
	return out
}

// liveQuestions is the questions of asked the loop still waits on, on a machine
// with no ledger to say. It prints why each other answer is not applied.
//
// They are the newest ledger's, which is the one that asked last: an answer given
// under one before it was carried out then or never will be. None is live when
// commits that ledger recorded have left the branch, as the loop starts over then.
//
// Another machine may have applied an answer and left no ledger here. A question
// asked again since is over. So is a deferral, a direction or another try once a
// commit landed after it, which only an account that can push makes, and which
// carrying one out does unless there was nothing to change. The commit may be
// another one, so the answer is reported, and answering again is newer than it.
// The label decides nothing: its owner takes it off to say that an answer is
// ready. Applying a clearance or a stop again changes nothing, so those always
// stand.
//
// unsure is that an answer was reported because it may be carried out already, so
// its question may still wait.
func liveQuestions(env *Env, git reviewgit.Repo, pr githubapp.PullRequest, asked []postedQuestion) (live []postedQuestion, unsure bool, err error) {
	var last postedQuestion
	for _, q := range asked {
		if reviewpost.AskedAfter(q.ref, q.thread, last.ref, last.thread) {
			last = q
		}
	}
	// A checkout that is behind the pull request or holds part of its history does
	// not show that, and Rebuild refuses it.
	rewritten := last.ref.Recorded != "" && !git.IsAncestor(last.ref.Recorded, "HEAD") &&
		git.IsAncestor(pr.HeadSHA, "HEAD") && git.GitQuiet("rev-parse", "--is-shallow-repository") == "false"
	for _, q := range asked {
		over := ""
		switch {
		case rewritten || q.ref.Ledger != last.ref.Ledger:
			over = "it was asked before the branch's history was rewritten and the loop started over"
		case slices.ContainsFunc(asked, func(o postedQuestion) bool { return supersedes(o, q) }):
			over = "the loop has asked again since"
		case q.answer == nil && q.thread.Resolved:
			continue
		case q.answer == nil || q.answer.Option == reviewpost.OptionStop || q.answer.Option == reviewpost.OptionCleared:
		case q.ref.Head == pr.HeadSHA:
		default:
			landed, err := landedSince(git, pr, q.answer.Reply.CreatedAt)
			if err != nil {
				return nil, false, fmt.Errorf("whether the answer to %s was carried out is not known: check out the pull request's head, with its whole history and its base's: %w", q.ref.ID, err) // [lydite:exclude_from_mutation][the caller reads unsure only when err is nil]
			}
			if landed {
				unsure = true
				over = "a commit landed on the branch after it, so it may be carried out already; to have it applied, answer again"
			}
		}
		if over == "" {
			live = append(live, q)
			continue
		}
		if q.answer != nil {
			fmt.Fprintf(env.Stdout, "not applied: %s %s: %s: %s\n", q.ref.ID, q.answer.Option, over, q.answer.Reply.URL)
		}
	}
	return live, unsure, nil
}

// landedSince reports whether the newest commit of the pull request is no older
// than at. A merge is none of its own, and neither is what one brought in from the
// base branch.
//
// at is GitHub's clock and a commit's time its committer's. A committer's clock
// running fast has an answer given that soon after a push reported, and one
// running slow has an answer carried out that soon after it was given applied
// again.
func landedSince(git reviewgit.Repo, pr githubapp.PullRequest, at string) (bool, error) {
	answered, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return false, fmt.Errorf("read when it was given: %w", err)
	}
	newest, err := git.Git("log", "-1", "--no-merges", "--format=%ct", pr.HeadSHA, "^"+pr.BaseSHA)
	if err != nil || newest == "" {
		return false, err
	}
	landed, err := strconv.ParseInt(newest, 10, 64)
	return landed >= answered.Unix(), err
}

// supersedes reports whether other was asked after asked about the same finding,
// or, for a rejected step, after the phase moved on from it. Only the time orders
// them: a ledger begun anew counts its passes from 1 again. A finding's question
// posted beside a step's holds the same count of passes, and is no later one.
func supersedes(other, asked postedQuestion) bool {
	o, q := other.ref, asked.ref
	if q.Finding != "" {
		return o.Finding == q.Finding && reviewpost.AskedAfter(o, other.thread, q, asked.thread)
	}
	return other.thread.CreatedAt > asked.thread.CreatedAt && (o.Passes != q.Passes || o.Finding == "" && o.ID != q.ID)
}

// rebuildLedger puts back the part of the pr phase's ledger the questions state.
func rebuildLedger(root string, live []postedQuestion, originBase string) (*reviewloop.Ledger, error) {
	var asked []reviewloop.Asked
	for _, q := range live {
		a := reviewloop.Asked{ID: q.ref.ID, Ledger: q.ref.Ledger, Finding: q.ref.Finding, Path: q.thread.Path, Injection: q.ref.About == reviewpost.AskInjection,
			Step: q.ref.Step, RejectedAt: q.ref.ID[strings.LastIndex(q.ref.ID, ".")+1:], Pass: q.ref.Pass, Passes: q.ref.Passes,
			Reviewed: q.ref.Reviewed, Recorded: q.ref.Recorded, Redesigned: q.ref.Redesigned, Redesign: q.ref.Redesign}
		for _, l := range q.ref.Chain {
			a.Chain = append(a.Chain, reviewloop.AskedFix(l))
		}
		asked = append(asked, a)
	}
	ledger, err := reviewloop.Rebuild(root, asked, originBase)
	var refusal *ledgerdoc.Refusal
	if errors.As(err, &refusal) {
		return nil, fmt.Errorf("the ledger is not rebuilt: %w", err)
	}
	return ledger, err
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
