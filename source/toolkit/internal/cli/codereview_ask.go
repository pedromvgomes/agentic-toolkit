package cli

import (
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
		"unfixed, a step whose reports were rejected, and a standing prompt-injection\n" +
		"finding. Each says what happened, what was tried and the replies that decide\n" +
		"it. Reaching the pass cap is no question, and neither is a review that\n" +
		"reached no verdict.\n" +
		"\n" +
		"The post is not a review: it approves nothing and counts for nothing, and its\n" +
		"open threads hold approval. A question already open with no reply is not\n" +
		"asked again. The pull request is then labelled agtk:needs-human, with the\n" +
		"token in GH_TOKEN, GITHUB_TOKEN or gh's login.\n" +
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

// codeReviewAsk posts every question the pr phase's ledger leaves to the owner
// and that is not open on the pull request already, then labels it.
func codeReviewAsk(ctx context.Context, env *Env, number int, seam clientSeam) error {
	if number < 1 {
		return fmt.Errorf("%d is not a pull request number", number)
	}
	root, err := review.RepoRoot(env.WorkDir)
	if err != nil {
		return fmt.Errorf("locate the repository: %w", err)
	}
	asking, err := readAsking(root)
	if err != nil {
		return err
	}
	if len(asking.questions) == 0 {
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
	// Unread threads could hold these questions already, so nothing is asked
	// without them.
	threads, err := t.reader.ReadAnsweredThreads(ctx, number)
	if err != nil {
		return fmt.Errorf("read what is already asked on %s#%d: %w", t.slug, number, err)
	}
	due, waiting := asking.due(threads)
	if len(due) > 0 {
		for i := range due {
			due[i].Head = t.pr.HeadSHA
		}
		if err := postQuestions(ctx, env, t, route, due); err != nil {
			return err
		}
	}
	for _, q := range due {
		fmt.Fprintf(env.Stdout, "asked: %s (%s)\n", q.ID, q.About)
	}
	for _, id := range waiting {
		fmt.Fprintf(env.Stdout, "already asked, no reply yet: %s\n", id)
	}
	if len(due)+len(waiting) == 0 {
		fmt.Fprintln(env.Stdout, "Nothing to ask: every question has a reply the loop has not acted on yet.")
		return nil
	}
	return labelNeedsHuman(ctx, env, t, seam)
}

// asking is what the pr phase's ledger leaves to the owner.
type asking struct {
	branch    string
	questions []reviewpost.Question
	// known is every fingerprint the ledger holds and the ID of every question
	// it asks or holds the answer to, which only the App's threads name.
	known map[string]bool
	// answered is the ID of every question whose answer the ledger holds.
	answered map[string]bool
	// since is when the ledger was begun. A question asked before it was asked
	// under a ledger lost since, whose answers this one does not know.
	since string
}

// threadOf is the index in threads of the one q waits on, and -1 when it is on
// none: the newest question the App asked about the same thing under this ledger
// whose answer the ledger does not hold. A finding a later pass leaves open again
// is the same question, so its thread is where the owner answers, and a step
// rejected again after an answer is another one.
//
// `ask` and `answers` both go by it, so no reply is one's answer and the other's
// silence.
func (a asking) threadOf(threads []githubapp.AnsweredThread, app string, q reviewpost.QuestionRef) int {
	on := -1
	var newest reviewpost.QuestionRef
	for i, t := range threads {
		ref, ok := reviewpost.ParseQuestionMarker(t.Body)
		if !ok || dueKey(ref) != dueKey(q) || a.answered[ref.ID] || t.CreatedAt < a.since || !reviewpost.AskedByApp(t, app) {
			continue
		}
		if on < 0 || reviewpost.AskedAfter(ref, t, newest, threads[on]) {
			on, newest = i, ref
		}
	}
	return on
}

// due splits the questions into those to post and the IDs of those already
// open with no reply. One with a reply is neither: the answer has yet to be acted
// on, and asking again would leave two threads to answer. A thread that offers
// what the loop can no longer do is asked again, unless its reply asks for
// something the loop still can.
func (a asking) due(threads []githubapp.AnsweredThread) (due []reviewpost.Question, waiting []string) {
	app := loginOfApp(threads, a.known)
	for _, q := range a.questions {
		on := a.threadOf(threads, app, q.QuestionRef)
		if on < 0 || threads[on].Resolved {
			due = append(due, q)
			continue
		}
		t := threads[on]
		ref, _ := reviewpost.ParseQuestionMarker(t.Body)
		same := slices.Equal(ref.Options, q.Options)
		replied := t.Truncated || slices.ContainsFunc(t.Replies, func(r githubapp.ThreadReply) bool { return !githubapp.SameLogin(r.Author, t.RootAuthor) })
		switch {
		case replied && (same || t.Truncated || slices.Contains(q.Options, lastOption(t))):
		case !replied && same:
			waiting = append(waiting, ref.ID)
		default:
			due = append(due, q)
		}
	}
	return due, waiting
}

// lastOption is the option the newest reply that names one names, whoever wrote
// it, and "" when none does.
func lastOption(t githubapp.AnsweredThread) string {
	for _, r := range slices.Backward(t.Replies) {
		if option, _, ok := reviewpost.ParseAnswer(r.Body); ok {
			return option
		}
	}
	return ""
}

// postQuestions posts due by the path a run posts its review by: as the App
// here, or through the relay.
func postQuestions(ctx context.Context, env *Env, t *pullRequestTarget, route *relayRoute, due []reviewpost.Question) error {
	payload, files := reviewpost.BuildQuestions(due, t.pr, t.added)
	if t.client == nil {
		raw, err := json.Marshal(relayedReview{Review: payload, FileComments: files})
		if err != nil {
			return fmt.Errorf("encode the questions on %s#%d for the relay: %w", t.slug, t.pr.Number, err)
		}
		return route.hand(ctx, env, relay.Request{Repo: t.slug.String(), PR: t.pr.Number, Action: relay.ActionRun, Payload: string(raw)})
	}
	posted, err := t.client.CreateReview(ctx, t.pr.Number, payload)
	if err != nil {
		return fmt.Errorf("post the questions to %s#%d: %w", t.slug, t.pr.Number, err)
	}
	fmt.Fprintf(env.Stdout, "Posted %d question(s) to %s#%d: %s\n", len(due), t.slug, t.pr.Number, posted.HTMLURL)
	var refused []string
	for _, f := range postFileComments(ctx, t.client, t.pr.Number, files) {
		refused = append(refused, f.Path+": "+f.Reason)
	}
	if len(refused) > 0 {
		return fmt.Errorf("%d question(s) got no thread, so run `agtk code-review ask --pr %d` again: %s",
			len(refused), t.pr.Number, strings.Join(refused, "; "))
	}
	return nil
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

// readAsking reads the pr phase's ledger of the branch checked out in root.
func readAsking(root string) (asking, error) {
	ledger, lost, err := reviewloop.Load(root, "pr")
	if err != nil {
		return asking{}, err
	}
	if ledger == nil {
		if lost == "" {
			lost = "absent"
		}
		return asking{}, fmt.Errorf("no ledger of the pr phase to read a question from (%s)", lost)
	}
	defer ledger.Release()
	return askingOf(ledger)
}

// askingOf is what ledger leaves to the owner. A question the owner answered is
// asked no longer, and a stopped phase asks none.
func askingOf(ledger *reviewloop.Ledger) (asking, error) {
	status, err := ledger.Summary(nil)
	if err != nil {
		return asking{}, err
	}
	a := asking{branch: ledgerdoc.AsString(status["branch"]), known: map[string]bool{}, answered: map[string]bool{}, since: ledger.Created()}
	for _, answer := range ledger.Answers() {
		a.answered[answer.Question], a.known[answer.Question] = true, true
	}
	entries := ledger.Entries()
	for _, e := range entries {
		a.known[ledgerdoc.AsString(e["fingerprint"])] = true
	}
	for fp := range ledger.Locks() {
		a.known[fp] = true
	}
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
	for i := range a.questions {
		a.questions[i].Passes, a.questions[i].Reviewed = ledgerdoc.AsInt(status["passes"]), ledger.Reviewed()
		a.known[a.questions[i].ID] = true
	}
	return a, nil
}

// stepQuestion asks what happens to the open step, whose reports were rejected.
func stepQuestion(open reviewloop.OpenStep, status map[string]any) reviewpost.Question {
	q := reviewpost.Question{QuestionRef: reviewpost.QuestionRef{About: reviewpost.AskRejected, Step: open.Step, Pass: open.Pass,
		Options: []string{reviewpost.OptionMore, reviewpost.OptionStop}},
		Why:   "The review loop takes no further step: " + ledgerdoc.AsString(status["reason"]) + ".",
		Loses: "nothing this step decided is recorded, so its findings stay undecided and its fixes unreviewed until you answer.",
	}
	// The last refusal tells this rejection from one that follows an answer.
	var last string
	for _, raw := range ledgerdoc.AsList(status["violations"]) {
		v := raw.(map[string]any)
		last = ledgerdoc.AsString(v["at"])
		q.Errors = append(q.Errors, ledgerdoc.AsStrings(v["errors"])...)
	}
	q.ID = q.Subject() + "." + strings.NewReplacer("-", "", ":", "").Replace(last)
	return q
}

// findingQuestion asks about the finding e left standing.
func findingQuestion(e map[string]any, entries []map[string]any, status map[string]any) reviewpost.Question {
	finding, _ := e["finding"].(map[string]any)
	q := reviewpost.Question{
		QuestionRef: reviewpost.QuestionRef{About: reviewpost.AskBug, Finding: ledgerdoc.AsString(e["fingerprint"]),
			Pass: ledgerdoc.AsInt(e["pass"]), Redesigned: ledgerdoc.AsString(e["redesigned_chain"])},
		Path: ledgerdoc.AsString(e["path"]), Line: int(ledgerdoc.AsInt(e["line"])),
	}
	q.ID = fmt.Sprintf("%s.%d", q.Finding, q.Pass)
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
	chain := chainOf(e, entries, status)
	q.Redesign = reviewloop.Redesigned(e, chain)
	for _, tried := range chain {
		commit := ledgerdoc.Prefix(ledgerdoc.AsString(tried["commit"]), 12)
		q.Chain = append(q.Chain, reviewpost.ChainLink{Finding: ledgerdoc.AsString(tried["fingerprint"]), Commit: commit})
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
	// for, which is not why its fix failed.
	if reason := ledgerdoc.AsString(e["reason"]); reason != "" && e["dismissal_check"] != "overturn" {
		how += ": " + reason
	}
	return how
}
