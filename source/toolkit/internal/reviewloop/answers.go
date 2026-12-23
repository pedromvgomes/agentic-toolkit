package reviewloop

import (
	"cmp"
	"maps"
	"slices"

	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewgit"
)

// What an owner's answer to a question of the loop may be.
const (
	// AnswerDefer defers a bug to an issue and takes its patches out.
	AnswerDefer = "defer"
	// AnswerDirect says how to fix a bug.
	AnswerDirect = "direct"
	// AnswerMore has a rejected step tried again.
	AnswerMore = "more"
	// AnswerCleared says a prompt-injection finding is harmless.
	AnswerCleared = "cleared"
	// AnswerStop ends the loop.
	AnswerStop = "stop"
)

// passesPerAnswer is how many passes an answer that has the change edited is
// given: one that makes the edit and one that reviews it.
const passesPerAnswer = 2

// RoomToDirect reports whether a phase that recorded taken passes can still give
// a direction the pass that makes the edit and the one that reviews it.
func RoomToDirect(taken int64) bool { return taken+passesPerAnswer <= RaiseCeiling }

// Answer is an owner's answer as the ledger holds it, under answers.
type Answer struct {
	// Question is the id of the question it answers, and Option one of the
	// Answer constants.
	Question, Option string
	// Finding is the fingerprint asked about, and Step the rejected step; one of
	// them is empty.
	Finding, Step string
	// How is what a direction says. It is somebody's text, to be read as data.
	How string
	// By is the login that answered, URL the reply and At when it was written.
	By, URL, At string
	// Passes is how many passes the phase had recorded when it was applied, set
	// by ApplyAnswer.
	Passes int64
}

func (a Answer) doc() obj {
	out := obj{"question": a.Question, "option": a.Option, "by": a.By, "url": a.URL, "at": a.At, "passes": a.Passes}
	for key, v := range map[string]string{"finding": a.Finding, "step": a.Step, "how": a.How} {
		if v != "" {
			out[key] = v
		}
	}
	return out
}

func answersOf(ledger obj) []Answer {
	var out []Answer
	for _, raw := range ledgerdoc.AsList(ledger["answers"]) {
		a := raw.(obj)
		text := func(key string) string { return ledgerdoc.AsString(a[key]) }
		out = append(out, Answer{Question: text("question"), Option: text("option"), Finding: text("finding"), Step: text("step"),
			How: text("how"), By: text("by"), URL: text("url"), At: text("at"), Passes: ledgerdoc.AsInt(a["passes"])})
	}
	return out
}

// ID names the ledger among those the branch has had. It is empty for one written
// without it.
func (l *Ledger) ID() string { return ledgerdoc.AsString(l.doc["id"]) }

// Answers is every answer applied to the phase, oldest first.
func (l *Ledger) Answers() []Answer { return answersOf(l.doc) }

// OwnerAnswer is the last answer applied about the finding, and false when
// there is none.
func (l *Ledger) OwnerAnswer(fingerprint string) (Answer, bool) {
	for _, a := range slices.Backward(answersOf(l.doc)) {
		if a.Finding == fingerprint {
			return a, true
		}
	}
	return Answer{}, false
}

// Cleared reports whether the owner cleared the prompt-injection finding. It
// holds for every later pass, whose review file lists the finding again.
func (l *Ledger) Cleared(fingerprint string) bool {
	return cleared(l.doc)[fingerprint]
}

func cleared(ledger obj) map[string]bool {
	out := map[string]bool{}
	for _, a := range answersOf(ledger) {
		if a.Option == AnswerCleared {
			out[a.Finding] = true
		}
	}
	return out
}

// bugAnswers is the last deferral or direction the owner gave for each finding.
func bugAnswers(ledger obj) map[string]Answer {
	out := map[string]Answer{}
	for _, a := range answersOf(ledger) {
		if a.Option == AnswerDefer || a.Option == AnswerDirect {
			out[a.Finding] = a
		}
	}
	return out
}

// answers reports whether a decides what pass left open: the finding as a later
// pass leaves it is another question.
func (a Answer) answers(pass int64) bool {
	return a.Option != "" && pass <= a.Passes
}

// DueAnswers is each deferral and direction the next recorded pass carries out,
// by fingerprint. None is due once the phase has taken the most passes there
// are: a deferral given then is carried out with no pass to record it.
func (l *Ledger) DueAnswers() map[string]Answer { return dueAnswers(l.doc) }

func dueAnswers(ledger obj) map[string]Answer {
	taken := passes(ledger)
	due := bugAnswers(ledger)
	maps.DeleteFunc(due, func(_ string, a Answer) bool { return a.Passes != taken || taken >= RaiseCeiling })
	return due
}

// stopped is the answer that ended the loop, and nil when none did.
func stopped(ledger obj) obj {
	for _, a := range answersOf(ledger) {
		if a.Option == AnswerStop {
			return a.doc()
		}
	}
	return nil
}

// ApplyAnswer records a and its effect on the phase. The caller has checked
// that the phase still asks the question and who answered it.
//
// A deferral or a direction gives the phase the passes that carry it out, never
// past RaiseCeiling. More starts the count of the open step's rejected reports
// again and keeps its locks, since the owner allowed another report and not
// another answer.
func (l *Ledger) ApplyAnswer(a Answer) error {
	a.Passes = passes(l.doc)
	switch a.Option {
	case AnswerDefer, AnswerDirect:
		from, to := ledgerdoc.AsInt(l.doc["max"]), min(a.Passes+passesPerAnswer, RaiseCeiling)
		if to > from {
			l.doc["max"] = to
			l.doc["raised"] = append(ledgerdoc.AsList(l.doc["raised"]), obj{"from": from, "to": to, "at": now(), "answer": a.Question})
		}
	case AnswerMore:
		if err := l.retryStep(); err != nil {
			return err
		}
	}
	doc := a.doc()
	doc["applied"] = now()
	l.doc["answers"] = append(ledgerdoc.AsList(l.doc["answers"]), doc)
	return nil
}

// retryStep has the rejected open step take reports again.
//
// A step that began at a commit no longer in the history cannot be accounted
// for, so it is dropped and the phase opens another in its place. A check with
// nothing to judge is one rebuilt from its question, which does not say which
// dismissals it was judging: the pass before it is tried again and decides
// their findings anew.
func (l *Ledger) retryStep() error {
	head, err := l.git.Head()
	if err != nil {
		return err
	}
	l.doc["unreliable"] = nil
	open := l.doc["open"].(obj)
	if !l.git.IsAncestor(ledgerdoc.AsString(open["head"]), head) {
		l.ClearOpen()
		return nil
	}
	delete(open, "violations")
	if steps := ledgerdoc.AsList(l.doc["steps"]); open["step"] == "check" && awaitingCheck(l.doc) == 0 {
		last := len(steps) - 1
		open["step"], open["head"] = "pass", steps[last].(obj)["head_before"]
		l.doc["steps"] = steps[:last]
	}
	return nil
}

// Reviewed is the commit the phase's last review read: where the open pass
// began, or else where the last recorded one did. Every commit past it is one no
// review has read.
func (l *Ledger) Reviewed() string {
	if open := openStepOf(l.doc); open.Step == "pass" {
		return open.Head
	}
	if steps := ledgerdoc.AsList(l.doc["steps"]); len(steps) > 0 {
		return ledgerdoc.AsString(sinceLastPass(steps)[0]["head_before"])
	}
	return ""
}

// Recorded is the last commit the ledger recorded, and empty when it recorded
// none: where its open step began may be reworded with no pass lost.
func (l *Ledger) Recorded() string {
	if steps := ledgerdoc.AsList(l.doc["steps"]); len(steps) > 0 {
		return ledgerdoc.AsString(steps[len(steps)-1].(obj)["head_after"])
	}
	return ""
}

// Redesigned reports whether a redesign was run in the chain of the finding as
// entry records it, or it was handed on because one was.
func Redesigned(entry obj, chain []obj) bool {
	return entry["outcome"] == "asked" ||
		slices.ContainsFunc(chain, func(e obj) bool { return ledgerdoc.Truthy(e["redesign"]) })
}

// Asked is a question as its thread states it, enough to put back the part of a
// ledger it was asked from.
type Asked struct {
	// ID is the question's id. A rejected step's ends in the time of its last
	// rejected report.
	ID string
	// Ledger is the ID of the ledger that asked it.
	Ledger string
	// Finding is the fingerprint asked about, Path its file, and Injection that
	// it is a prompt-injection finding.
	Finding, Path string
	Injection     bool
	// Step is the rejected step, and RejectedAt the end of its ID.
	Step, RejectedAt string
	// Pass is the pass asked about, and Passes how many were recorded.
	Pass, Passes int64
	// Reviewed is the commit the last review read, and Recorded the last one the
	// ledger recorded.
	Reviewed, Recorded string
	// Redesigned is the chain the finding was carried here from, and Redesign
	// that its chain had its redesign on the pull request.
	Redesigned string
	Redesign   bool
	// Chain is the findings of its chain of fixes, oldest first, itself
	// included.
	Chain []AskedFix
}

// AskedFix is one finding of a chain and the commit that fixed it, if any.
type AskedFix struct {
	Finding, Commit string
}

// Rebuild is the pr phase's ledger put back from the questions it left on its pull
// request, for a machine that has none. asked is of one ledger, whose ID the
// rebuilt one keeps. It takes the ledger's lock as Load does,
// returns the stored ledger when there is one after all, and writes nothing
// until Save.
//
// It holds how many passes were taken, the commit the last review read, each
// finding asked about with its chain of fixes, and each rejected step. No
// question states the rest: the other findings and what was decided on them,
// what a rejected report locked, and the caps the owner raised.
func Rebuild(dir string, asked []Asked, originBase string) (*Ledger, error) {
	git := reviewgit.Repo{Dir: dir}
	path, branch, err := ledgerPath(git, "pr")
	if err != nil {
		return nil, err
	}
	unlock, err := lockLedger(path)
	if err != nil {
		return nil, err
	}
	l := &Ledger{path: path, git: git, unlock: unlock}
	if err := l.rebuild(branch, asked, originBase); err != nil {
		l.Release()
		return nil, err
	}
	return l, nil
}

func (l *Ledger) rebuild(branch string, asked []Asked, originBase string) error {
	doc, _, err := load(l.git, l.path)
	if err != nil {
		return err
	}
	if doc != nil {
		l.doc = doc
		return nil
	}
	head, err := l.git.Head()
	if err != nil {
		return err
	}
	_, untracked, err := l.git.Worktree()
	if err != nil {
		return err
	}
	last := slices.MaxFunc(asked, func(a, b Asked) int { return int(a.Passes - b.Passes) })
	// A rejected pass may have begun at a commit reworded before the question was
	// asked. The passes recorded before it stand at the last commit they recorded.
	// What the last of them fixed was for the rejected pass to read, so the whole
	// change is reviewed again.
	at, unread := last.Reviewed, false
	if !l.git.IsAncestor(at, head) {
		at, unread = last.Recorded, true
	}
	if last.Passes > 0 && !l.git.IsAncestor(at, head) {
		return ledgerdoc.Refuse("question %s was asked after a review of %s, which is not in this branch's history: "+
			"check out the pull request's head, with its whole history", last.ID, ledgerdoc.Prefix(last.Reviewed, 12))
	}
	var steps []any
	for n := range last.Passes {
		steps = append(steps, obj{"step": "pass", "pass": n + 1, "head_before": at, "head_after": at,
			"commits": []any{}, "fingerprints": []any{}, "unfixed": []any{}, "warnings": []any{}, "recorded": now()})
	}
	if unread && len(steps) > 0 {
		step := steps[len(steps)-1].(obj)
		step["head_before"], step["commits"] = cmp.Or(originBase, at), []any{at}
	}
	l.doc = obj{"version": Version, "id": last.Ledger, "phase": "pr", "branch": branch, "max": max(DefaultMax, last.Passes), "created": now(),
		"rebuilt": now(), "unreliable": nil, "open": nil, "steps": ledgerdoc.ListOrEmpty(steps), "entries": []any{}}
	if originBase != "" {
		l.doc["origin_base"] = originBase
	}
	for _, q := range asked {
		if q.Step != "" {
			l.reopenRejected(q, untracked)
		} else {
			l.addAsked(q)
		}
	}
	l.replaces = true
	return nil
}

// reopenRejected opens q's step as its rejected reports left it.
func (l *Ledger) reopenRejected(q Asked, untracked []string) {
	violation := obj{"at": q.RejectedAt, "head": q.Reviewed, "errors": []any{"the question on the pull request lists why the reports were refused"}}
	l.openStep(q.Step, q.Pass, q.Reviewed, untracked, nil)
	l.doc["open"].(obj)["violations"] = []any{violation, violation, violation}
}

// addAsked adds the entries of q's finding and of the fixes before it in its
// chain. The fixes count as commits of the pass before the last: which pass each
// was made in is not known, and the last landed none of them.
func (l *Ledger) addAsked(q Asked) {
	entries := ledgerdoc.AsList(l.doc["entries"])
	steps := ledgerdoc.AsList(l.doc["steps"])
	add := func(e obj) {
		if !slices.ContainsFunc(entries, func(raw any) bool {
			o := raw.(obj)
			return o["fingerprint"] == e["fingerprint"] && o["commit"] == e["commit"]
		}) {
			entries = append(entries, e)
		}
	}
	var on Landing
	for _, fix := range q.Chain {
		sha := ""
		if fix.Commit != "" {
			sha = l.git.ResolveCommit(fix.Commit)
		}
		if fix.Finding == q.Finding || sha == "" || len(steps) < 2 {
			continue
		}
		e := obj{"pass": max(q.Pass-1, 1), "fingerprint": fix.Finding, "decision": "fix", "outcome": "fixed", "commit": sha, "dismissal_check": nil}
		if on.Commit != "" {
			e["lands_on"] = on.Doc()
		}
		add(e)
		on = Landing{Commit: sha, Fingerprints: []string{fix.Finding}}
		if s := steps[len(steps)-2].(obj); !slices.Contains(ledgerdoc.AsStrings(s["commits"]), sha) {
			s["commits"] = append(ledgerdoc.AsList(s["commits"]), sha)
		}
	}
	e := obj{"pass": q.Pass, "fingerprint": q.Finding, "path": q.Path, "decision": "fix", "outcome": "asked", "commit": nil, "dismissal_check": nil}
	if q.Injection {
		e["decision"], e["escalation"], e["outcome"] = "escalate", "person", "left"
	}
	if on.Commit != "" {
		e["lands_on"] = on.Doc()
	}
	if q.Redesigned != "" {
		e["redesigned_chain"] = q.Redesigned
	}
	if q.Redesign {
		e["redesign"] = true
	}
	add(e)
	l.doc["entries"] = entries
}

// answerSummary adds to out the answers the next pass carries out, and that the
// ledger was put back from its pull request.
func answerSummary(ledger, out obj) {
	due := dueAnswers(ledger)
	var answered []any
	for _, fp := range slices.Sorted(maps.Keys(due)) {
		answered = append(answered, due[fp].doc())
	}
	if len(answered) > 0 {
		out["answered"] = answered
	}
	if at := ledger["rebuilt"]; at != nil {
		out["rebuilt"] = at
	}
}
