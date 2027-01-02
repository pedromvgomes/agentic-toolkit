package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.pedromvgomes.dev/agentic-toolkit/backlog"
	"go.pedromvgomes.dev/agentic-toolkit/github"
	"go.pedromvgomes.dev/agentic-toolkit/reviewanswers"
	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/relay"
	"github.com/pedromvgomes/agentic-toolkit/internal/review"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewpost"
)

const (
	codeReviewAskSummary = "Ask a pull request's owner what its review loop cannot decide, as the App"
	codeReviewAskLong    = "Reads the pr phase's ledger and posts one comment thread per question only\n" +
		"the owner can answer: a bug whose redesign failed, a bug the last pass left\n" +
		"unfixed, a step the loop rejected, and a standing prompt-injection\n" +
		"finding. Each says what happened, what was tried and the replies that decide\n" +
		"it. Reaching the pass cap is no question, and neither is a review that\n" +
		"reached no verdict.\n" +
		"\n" +
		"The post is not a review: it approves nothing and counts for nothing, and its\n" +
		"open threads hold approval. The pull request is then labelled\n" +
		"agtk:needs-human, with the token in GH_TOKEN, GITHUB_TOKEN or gh's login. The\n" +
		"label tells people; the loop never reads it.\n" +
		"\n" +
		"Each question is saved to the ledger under an id of its own before it is\n" +
		"posted, and its thread once that is found. So the command can be run again\n" +
		"after any failure: it posts only what is on no thread, and first waits for a\n" +
		"relay run that was already handed the question.\n" +
		"\n" +
		"It posts as the App, or through the relay AGTK_CODE_REVIEW_RELAY names on a\n" +
		"machine holding no registration. Run it from a checkout of the pull request's\n" +
		"head branch, which the ledger is kept for.\n" +
		"\n" +
		"Exit status: 0 every question is on the pull request or there is none, 1 a\n" +
		"question or the label could not be written, or there is no ledger to read, 2 a\n" +
		"usage error."
	codeReviewAskPRUsage = "pull request whose owner to ask"
)

func newCodeReviewAskSpec(seam clientSeam) *spec.Command {
	number := spec.IntFlag("pr", codeReviewAskPRUsage)
	return &spec.Command{
		Name:        "ask",
		Summary:     codeReviewAskSummary,
		Description: codeReviewAskLong,
		Flags:       []spec.Flag{number},
		Run: func(ctx context.Context, inv *spec.Invocation) error {
			return codeReviewAsk(ctx, invocationEnv(inv), number.Get(inv), seam)
		},
	}
}

// codeReviewAsk puts every question the pr phase's ledger leaves to the owner on
// a thread of the pull request, then labels it.
func codeReviewAsk(ctx context.Context, env *Env, number int, seam clientSeam) error {
	if number < 1 {
		return fmt.Errorf("%d is not a pull request number", number)
	}
	root, err := review.RepoRoot(env.WorkDir)
	if err != nil {
		return fmt.Errorf("locate the repository: %w", err)
	}
	ledger, asking, err := loadAsking(env, root)
	if err != nil {
		return err
	}
	defer ledger.Release()
	if len(asking.Questions) == 0 {
		if err := ledger.Save(); err != nil {
			return err
		}
		fmt.Fprintf(env.Stdout, "Nothing to ask: the pr phase of %s leaves no decision to its owner.\n", asking.Branch)
		return nil
	}
	t, route, err := resolveToPost(ctx, root, number, runFlags{}, seam)
	if err != nil {
		return err
	}
	if t.pr.State != "open" {
		return fmt.Errorf("%s#%d is %s: nothing was asked", t.slug, number, t.pr.State)
	}
	if t.pr.Fork {
		return forkRefused(t.slug, number)
	}
	if t.pr.HeadRef != asking.Branch {
		return fmt.Errorf("%s#%d is on %s, not %s: check out its head branch, which the ledger is kept for", t.slug, number, t.pr.HeadRef, asking.Branch)
	}
	a := &asker{env: env, t: t, route: route, ledger: ledger, questions: asking.Questions}
	if err := a.ask(ctx); err != nil {
		return err
	}
	return labelNeedsHuman(ctx, env, t, seam)
}

// asker puts the questions of one ledger on their pull request.
type asker struct {
	env       *Env
	t         *pullRequestTarget
	route     *relayRoute
	ledger    *reviewloop.Ledger
	questions []reviewanswers.Question
}

// ask gives every question a thread, posting only those that have none.
//
// Each is in the ledger before it is posted, so a run that died anywhere is
// finished by the next one: the question's thread carries an id that is saved.
func (a *asker) ask(ctx context.Context) error {
	if err := a.save(); err != nil {
		return err
	}
	due, err := a.unposted(ctx)
	if err == nil && a.route != nil {
		due, err = a.afterRelay(ctx, due)
	}
	if err != nil {
		return err
	}
	posts := map[string]bool{}
	for _, q := range due {
		posts[q.ID] = true
	}
	if len(due) > 0 {
		// What was posted is on the pull request, however posting it ended.
		postErr := a.post(ctx, due)
		left, err := a.unposted(ctx)
		if err != nil {
			return errors.Join(postErr, err)
		}
		if len(left) > 0 {
			return errors.Join(postErr, fmt.Errorf("%d question(s) got no thread, so run `agtk code-review ask --pr %d` again", len(left), a.t.pr.Number))
		}
	}
	for _, q := range a.questions {
		verb := map[bool]string{true: "asked", false: "already asked"}[posts[q.ID]]
		fmt.Fprintf(a.env.Stdout, "%s: %s\n", verb, questionName(q.ID, q.Saved().Subject()))
	}
	return nil
}

// questionName is a question where it is printed.
func questionName(id, subject string) string { return id + " (" + subject + ")" }

// save gives every question the id the ledger holds it under, and saves those it
// did not hold.
func (a *asker) save() error {
	for i, q := range a.questions {
		asked := q.Saved()
		saved, ok := a.ledger.OpenQuestion(asked.Subject())
		if !ok {
			saved = a.ledger.Ask(asked)
		}
		a.questions[i].ID = saved.ID
	}
	return a.ledger.Save()
}

// unposted is the questions with no thread on the pull request. The thread of each
// other one is saved.
//
// A question's id is on the state branch before its thread is posted, where anybody
// can read it, so only an App's thread is taken for it, and the first one if there
// are more.
func (a *asker) unposted(ctx context.Context) ([]reviewanswers.Question, error) {
	threads, err := a.t.reader.ReadCommentThreads(ctx, a.t.pr.Number)
	if err != nil {
		return nil, fmt.Errorf("read what is already asked on %s#%d: %w", a.t.slug, a.t.pr.Number, err)
	}
	var due []reviewanswers.Question
	for _, q := range a.questions {
		n := slices.IndexFunc(threads, func(t github.CommentThread) bool { return t.Bot && reviewanswers.Asks(t.Body, q.ID) })
		if n < 0 {
			due = append(due, q)
			continue
		}
		saved, _ := a.ledger.OpenQuestion(q.Saved().Subject())
		saved.Thread, saved.Bot = threads[n].ID, threads[n].Author
		a.ledger.SetQuestion(saved)
	}
	return due, a.ledger.Save()
}

// afterRelay is what is left of due once every relay run that was handed one of
// them has ended. A run that has not may still post it, so nothing is posted beside
// one, and one whose end cannot be read fails the command.
func (a *asker) afterRelay(ctx context.Context, due []reviewanswers.Question) ([]reviewanswers.Question, error) {
	runs := map[int64]bool{}
	for _, q := range due {
		saved, _ := a.ledger.OpenQuestion(q.Saved().Subject())
		if saved.Run != 0 {
			runs[saved.Run] = true
		}
	}
	if len(runs) == 0 {
		return due, nil
	}
	req, err := a.request(due)
	if err != nil {
		return nil, err
	}
	for run := range runs {
		fmt.Fprintf(a.env.Stdout, "Relay run %d was handed a question that is on no thread yet: waiting for it to end.\n", run)
		if err := a.route.ended(ctx, relay.Dispatched{Request: req, RunID: run}); err != nil {
			return nil, err
		}
	}
	return a.unposted(ctx)
}

// request is what the relay is handed to post due.
func (a *asker) request(due []reviewanswers.Question) (relay.Request, error) {
	payload, files := reviewpost.BuildQuestions(due, a.t.pr, a.t.added)
	raw, err := json.Marshal(relayedReview{Review: payload, FileComments: files})
	if err != nil {
		return relay.Request{}, fmt.Errorf("encode the questions on %s#%d for the relay: %w", a.t.slug, a.t.pr.Number, err)
	}
	return relay.Request{Repo: a.t.slug.String(), PR: a.t.pr.Number, Action: relay.ActionRun, Payload: string(raw)}, nil
}

// post posts due by the path a run posts its review by: as the App here, or
// through the relay.
func (a *asker) post(ctx context.Context, due []reviewanswers.Question) error {
	if a.route != nil {
		return a.relay(ctx, due)
	}
	t := a.t
	payload, files := reviewpost.BuildQuestions(due, t.pr, t.added)
	posted, err := t.client.CreateReview(ctx, t.pr.Number, payload)
	if err != nil {
		return fmt.Errorf("post the questions to %s#%d: %w", t.slug, t.pr.Number, err)
	}
	fmt.Fprintf(a.env.Stdout, "Posted %d question(s) to %s#%d: %s\n", len(due), t.slug, t.pr.Number, posted.HTMLURL)
	var refused []error
	for _, f := range postFileComments(ctx, t.client, t.pr.Number, files) {
		refused = append(refused, fmt.Errorf("%s: %s", f.Path, f.Reason))
	}
	return errors.Join(refused...)
}

// relay has the relay post due, in as many runs as its size takes, one after
// another. Each run is saved before it is waited for.
func (a *asker) relay(ctx context.Context, due []reviewanswers.Question) error {
	for len(due) > 0 {
		n, req, err := a.batch(due)
		if err != nil {
			return err
		}
		dispatched, err := a.route.dispatch(ctx, a.env, req)
		if err != nil {
			return err
		}
		for _, q := range due[:n] {
			saved, _ := a.ledger.OpenQuestion(q.Saved().Subject())
			saved.Run = dispatched.RunID
			a.ledger.SetQuestion(saved)
		}
		if err := a.ledger.Save(); err != nil {
			return err
		}
		if err := a.route.await(ctx, a.env, dispatched); err != nil {
			return err
		}
		due = due[n:]
	}
	return nil
}

// batch is how many of due, from the first, one dispatch takes, and the request
// that hands them over. It is never none: a question too large on its own is left to
// GitHub's refusal, which says so.
func (a *asker) batch(due []reviewanswers.Question) (int, relay.Request, error) {
	for n := len(due); ; n-- {
		req, err := a.request(due[:n])
		if err != nil || n == 1 || req.Fits() {
			return n, req, err
		}
	}
}

// labelNeedsHuman puts agtk:needs-human on the pull request, with a token: the
// App writes no label. The questions are on the pull request by now, so every
// failure says so and running the command again only labels it.
//
// The label is looked for first, because GitHub can create a label it is asked
// to apply, with a colour and description of its own.
func labelNeedsHuman(ctx context.Context, env *Env, t *pullRequestTarget, seam clientSeam) error {
	slug := t.slug.String()
	failed := func(err error) error {
		return fmt.Errorf("the owner is asked on %s#%d, and the pull request is not labelled %s: %w", slug, t.pr.Number, backlog.LabelNeedsHuman, err)
	}
	token, _, lookupErr := seam.token()
	if token == "" {
		return failed(fmt.Errorf("there is no token to label it with: set GH_TOKEN or GITHUB_TOKEN, or run `gh auth login`%s", ghLookupNote(lookupErr)))
	}
	reader := github.NewReadClient(slug, github.StaticToken(token), seam.options()...)
	labels, err := reader.ReadLabels(ctx)
	if err != nil {
		return failed(err)
	}
	if !slices.ContainsFunc(labels, func(l github.Label) bool { return strings.EqualFold(l.Name, backlog.LabelNeedsHuman) }) {
		return failed(fmt.Errorf("the repository has no such label. Create it with `agtk backlog labels sync --repo %s`, then run `agtk code-review ask --pr %d` again", slug, t.pr.Number))
	}
	writer := github.NewLabelClient(slug, github.StaticToken(token), seam.options()...)
	if err := writer.AddLabelToIssue(ctx, t.pr.Number, backlog.LabelNeedsHuman); err != nil {
		return failed(err)
	}
	fmt.Fprintf(env.Stdout, "Labelled %s#%d %s.\n", slug, t.pr.Number, backlog.LabelNeedsHuman)
	return nil
}

// loadAsking reads the pr phase's ledger of the branch checked out in root and what
// it leaves to the owner, and closes the questions it waits for no more, saying so
// of a thread whose question is about no step of the loop, since a reply there is
// applied to nothing. The caller saves and releases it.
func loadAsking(env *Env, root string) (*reviewloop.Ledger, reviewanswers.Asking, error) {
	ledger, lost, err := reviewloop.Load(root, "pr")
	if err != nil {
		return nil, reviewanswers.Asking{}, err
	}
	if ledger == nil {
		return nil, reviewanswers.Asking{}, fmt.Errorf("the pr phase has no ledger, which holds the questions (%s)", cmp.Or(lost, "absent"))
	}
	asks, err := reviewanswers.AskingOf(ledger.Ledger)
	if err != nil {
		ledger.Release()
		return nil, reviewanswers.Asking{}, err
	}
	for _, q := range ledger.Questions() {
		if !q.Closed && q.Thread != 0 && q.Step != "" && !slices.Contains(reviewloop.Steps, q.Step) {
			fmt.Fprintf(env.Stdout, "withdrawn: the offer on thread %d takes no answer, and no reply on it is applied. "+
				"Its owner raises the cap with `agtk code-review loop raise --phase pr --max <n>`.\n", q.Thread)
		}
	}
	ledger.CloseQuestions(asks.Waits)
	return ledger, asks, nil
}
