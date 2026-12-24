package tests

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeGH stands in for `gh api` with a directory of issues: enough of the REST
// API for the helper, and a log of what it created.
const fakeGH = `#!/usr/bin/env python3
import json, os, re, sys
db = os.environ["FAKE_GH"]
args = sys.argv[2:]
method = args[args.index("-X") + 1] if "-X" in args else "GET"
path = next(a for a in args if a.startswith(("repos/", "orgs/")))
issues = json.load(open(db)) if os.path.exists(db) else []
if path.startswith("orgs/"):
    sys.exit(1)
body = json.load(sys.stdin) if "--input" in args else {}
def save():
    json.dump(issues, open(db, "w"))
m = re.search(r"issues/(\d+)", path)
if path.endswith("/comments"):
    issues[int(m[1]) - 1]["comments"].append(body["body"]); save(); print("{}")
elif m:
    issue = issues[int(m[1]) - 1]
    issue.update(body); save(); print(json.dumps(issue))
elif method == "POST":
    issue = dict(body, number=len(issues) + 1, comments=[], labels=[{"name": x} for x in body["labels"]])
    issues.append(issue); save(); print(json.dumps(issue))
else:
    print(json.dumps([issues]))
`

type fakeIssue struct {
	Title    string   `json:"title"`
	Body     string   `json:"body"`
	Comments []string `json:"comments"`
	Labels   []struct {
		Name string `json:"name"`
	} `json:"labels"`
}

// repoReview is one review driven through the rendered helper.
type repoReview struct {
	t                          *testing.T
	helper, work, checkout, db string
}

func (r repoReview) run(args ...string) (string, error) {
	r.t.Helper()
	out, err := exec.Command("python3", append([]string{r.helper, "-C", r.work}, args...)...).CombinedOutput()
	return string(out), err
}

func (r repoReview) must(want string, args ...string) string {
	r.t.Helper()
	out, err := r.run(args...)
	if err != nil || !strings.Contains(out, want) {
		r.t.Fatalf("review.py %v: %v, want %q in:\n%s", args, err, want, out)
	}
	return out
}

func (r repoReview) refuses(why string, args ...string) {
	r.t.Helper()
	if out, err := r.run(args...); err == nil || !strings.Contains(out, why) {
		r.t.Fatalf("review.py %v: %v, want a refusal naming %q, got:\n%s", args, err, why, out)
	}
}

func (r repoReview) save(name, body, want string) {
	r.t.Helper()
	path := filepath.Join(r.work, "draft", filepath.FromSlash(name))
	writeTestFile(r.t, path, body)
	if want == "" {
		r.must("saved", "save", path)
		return
	}
	r.refuses(want, "save", path)
}

func (r repoReview) issues() []fakeIssue {
	r.t.Helper()
	raw, err := os.ReadFile(r.db)
	if err != nil {
		r.t.Fatal(err)
	}
	var out []fakeIssue
	if err := json.Unmarshal(raw, &out); err != nil {
		r.t.Fatal(err)
	}
	return out
}

func writeTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func startRepoReview(t *testing.T) repoReview {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not on PATH")
	}
	tmp := t.TempDir()
	r := repoReview{
		t:        t,
		helper:   filepath.Join(renderStack(t, "repo-review"), ".claude/skills/repo-code-review/scripts/review.py"),
		work:     filepath.Join(tmp, "work"),
		checkout: filepath.Join(tmp, "checkout"),
		db:       filepath.Join(tmp, "issues.json"),
	}
	gh := filepath.Join(tmp, "bin", "gh")
	writeTestFile(t, gh, fakeGH)
	if err := os.Chmod(gh, 0o700); err != nil { // #nosec G302 -- the stand-in has to be executable
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(gh)+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_GH", r.db)

	origin := filepath.Join(tmp, "acme", "app.git")
	gitOut(t, tmp, "init", "-q", "--bare", origin)
	gitOut(t, tmp, "init", "-q", r.checkout)
	for _, kv := range [][2]string{{"user.name", "t"}, {"user.email", "t@example.com"}, {"commit.gpgsign", "false"}} {
		gitOut(t, r.checkout, "config", kv[0], kv[1])
	}
	writeTestFile(t, filepath.Join(r.checkout, "main.go"), "package main\n")
	gitOut(t, r.checkout, "add", "-A")
	gitOut(t, r.checkout, "commit", "-q", "-m", "init")
	gitOut(t, r.checkout, "remote", "add", "origin", origin)
	gitOut(t, r.checkout, "push", "-q", "origin", "HEAD:refs/heads/main")

	plan := filepath.Join(tmp, "plan.json")
	writeTestFile(t, plan, `{"repo": "acme/app", "commit": "HEAD", "branch": "code-review/x", "title": "Code review",
		"labels": [{"name": "area:cli", "when": "always"}],
		"units": [{"id": "app-bugs", "group": "Bugs", "paths": "main.go", "lenses": ["bugs"]}]}`)
	r.must("started acme/app#1", "init", plan, "--checkout", r.checkout)
	return r
}

const (
	twoFindings = `{"findings": [
		{"title": "A", "category": "bug", "severity": "high", "locations": ["main.go:1"], "description": "d", "evidence": "e"},
		{"title": "B", "category": "bug", "severity": "low", "locations": ["main.go"], "description": "d", "evidence": "e"}]}`
	confirmed = `{"verdict": "confirmed", "reason": "checked", "title": "A is broken", "summary": "s", "evidence": "e",
		"impact": "i", "direction": "d", "severity": "high", "category": "bug", "issue_type": "Bug",
		"locations": ["main.go:1"], "labels": ["area:cli"]}`
)

func TestTheRepoReviewStackRendersItsScripts(t *testing.T) {
	apply := renderStack(t, "repo-review")
	for file, want := range map[string]string{
		"SKILL.md":                   "name: repo-code-review",
		"scripts/review.workflow.js": "export const meta",
		"scripts/lenses.json":        `"bugs"`,
	} {
		if !strings.Contains(readRendered(t, apply, ".claude/skills/repo-code-review/"+file), want) {
			t.Errorf("%s does not hold %q", file, want)
		}
	}
	if _, err := os.Stat(filepath.Join(renderDefaultStack(t), ".claude/skills/repo-code-review")); !os.IsNotExist(err) {
		t.Errorf("the default stack renders repo-code-review, which a repo opts in to: %v", err)
	}
}

// Every step a unit goes through is checked against the state, so an agent
// that says it finished without finishing does not get the unit recorded.
func TestARepoReviewUnitIsRecordedOnlyWhenEveryStepIsSaved(t *testing.T) {
	r := startRepoReview(t)

	r.refuses("not reviewed", "done", "app-bugs")
	r.save("findings/app-bugs.json", strings.ReplaceAll(twoFindings, "main.go:1", "gone.go:1"), "does not exist")
	r.save("findings/app-bugs.json", twoFindings, "")
	r.save("verdicts/app-bugs/1.json", `{"verdict": "confirmed", "reason": "r"}`, "title")
	r.save("verdicts/app-bugs/1.json", strings.Replace(confirmed, `"s"`, `"s Co-Authored-By: x"`, 1), "credits no tool")
	r.refuses("finding 1 of app-bugs has no verdict", "done", "app-bugs")
	r.save("verdicts/app-bugs/1.json", confirmed, "")
	r.save("verdicts/app-bugs/2.json", `{"verdict": "refuted", "reason": "guarded"}`, "")
	r.refuses("confirmed and not filed", "done", "app-bugs")
	r.must("filed #2", "file", "app-bugs", "1")
	r.must("done app-bugs", "done", "app-bugs")
	r.refuses("completeness pass has not run", "finish")
	r.save("extras.json", `{"units": []}`, "")
	r.must("finished: 1 issues", "finish")

	issues := r.issues()
	if len(issues) != 2 {
		t.Fatalf("%d issues, want the control issue and one finding", len(issues))
	}
	control, filed := issues[0], issues[1]
	if !strings.Contains(control.Body, "- [x] `app-bugs`") || !strings.Contains(control.Body, "**Status:** complete") {
		t.Errorf("the control issue does not show the unit done:\n%s", control.Body)
	}
	if len(control.Comments) != 2 {
		t.Errorf("%d comments on the control issue, want the unit's and the summary", len(control.Comments))
	}
	var labels []string
	for _, l := range filed.Labels {
		labels = append(labels, l.Name)
	}
	if got := strings.Join(labels, " "); got != "code-review severity:high bug area:cli" {
		t.Errorf("labels = %q", got)
	}
	sha := gitOut(t, r.checkout, "rev-parse", "HEAD")
	if want := "https://github.com/acme/app/blob/" + sha + "/main.go#L1"; !strings.Contains(filed.Body, want) {
		t.Errorf("the issue does not link %s:\n%s", want, filed.Body)
	}
}

// A session that ends takes its disk with it, and a stale-branch cleanup takes
// the branch. The control issue alone is enough to go on.
func TestARepoReviewResumesFromItsControlIssueAlone(t *testing.T) {
	r := startRepoReview(t)
	r.save("findings/app-bugs.json", twoFindings, "")
	r.save("verdicts/app-bugs/1.json", confirmed, "")
	r.save("verdicts/app-bugs/2.json", `{"verdict": "refuted", "reason": "guarded"}`, "")
	r.must("filed #2", "file", "app-bugs", "1")
	r.must("done app-bugs", "done", "app-bugs")

	origin := gitOut(t, r.checkout, "remote", "get-url", "origin")
	gitOut(t, origin, "config", "uploadpack.allowAnySHA1InWant", "true")
	gitOut(t, r.checkout, "push", "-q", "origin", ":refs/heads/code-review/x")
	if err := os.RemoveAll(r.work); err != nil {
		t.Fatal(err)
	}
	r.refuses("holds no review", "status")
	r.must(`"done": true`, "open", "acme/app#1", "--checkout", r.checkout)
	if gitOut(t, r.checkout, "ls-remote", "origin", "refs/heads/code-review/x") == "" {
		t.Error("the deleted checkpoint branch was not restored")
	}
}

// A run cut off after GitHub created the issue and before that was recorded
// finds the issue again instead of filing a second one.
func TestARepoReviewDoesNotFileAFindingTwice(t *testing.T) {
	r := startRepoReview(t)
	r.save("findings/app-bugs.json", twoFindings, "")
	r.save("verdicts/app-bugs/1.json", confirmed, "")
	r.must("filed #2", "file", "app-bugs", "1")
	if err := os.Remove(filepath.Join(r.work, "state/filed/app-bugs/1.json")); err != nil {
		t.Fatal(err)
	}
	r.must("filed #2", "file", "app-bugs", "1")
	if n := len(r.issues()); n != 2 {
		t.Errorf("%d issues, want 2", n)
	}
}

// An origin URL can hold a token, and the state is pushed.
func TestARepoReviewKeepsTheRemoteURLOutOfItsState(t *testing.T) {
	r := startRepoReview(t)
	origin := gitOut(t, r.checkout, "remote", "get-url", "origin")
	raw, err := os.ReadFile(filepath.Join(r.work, "state/plan.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), strings.TrimSuffix(origin, ".git")) {
		t.Errorf("the pushed plan holds the remote's URL:\n%s", raw)
	}
}
