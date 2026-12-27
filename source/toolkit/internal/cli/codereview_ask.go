package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/backlog"
	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
	"github.com/pedromvgomes/agentic-toolkit/internal/relay"
	"github.com/pedromvgomes/agentic-toolkit/internal/review"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewpost"
)

const (
	codeReviewAskSummary = "Ask a pull request's owner what its review loop cannot decide, as the App"
	codeReviewAskLong    = "Reads the pr phase's ledger and posts one comment thread per question only\n" +
		"the owner can answer: a bug whose redesign failed, a bug the last pass left\n" +
		"unfixed, a step whose reports were rejected, a standing prompt-injection\n" +
		"finding, and a pass cap reached with commits no review has read. Each says\n" +
		"what happened, what was tried and the replies that decide it. The cap is asked\n" +
		"about only when nothing else is, and not once ten passes are taken. A review\n" +
		"that reached no verdict is no question.\n" +
		"\n" +
		"The post is not a review: it approves nothing and counts for nothing, and its\n" +
		"open threads hold approval. The loop waits for no answer about the cap; for any\n" +
		"other question the pull request is then labelled agtk:needs-human, with the\n" +
		"token in GH_TOKEN, GITHUB_TOKEN or gh's login. The label tells people; the loop\n" +
		"never reads it.\n" +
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
	ledger, asking, err := loadAsking(root)
	if err != nil {
		return err
	}
	defer ledger.Release()
	if len(asking.questions) == 0 {
		if err := ledger.Save(); err != nil {
			return err
		}
		fmt.Fprintf(env.Stdout, "Nothing to ask: the pr phase of %s leaves no decision to its owner.\n", asking.branch)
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
	if t.pr.HeadRef != asking.branch {
		return fmt.Errorf("%s#%d is on %s, not %s: check out its head branch, which the ledger is kept for", t.slug, number, t.pr.HeadRef, asking.branch)
	}
	a := &asker{env: env, t: t, route: route, ledger: ledger, questions: asking.questions}
	if err := a.ask(ctx); err != nil {
		return err
	}
	if !asking.waits() {
		return nil
	}
	return labelNeedsHuman(ctx, env, t, seam)
}

// asker puts the questions of one ledger on their pull request.
type asker struct {
	env       *Env
	t         *pullRequestTarget
	route     *relayRoute
	ledger    *reviewloop.Ledger
	questions []reviewpost.Question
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
		fmt.Fprintf(a.env.Stdout, "%s: %s\n", verb, questionName(q.ID, savedQuestion(q).Subject()))
	}
	return nil
}

// questionName is a question where it is printed.
func questionName(id, subject string) string { return id + " (" + subject + ")" }

// savedQuestion is q as the ledger holds it before it is posted.
func savedQuestion(q reviewpost.Question) reviewloop.Question {
	return reviewloop.Question{Finding: q.Finding, Step: q.Step, Pass: q.Pass, Options: q.Options}
}

// save gives every question the id the ledger holds it under, and saves those it
// did not hold.
func (a *asker) save() error {
	for i, q := range a.questions {
		asked := savedQuestion(q)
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
func (a *asker) unposted(ctx context.Context) ([]reviewpost.Question, error) {
	threads, err := a.t.reader.ReadCommentThreads(ctx, a.t.pr.Number)
	if err != nil {
		return nil, fmt.Errorf("read what is already asked on %s#%d: %w", a.t.slug, a.t.pr.Number, err)
	}
	var due []reviewpost.Question
	for _, q := range a.questions {
		n := slices.IndexFunc(threads, func(t githubapp.CommentThread) bool { return t.Bot && reviewpost.Asks(t.Body, q.ID) })
		if n < 0 {
			due = append(due, q)
			continue
		}
		saved, _ := a.ledger.OpenQuestion(savedQuestion(q).Subject())
		saved.Thread, saved.Bot = threads[n].ID, threads[n].Author
		a.ledger.SetQuestion(saved)
	}
	return due, a.ledger.Save()
}

// afterRelay is what is left of due once every relay run that was handed one of
// them has ended. A run that has not may still post it, so nothing is posted beside
// one, and one whose end cannot be read fails the command.
func (a *asker) afterRelay(ctx context.Context, due []reviewpost.Question) ([]reviewpost.Question, error) {
	runs := map[int64]bool{}
	for _, q := range due {
		saved, _ := a.ledger.OpenQuestion(savedQuestion(q).Subject())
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
func (a *asker) request(due []reviewpost.Question) (relay.Request, error) {
	payload, files := reviewpost.BuildQuestions(due, a.t.pr, a.t.added)
	raw, err := json.Marshal(relayedReview{Review: payload, FileComments: files})
	if err != nil {
		return relay.Request{}, fmt.Errorf("encode the questions on %s#%d for the relay: %w", a.t.slug, a.t.pr.Number, err)
	}
	return relay.Request{Repo: a.t.slug.String(), PR: a.t.pr.Number, Action: relay.ActionRun, Payload: string(raw)}, nil
}

// post posts due by the path a run posts its review by: as the App here, or
// through the relay.
func (a *asker) post(ctx context.Context, due []reviewpost.Question) error {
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
func (a *asker) relay(ctx context.Context, due []reviewpost.Question) error {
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
			saved, _ := a.ledger.OpenQuestion(savedQuestion(q).Subject())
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
func (a *asker) batch(due []reviewpost.Question) (int, relay.Request, error) {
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
	reader, err := githubapp.NewReadClient(token, slug, seam.options()...)
	if err != nil {
		return failed(err)
	}
	labels, err := reader.ReadLabels(ctx)
	if err != nil {
		return failed(err)
	}
	if !slices.ContainsFunc(labels, func(l githubapp.Label) bool { return strings.EqualFold(l.Name, backlog.LabelNeedsHuman) }) {
		return failed(fmt.Errorf("the repository has no such label. Create it with `agtk backlog labels sync --repo %s`, then run `agtk code-review ask --pr %d` again", slug, t.pr.Number))
	}
	writer, err := githubapp.NewLabelClient(token, slug, seam.options()...)
	if err != nil {
		return failed(err)
	}
	if err := writer.AddLabelToIssue(ctx, t.pr.Number, backlog.LabelNeedsHuman); err != nil {
		return failed(err)
	}
	fmt.Fprintf(env.Stdout, "Labelled %s#%d %s.\n", slug, t.pr.Number, backlog.LabelNeedsHuman)
	return nil
}

// asking is what the pr phase's ledger leaves to the owner.
type asking struct {
	branch    string
	questions []reviewpost.Question
}

// waits reports whether the loop waits for its owner. A question counts whether or
// not it is on a thread yet.
func (a asking) waits() bool {
	return slices.ContainsFunc(a.questions, func(q reviewpost.Question) bool { return savedQuestion(q).Waits() })
}

// holds reports whether q is still asked.
func (a asking) holds(q reviewloop.Question) bool {
	return slices.ContainsFunc(a.questions, func(o reviewpost.Question) bool { return savedQuestion(o).Subject() == q.Subject() })
}

// loadAsking reads the pr phase's ledger of the branch checked out in root and what
// it leaves to the owner, and closes the questions it asks no more. The caller
// saves and releases it.
func loadAsking(root string) (*reviewloop.Ledger, asking, error) {
	ledger, lost, err := reviewloop.Load(root, "pr")
	if err != nil {
		return nil, asking{}, err
	}
	if ledger == nil {
		return nil, asking{}, fmt.Errorf("the pr phase has no ledger, which holds the questions (%s)", cmp.Or(lost, "absent"))
	}
	asks, err := askingOf(ledger)
	if err != nil {
		ledger.Release()
		return nil, asking{}, err
	}
	ledger.CloseQuestions(asks.holds)
	return ledger, asks, nil
}

// askingOf is what ledger leaves to the owner. A question the owner answered is
// asked no longer, and a stopped phase asks none.
func askingOf(ledger *reviewloop.Ledger) (asking, error) {
	status, err := ledger.Summary(nil)
	if err != nil {
		return asking{}, err
	}
	a := asking{branch: ledgerdoc.AsString(status["branch"])}
	if status["next"] == "stopped" {
		return a, nil
	}
	if status["next"] == "rejected" {
		open, ok := ledger.Open()
		if !ok {
			return asking{}, errors.New("the ledger is rejected and holds no open step")
		}
		a.questions = append(a.questions, stepQuestion(open, status))
	}
	entries := ledger.Entries()
	// The findings that stand, each with the entry that last left it standing.
	standing := map[string]int{}
	for _, fp := range ledgerdoc.AsStrings(status["asked"]) {
		standing[fp] = -1
	}
	if status["next"] == "stalled" {
		for _, fp := range ledgerdoc.AsStrings(status["standing"]) {
			standing[fp] = -1
		}
	}
	for n, e := range entries {
		fp := ledgerdoc.AsString(e["fingerprint"])
		_, stands := standing[fp]
		switch {
		case reviewloop.Remark(e):
		case stands && (e["outcome"] == "asked" || e["outcome"] == "unfixed"), e["outcome"] == "left" && !ledger.Cleared(fp):
			standing[fp] = n
		}
	}
	for _, n := range slices.Sorted(maps.Values(standing)) {
		a.questions = append(a.questions, findingQuestion(entries[n], entries, status))
	}
	// More passes are offered only once nothing waits for the owner: the answer about
	// a bug gives the passes it takes, and a pass is spent for nothing on a loop the
	// owner may still stop.
	if status["next"] == "capped" && ledgerdoc.AsInt(status["passes"]) < reviewloop.RaiseCeiling && len(a.questions) == 0 {
		a.questions = append(a.questions, capQuestion(status))
	}
	return a, nil
}

// capQuestion asks whether the phase, which took every pass its cap allows, takes
// more.
func capQuestion(status map[string]any) reviewpost.Question {
	passes := ledgerdoc.AsInt(status["passes"])
	return reviewpost.Question{
		QuestionRef: reviewpost.QuestionRef{Pass: passes, Options: []string{reviewpost.OptionMore, reviewpost.OptionStop}},
		About:       reviewpost.AskCap, Step: reviewloop.StepCap,
		Why: fmt.Sprintf("It took %d pass(es), the most its cap allows, and no review has read its last %d commit(s). "+
			"The loop's report on this pull request lists them.", passes, len(ledgerdoc.AsList(status["unreviewed"]))),
	}
}

// stepQuestion asks what happens to the open step, whose reports were rejected.
func stepQuestion(open reviewloop.OpenStep, status map[string]any) reviewpost.Question {
	q := reviewpost.Question{QuestionRef: reviewpost.QuestionRef{Pass: open.Pass, Options: []string{reviewpost.OptionMore, reviewpost.OptionStop}},
		About: reviewpost.AskRejected, Step: open.Step,
		Why:   "The review loop takes no further step: " + ledgerdoc.AsString(status["reason"]) + ".",
		Loses: "nothing this step decided is recorded, so its findings stay undecided and its fixes unreviewed until you answer.",
	}
	for _, raw := range ledgerdoc.AsList(status["violations"]) {
		q.Errors = append(q.Errors, ledgerdoc.AsStrings(raw.(map[string]any)["errors"])...)
	}
	return q
}

// findingQuestion asks about the finding e left standing.
func findingQuestion(e map[string]any, entries []map[string]any, status map[string]any) reviewpost.Question {
	finding, _ := e["finding"].(map[string]any)
	q := reviewpost.Question{
		QuestionRef: reviewpost.QuestionRef{Finding: ledgerdoc.AsString(e["fingerprint"]), Pass: ledgerdoc.AsInt(e["pass"])},
		About:       reviewpost.AskBug, Redesigned: ledgerdoc.AsString(e["redesigned_chain"]),
		Path: ledgerdoc.AsString(e["path"]), Line: int(ledgerdoc.AsInt(e["line"])),
	}
	if e["outcome"] == "left" {
		q.About, q.Options = reviewpost.AskInjection, []string{reviewpost.OptionCleared, reviewpost.OptionStop}
		q.Why = "The change holds text here that reads as an instruction to whoever reviews it, which only a person may judge. " +
			"This question does not repeat it; the finding's own thread does."
		q.Loses = "a reviewer that obeys such text misses what it was told to miss, so approval stays closed until you decide."
		return q
	}
	q.Issue, q.Trigger = ledgerdoc.AsString(finding["issue"]), ledgerdoc.AsString(finding["failure_scenario"])
	q.ReachableBy, q.Loses = ledgerdoc.AsString(e["reachable_by"]), ledgerdoc.AsString(e["loses"])
	switch {
	case e["outcome"] == "unfixed" && e["same_as"] != nil && e["dismissal_check"] == "overturn":
		q.Why = "It was taken for a risk you accepted earlier in this review, and the last check did not agree that it is the same one. " +
			"No fix landed, so the review loop has stopped for you to decide."
	case e["outcome"] == "unfixed":
		q.Why = "The last review pass left it unfixed, so the review loop has stopped."
	case ledgerdoc.Truthy(e["redesign"]):
		q.Why = "Its fixes kept causing new bugs, and a redesign that was to replace them failed."
	default:
		q.Why = "It is in code that was already redesigned once because its fixes kept causing new bugs."
	}
	q.Options = []string{reviewpost.OptionDefer, reviewpost.OptionDirect, reviewpost.OptionStop}
	if !reviewloop.RoomToDirect(ledgerdoc.AsInt(status["passes"])) {
		q.Options = []string{reviewpost.OptionDefer, reviewpost.OptionStop}
	}
	for _, tried := range chainOf(e, entries, status) {
		commit := ledgerdoc.Prefix(ledgerdoc.AsString(tried["commit"]), 12)
		attempt := reviewpost.Attempt{Pass: ledgerdoc.AsInt(tried["pass"]), Path: ledgerdoc.AsString(tried["path"]),
			Line: ledgerdoc.AsInt(tried["line"]), Outcome: attemptOutcome(tried, commit)}
		// The question has already said what this bug is.
		if tried["fingerprint"] != e["fingerprint"] {
			said, _ := tried["finding"].(map[string]any)
			attempt.Issue = ledgerdoc.AsString(said["issue"])
		}
		q.Tried = append(q.Tried, attempt)
	}
	return q
}

// chainOf is the entries of e's chain of fixes, oldest first, and e alone when
// it is in none.
func chainOf(e map[string]any, entries []map[string]any, status map[string]any) []map[string]any {
	is := func(f map[string]any) func(map[string]any) bool {
		return func(o map[string]any) bool { return o["fingerprint"] == f["fingerprint"] && o["pass"] == f["pass"] }
	}
	for _, raw := range ledgerdoc.AsList(status["chains"]) {
		var chain []map[string]any
		for _, f := range ledgerdoc.AsList(raw.(map[string]any)["findings"]) {
			if n := slices.IndexFunc(entries, is(f.(map[string]any))); n >= 0 {
				chain = append(chain, entries[n])
			}
		}
		if slices.ContainsFunc(chain, is(e)) {
			return chain
		}
	}
	return []map[string]any{e}
}

// attemptOutcome says what became of one finding of a chain.
func attemptOutcome(e map[string]any, commit string) string {
	how := map[string]string{"fixed": "fixed", "unfixed": "no fix landed", "asked": "no fix tried"}[ledgerdoc.AsString(e["outcome"])]
	if ledgerdoc.Truthy(e["redesign"]) {
		how = map[bool]string{true: "redesigned", false: "the redesign failed"}[commit != ""]
	}
	if commit != "" {
		return how + " in " + commit
	}
	// A dismissal the Dismissal check overturned keeps the reason it was made
	// for, which is not why its fix failed: the check's is the one that stands.
	if e["dismissal_check"] == "overturn" {
		if said := ledgerdoc.AsString(e["check_reason"]); said != "" {
			how += "; the check of its dismissal said: " + said
		}
	} else if reason := ledgerdoc.AsString(e["reason"]); reason != "" {
		how += ": " + reason
	}
	return how
}
