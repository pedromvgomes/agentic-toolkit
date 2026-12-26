package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
	"github.com/pedromvgomes/agentic-toolkit/internal/review"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewrun"
)

// stackedPR is pull request 7 above another in a stack that lands on main. The
// pull request below, on the branch lower, weakens every kind of rule, and main
// has moved on since the stack left it.
type stackedPR struct {
	t            *testing.T
	origin, work *notesRepo
	// landing is where the stack left main, tip where main is now, lower and
	// head the commits the two pull requests are at.
	landing, tip, lower, head string
}

func newStackedPR(t *testing.T) *stackedPR {
	t.Helper()
	isolatedCache(t)
	s := &stackedPR{t: t, origin: newNotesRepo(t), work: newNotesRepo(t)}
	rules := func(who, panel, exclude, floor string) {
		s.origin.write(review.ManifestRelPath, fmt.Sprintf(`version: 1
reviewers:
  correctness: {provider: claudecode, model: sonnet, prompt: "./reviewer.md"}
panels:
  %[1]s: {reviewers: [correctness], validate: false}
defaults: {worktree: %[1]s, pr: %[1]s}
exclude: [%[2]q]
approval: {floor: %[3]s}
`, panel, exclude, floor))
		s.origin.write(review.ManifestDir+"/reviewer.md", who+" PROMPT\n")
		s.origin.write(review.NotesDir+"/rules.md", who+" NOTE\n")
		s.origin.write(ConfigFileName, "stacks:\n  - ./.agentic-toolkit/catalog/stacks/team.yaml\n")
		s.origin.write(".agentic-toolkit/catalog/stacks/team.yaml", "review-notes:\n  - git\n")
		s.origin.write(stackNoteFile, who+" STACK NOTE\n")
		s.origin.write("docs/THREAT_MODEL.md", who+" DOCUMENT\n")
	}
	rules("LANDING", "strict", "vendor/**", "AMBER")
	s.landing = s.origin.commit("landing")
	gitIn(t, s.origin.dir, "checkout", "-q", "-b", "lower")
	rules("LOWER", "lax", "upper.go", "RED")
	s.origin.write("lower.go", "package a\n")
	s.lower = s.origin.commit("lower")
	gitIn(t, s.origin.dir, "checkout", "-q", "-b", "upper")
	s.origin.write("upper.go", "package a\n\nvar upper = 1\n")
	s.head = s.origin.commit("upper")
	gitIn(t, s.origin.dir, "update-ref", "refs/pull/7/head", s.head)
	gitIn(t, s.origin.dir, "checkout", "-q", "main")
	rules("TIP", "tip", "upper.go", "RED")
	s.tip = s.origin.commit("main moves on")

	dir := s.work.dir
	gitIn(t, dir, "remote", "add", "origin", s.origin.dir)
	gitIn(t, dir, "fetch", "--quiet", "origin", s.landing)
	gitIn(t, dir, "reset", "--quiet", "--hard", s.landing)
	gitIn(t, dir, "config", "remote.origin.url", "git@github.com:acme/widgets.git")
	gitIn(t, dir, "config", "url."+s.origin.dir+".insteadOf", "git@github.com:acme/widgets.git")
	return s
}

// inStack is what GitHub reports of a stack landing on ref, whose base commit it
// may leave null, so only the ref says where that is.
func inStack(ref string) string {
	return fmt.Sprintf(`, "stack": {"base": {"ref": %q, "sha": null}}`, ref)
}

// rest answers the pull request's REST reads, with base as the branch it is
// compared with and stack as inStack renders it, or empty outside a stack.
func (s *stackedPR) rest(base, baseSHA, head, stack string) stubDoer {
	return stubDoer{
		"/repos/acme/widgets/installation":    `{"id": 99}`,
		"/app/installations/99/access_tokens": `{"token": "ghs_x", "expires_at": "2999-01-01T00:00:00Z"}`,
		"/repos/acme/widgets/pulls/7": fmt.Sprintf(
			`{"number": 7, "state": "open", "base": {"sha": %q, "ref": %q}, "head": {"sha": %q, "ref": "upper"}%s}`,
			baseSHA, base, head, stack),
		"/repos/acme/widgets/collaborators/owner/permission": `{"permission": "admin", "role_name": "admin"}`,
	}
}

// upper answers for the upper pull request in its stack.
func (s *stackedPR) upper() stubDoer { return s.rest("lower", s.lower, s.head, inStack("main")) }

func (s *stackedPR) seam(rest stubDoer, reviews string) clientSeam {
	return clientSeam{dir: registration(s.t), doer: &graphQLDoer{rest: rest, reviews: reviews, threads: noThreads}}
}

// prepared is what a run hands its engine, the plan and threat model that
// prepares, and what the run wrote and established.
type prepared struct {
	opts     reviewrun.Options
	plan     *reviewrun.Plan
	document string
	out      string
	res      reviewRunResult
}

// review runs the review of pull request 7 up to its panel.
func (s *stackedPR) review(seam clientSeam, flags runFlags) prepared {
	s.t.Helper()
	var (
		got prepared
		out bytes.Buffer
		err error
	)
	flags.noPost = true
	env := &Env{Stdin: strings.NewReader(""), Stdout: &out, Stderr: io.Discard, WorkDir: s.work.dir}
	got.res, err = reviewChange(context.Background(), env, reviewTarget{pr: 7}, flags, seam,
		func(_ context.Context, opts reviewrun.Options) (*reviewrun.Review, error) {
			plan, _, _, root, err := reviewrun.Prepare(opts)
			if err != nil {
				return nil, err
			}
			defer func() { _ = root.Close() }()
			doc, err := os.ReadFile(filepath.Join(root.BaseDocs, "docs", "THREAT_MODEL.md"))
			got.opts, got.plan, got.document = opts, plan, string(doc)
			return reviewFor(true), err
		})
	if err != nil {
		s.t.Fatal(err)
	}
	got.out = out.String()
	return got
}

// The pull request below is unmerged work, so nothing it says of how changes are
// judged binds the one above, on the first review and on a narrowed one alike.
func TestAStackedPullRequestIsJudgedByTheBranchTheStackLandsOn(t *testing.T) {
	s := newStackedPR(t)
	check := func(t *testing.T, got prepared) {
		t.Helper()
		if got.opts.RulesBase != s.landing || got.opts.DocsBase != s.tip || got.res.DocsBase != s.tip {
			t.Errorf("rules base %s, documents at %s, recorded %s; want %s and the tip %s",
				got.opts.RulesBase, got.opts.DocsBase, got.res.DocsBase, s.landing, s.tip)
		}
		if got.opts.Base != s.lower || got.opts.OriginBase != s.lower {
			t.Errorf("the change is measured from %s and its origin from %s, want the branch below at %s",
				got.opts.Base, got.opts.OriginBase, s.lower)
		}
		if got.plan.Panel != "strict" || got.document != "TIP DOCUMENT\n" {
			t.Errorf("panel %q, document %q", got.plan.Panel, got.document)
		}
		rules, change, _ := strings.Cut(got.plan.Runs[0].Prompt, "# The change")
		for _, want := range []string{"LANDING PROMPT", "LANDING NOTE", "LANDING STACK NOTE"} {
			if !strings.Contains(rules, want) {
				t.Errorf("the reviewer is not given %q", want)
			}
		}
		if strings.Contains(rules, "LOWER") || strings.Contains(rules, "TIP") {
			t.Errorf("the reviewer is given another branch's rules:\n%s", rules)
		}
		if !strings.Contains(change, "var upper = 1") || strings.Contains(change, "lower.go") {
			t.Errorf("the diff is not the upper branch's own:\n%s", change)
		}
	}

	first := s.review(s.seam(s.upper(), reviewsOf()), runFlags{json: true})
	check(t, first)
	if !strings.Contains(first.out, fmt.Sprintf(`"rules_base": %q`, s.landing)) {
		t.Errorf("the document does not name the rules base:\n%s", first.out)
	}

	gitIn(t, s.origin.dir, "checkout", "-q", "upper")
	s.origin.write("upper.go", "package a\n\nvar upper = 1\nvar more = 2\n")
	pushed := s.origin.commit("a fix")
	gitIn(t, s.origin.dir, "update-ref", "refs/pull/7/head", pushed)
	again := s.review(s.seam(s.rest("lower", s.lower, pushed, inStack("main")), reviewedBy(s.head, true)), runFlags{})
	if again.opts.Since != s.head {
		t.Errorf("the second review reads on from %q, want %s", again.opts.Since, s.head)
	}
	check(t, again)
}

// A Stack that cannot be resolved at the rules base is reported there, not at
// the branch the change is compared with.
func TestAStackedPullRequestsStackErrorNamesTheRulesBase(t *testing.T) {
	s := newStackedPR(t)
	gitIn(t, s.origin.dir, "checkout", "-q", "upper")
	s.origin.write(".agentic-toolkit/catalog/stacks/team.yaml", "review-notes:\n  - absent\n")
	broken := s.origin.commit("a stack naming no note")
	s.origin.write("upper.go", "package a\n\nvar upper = 2\n")
	head := s.origin.commit("a change on top")
	gitIn(t, s.origin.dir, "update-ref", "refs/heads/broken", broken)
	gitIn(t, s.origin.dir, "update-ref", "refs/pull/7/head", head)

	env := &Env{Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: io.Discard, WorkDir: s.work.dir}
	_, err := reviewChange(context.Background(), env, reviewTarget{pr: 7}, runFlags{noPost: true},
		s.seam(s.rest("lower", s.lower, head, inStack("broken")), reviewsOf()),
		func(context.Context, reviewrun.Options) (*reviewrun.Review, error) { return reviewFor(true), nil })
	if err == nil || !strings.Contains(err.Error(), "at the rules base") || strings.Contains(err.Error(), "origin base") {
		t.Errorf("error = %v", err)
	}
}

// The lowest of a stack is compared with the branch it lands on, so it is
// reviewed as a pull request in no stack is.
func TestAPullRequestComparedWithItsLandingBranchHasNoRulesBase(t *testing.T) {
	s := newStackedPR(t)
	alone := s.review(s.seam(s.rest("main", s.tip, s.head, ""), reviewsOf()), runFlags{json: true})
	lowest := s.review(s.seam(s.rest("main", s.tip, s.head, inStack("main")), reviewsOf()), runFlags{json: true})

	if alone.opts.RulesBase != "" || alone.opts.Base != s.landing || alone.opts.DocsBase != s.tip || alone.plan.Panel != "strict" {
		t.Errorf("outside a stack: rules base %q, base %s, documents at %s, panel %q",
			alone.opts.RulesBase, alone.opts.Base, alone.opts.DocsBase, alone.plan.Panel)
	}
	if !reflect.DeepEqual(alone.opts, lowest.opts) || alone.out != lowest.out {
		t.Errorf("the lowest of a stack is reviewed as %+v, want %+v", lowest.opts, alone.opts)
	}
	if strings.Contains(alone.out, "rules_base") {
		t.Errorf("a document names a rules base there is none of:\n%s", alone.out)
	}

	// The same pull request outside its stack is judged by the branch it names,
	// which is what makes the rules below worth ignoring.
	below := s.review(s.seam(s.rest("lower", s.lower, s.head, ""), reviewsOf()), runFlags{})
	if below.opts.RulesBase != "" || below.opts.DocsBase != s.lower || below.plan.Panel != "lax" {
		t.Errorf("on an unstacked branch: rules base %q, documents at %s, panel %q",
			below.opts.RulesBase, below.opts.DocsBase, below.plan.Panel)
	}
}

func (s *stackedPR) explain(rest stubDoer) (explainOutJSON, error) {
	s.t.Helper()
	var out bytes.Buffer
	env := &Env{Stdin: strings.NewReader(""), Stdout: &out, Stderr: io.Discard, WorkDir: s.work.dir}
	err := codeReviewExplain(context.Background(), env, reviewTarget{pr: 7, context: "worktree"}, true, s.seam(rest, reviewsOf()))
	var got explainOutJSON
	if err == nil {
		err = json.Unmarshal(out.Bytes(), &got)
	}
	return got, err
}

func TestExplainAnswersForAStackedPullRequestByTheLandingBranch(t *testing.T) {
	s := newStackedPR(t)
	got, err := s.explain(s.upper())
	if err != nil {
		t.Fatal(err)
	}
	if got.Panel.Name != "strict" || got.RulesBase != s.landing || got.Change.Files != 1 || len(got.Change.Excluded) != 0 {
		t.Errorf("panel %q, rules base %q, change %+v", got.Panel.Name, got.RulesBase, got.Change)
	}
	if got, err = s.explain(s.rest("lower", s.lower, s.head, "")); err != nil || got.Panel.Name != "lax" || got.RulesBase != "" {
		t.Errorf("outside a stack: panel %q, rules base %q, %v", got.Panel.Name, got.RulesBase, err)
	}
}

// approve asks to approve the pull request rest describes, whose review filed an
// AMBER finding nobody marked a false positive.
func (s *stackedPR) approve(rest stubDoer) (string, *approvalDoer, error) {
	s.t.Helper()
	const fp = "aaaaaaaaaaaa"
	marker := reviewrun.ReviewMarker{Head: s.head, Complete: true, Findings: []reviewrun.MarkedFinding{answerable(fp, review.SeverityAmber)}}
	doer := &approvalDoer{rest: rest, graphql: []string{reviewsAnswer(s.head, marker.Render()), threadsAnswer(agtkThread(fp, true))}}
	out, err := approvePR(s.t, s.work.dir, clientSeam{dir: registration(s.t), doer: doer})
	return out, doer, err
}

// The branch below raises the floor past the finding, which would approve the
// change above it.
func TestAStackedPullRequestIsApprovedAtTheLandingBranchsFloor(t *testing.T) {
	s := newStackedPR(t)
	if out, doer, err := s.approve(s.upper()); err == nil || doer.posted != "" || !strings.Contains(out, "aaaaaaaaaaaa") {
		t.Errorf("a finding at the landing branch's floor did not block approval: %v\n%s", err, out)
	}
	if out, doer, err := s.approve(s.rest("lower", s.lower, s.head, "")); err != nil || doer.posted == "" {
		t.Errorf("outside a stack the base's own floor does not decide: %v\n%s", err, out)
	}
}

// The branch below is never a stand-in for a landing branch that cannot be
// resolved: the review it would give looks like any other.
func TestAStackWhoseLandingBranchCannotBeResolvedIsRefused(t *testing.T) {
	s := newStackedPR(t)
	gitIn(t, s.origin.dir, "checkout", "-q", "--orphan", "unrelated")
	s.origin.commit("no history in common")

	for _, branch := range []string{"gone", "unrelated"} {
		rest := s.rest("lower", s.lower, s.head, inStack(branch))
		engine := &cannedEngine{review: reviewFor(true)}
		_, _, run := reviewWith(t, s.work.dir, reviewTarget{pr: 7}, runFlags{noPost: true}, s.seam(rest, reviewsOf()), engine)
		_, explain := s.explain(rest)
		_, doer, approve := s.approve(rest)
		for command, err := range map[string]error{"run": run, "explain": explain, "approve": approve} {
			if err == nil || !strings.Contains(err.Error(), branch+", the branch") {
				t.Errorf("%s with the landing branch %s: %v", command, branch, err)
			}
		}
		if len(engine.calls) != 0 || doer.posted != "" {
			t.Errorf("a stack landing on %s ran a panel or was approved", branch)
		}
	}
}

// Merging the landing branch into the upper one moves the rules and leaves the
// diff's base where it was, so only the rules base tells the earlier review was
// held to other rules.
func TestAReReviewReadsTheWholeChangeWhenTheRulesBaseMoved(t *testing.T) {
	r := buildScopeRepo(t)
	target := func(landingTip, rulesBase string) *pullRequestTarget {
		return &pullRequestTarget{
			pr:         githubapp.PullRequest{Number: 7, HeadSHA: r.merged, BaseSHA: r.base, BaseRef: "lower", StackBaseRef: "main"},
			mergeBase:  r.base,
			landingTip: landingTip, rulesBase: rulesBase,
		}
	}
	reviews := []githubapp.SubmittedReview{completeReviewOf(r.reviewed)}

	moved := chooseScope(r.dir, target(r.newerBase, r.newerBase), reviews, nil, false)
	if moved.since != "" || !strings.Contains(moved.reason, "main, the branch the stack lands on, was merged in") {
		t.Errorf("a rules base that moved gave since %q, reason %q", moved.since, moved.reason)
	}
	if kept := chooseScope(r.dir, target(r.base, r.base), reviews, nil, false); kept.since != r.reviewed {
		t.Errorf("a rules base that stayed gave since %q, reason %q", kept.since, kept.reason)
	}
}

// A rules base that cannot be anchored names no commit for the rules to be read
// at.
func TestARulesBaseThatNamesNoCommitIsRefused(t *testing.T) {
	work, _, _ := prRepo(t)
	for ref, want := range map[string]string{"": "names no ref", "gone": "anchor it to the head"} {
		got, err := resolveRulesBase(work, reviewTarget{rulesBaseNamed: true, rulesBase: ref, head: "HEAD"})
		if got != "" || err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("rules base %q gave %q, err %v", ref, got, err)
		}
	}
}
