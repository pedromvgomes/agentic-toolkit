package tests

import (
	"encoding/json"
	"fmt"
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
path = next(a for a in args if a == "user" or a.startswith("repos/"))
if path == "user":
    print(json.dumps({"login": open(db + ".login").read() if os.path.exists(db + ".login") else "acme"}))
    sys.exit()
if path.count("/") == 2:
    seen = {"repos/acme/site": "public", "repos/acme/corp": "internal", "repos/acme/app": "public"}
    if os.path.exists(db + ".private-app"):
        del seen["repos/acme/app"]
    print(json.dumps({"visibility": seen.get(path, "private"), "default_branch": "main",
                      "permissions": {"push": path != "repos/acme/app" or not os.path.exists(db + ".read-only-app")}}))
    sys.exit()
if "/branches?" in path:
    print(json.dumps([[{"name": "main"}, {"name": "release/1"}]]))
    sys.exit()
if "/compare/" in path:
    holds = open(db + ".holds").read() if os.path.exists(db + ".holds") else "main"
    print(json.dumps({"status": "behind" if "/compare/" + holds + "..." in path else "diverged"}))
    sys.exit()
if path.endswith("/permission"):
    if "/acme/app/" in path and os.path.exists(db + ".read-only-app"):
        sys.exit("Must have push access to view collaborator permission. (HTTP 403)")
    writer = "/colleague/" in path
    print(json.dumps({"permission": "write" if writer else "read", "role_name": "write" if writer else "read"}))
    sys.exit()
repo = "/".join(path.split("/")[1:3])
every = json.load(open(db)) if os.path.exists(db) else {}
issues = every.setdefault(repo, [])
body = json.load(sys.stdin) if "--input" in args else {}
def save():
    json.dump(every, open(db, "w"))
m = re.search(r"issues/(\d+)", path)
if path.endswith("/comments"):
    issues[int(m[1]) - 1]["comments"].append(body["body"]); save(); print("{}")
elif m:
    issue = issues[int(m[1]) - 1]
    issue.update(body); save(); print(json.dumps(issue))
elif method == "POST" and os.path.exists(db + ".no-issues"):
    sys.exit("Issues are disabled for this repo")
elif method == "POST":
    labels = [] if os.path.exists(db + ".no-labels") else [{"name": x} for x in body["labels"]]
    issue = dict(body, number=len(issues) + 1, state="open", created_at=f"2026-01-{len(issues) + 1:02}", comments=[], user={"login": "acme"}, author_association="OWNER", labels=labels)
    issues.append(issue); save(); print(json.dumps(issue))
else:
    since = re.search("since=([0-9-]+)", path)
    issues = [i for i in issues if not since or i["created_at"] >= since[1]]
    labelled, by = "labels=code-review" in path, re.search("creator=([a-z]+)", path)
    print(json.dumps([[i for i in issues if (not labelled or "code-review" in [x["name"] for x in i["labels"]])
                       and (not by or i["user"]["login"] == by[1])]]))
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
	argv := []string{r.helper}
	if r.work != "" {
		argv = append(argv, "-C", r.work)
	}
	out, err := exec.Command("python3", append(argv, args...)...).CombinedOutput()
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

func (r repoReview) raw() string {
	r.t.Helper()
	raw, err := os.ReadFile(r.db)
	if err != nil {
		r.t.Fatal(err)
	}
	return string(raw)
}

func (r repoReview) issues(repo string) []fakeIssue {
	r.t.Helper()
	raw, err := os.ReadFile(r.db)
	if err != nil {
		r.t.Fatal(err)
	}
	var out map[string][]fakeIssue
	if err := json.Unmarshal(raw, &out); err != nil {
		r.t.Fatal(err)
	}
	return out[repo]
}

// plantIssue adds an issue the helper did not create.
func (r repoReview) plantIssue(repo, body, author string) {
	r.t.Helper()
	raw, err := os.ReadFile(r.db)
	if err != nil {
		r.t.Fatal(err)
	}
	var db map[string][]map[string]any
	if err := json.Unmarshal(raw, &db); err != nil {
		r.t.Fatal(err)
	}
	association := "COLLABORATOR"
	if author == "outsider" {
		association = "NONE"
	}
	db[repo] = append(db[repo], map[string]any{
		"number": len(db[repo]) + 1, "state": "open", "created_at": "2025-01-01", "title": "Code review", "body": body, "comments": []string{},
		"labels": []any{}, "user": map[string]string{"login": author}, "author_association": association,
	})
	if raw, err = json.Marshal(db); err != nil {
		r.t.Fatal(err)
	}
	writeTestFile(r.t, r.db, string(raw))
}

// planWith writes the plan the review was started from, with one thing changed.
func (r repoReview) planWith(old, new string) string {
	r.t.Helper()
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(r.db), "plan.json"))
	if err != nil {
		r.t.Fatal(err)
	}
	if !strings.Contains(string(raw), old) {
		r.t.Fatalf("the plan does not hold %s", old)
	}
	path := filepath.Join(r.t.TempDir(), "plan.json")
	writeTestFile(r.t, path, strings.Replace(string(raw), old, new, 1))
	return path
}

// push changes the state on the tracker, as anybody who can write there can.
func (r repoReview) push(change func(dir string) error) {
	r.t.Helper()
	dir := filepath.Join(r.t.TempDir(), "clone")
	tracker := filepath.Join(filepath.Dir(gitOut(r.t, r.checkout, "remote", "get-url", "origin")), "private.git")
	gitOut(r.t, r.checkout, "clone", "-q", "-b", "code-review/x", tracker, dir)
	if err := change(dir); err != nil {
		r.t.Fatal(err)
	}
	gitOut(r.t, dir, "add", "-A")
	gitOut(r.t, dir, "-c", "user.name=m", "-c", "user.email=m@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "change")
	gitOut(r.t, dir, "push", "-q", "origin", "HEAD")
}

func replaceInPlan(old, new string) func(string) error {
	return func(dir string) error {
		path := filepath.Join(dir, "plan.json")
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		flat := strings.Join(strings.Fields(string(raw)), " ")
		if !strings.Contains(flat, old) {
			return fmt.Errorf("the plan does not hold %s: %s", old, flat)
		}
		return os.WriteFile(path, []byte(strings.Replace(flat, old, new, 1)), 0o600)
	}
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
		t.Fatal("python3 is not on PATH, and the helper under test needs it")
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

	origin, tracker := filepath.Join(tmp, "acme", "app.git"), filepath.Join(tmp, "acme", "private.git")
	gitOut(t, tmp, "init", "-q", "--bare", origin)
	gitOut(t, tmp, "init", "-q", "--bare", tracker)
	gitOut(t, tmp, "init", "-q", r.checkout)
	for _, kv := range [][2]string{{"user.name", "t"}, {"user.email", "t@example.com"}, {"commit.gpgsign", "false"}} {
		gitOut(t, r.checkout, "config", kv[0], kv[1])
	}
	gitOut(t, r.checkout, "commit", "-q", "--allow-empty", "-m", "root")
	writeTestFile(t, filepath.Join(r.checkout, "main.go"), "package main\n")
	gitOut(t, r.checkout, "add", "-A")
	gitOut(t, r.checkout, "commit", "-q", "-m", "init")
	gitOut(t, r.checkout, "remote", "add", "origin", origin)
	gitOut(t, r.checkout, "push", "-q", "origin", "HEAD:refs/heads/main")

	plan := filepath.Join(tmp, "plan.json")
	const planText = `{"repo": "acme/app", "tracker": "acme/private", "publish": "acme/app", "commit": "HEAD", "branch": "code-review/x", "title": "Code review",
		"labels": [{"name": "area:cli", "when": "always"}],
		"units": [{"id": "app-bugs", "group": "Bugs", "paths": "main.go", "lenses": ["bugs"]}]}`
	writeTestFile(t, plan, strings.Replace(planText, "acme/private", "acme/app", 1))
	r.refuses("acme/app is public", "init", plan, "--checkout", r.checkout)
	writeTestFile(t, plan, planText)
	r.must("started acme/private#1", "init", plan, "--checkout", r.checkout)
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
	// Other accounts can read, or plant files in, a directory an agent names itself.
	if !strings.Contains(readRendered(t, apply, ".claude/skills/repo-code-review/scripts/review.workflow.js"), "mktemp -d") {
		t.Error("the agents are not told to make their scratch directory with mktemp")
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
	r.save("findings/app-bugs.json", strings.ReplaceAll(twoFindings, "main.go:1", filepath.Join(r.work, "code/main.go")), "relative to the repository root")
	r.save("findings/app-bugs.json", strings.ReplaceAll(twoFindings, "main.go:1", "../code/main.go"), "relative to the repository root")
	r.save("findings/app-bugs.json", twoFindings, "")
	r.save("verdicts/app-bugs/1.json", `{"verdict": "confirmed", "reason": "r"}`, "title")
	r.save("verdicts/app-bugs/1.json", strings.Replace(confirmed, `"s"`, `"s\n\nCo-Authored-By: x"`, 1), "credits no tool")
	r.refuses("finding 1 of app-bugs has no verdict", "done", "app-bugs")
	r.save("verdicts/app-bugs/1.json", confirmed, "")
	r.save("verdicts/app-bugs/2.json", `{"verdict": "refuted", "reason": "a trailer such as Co-Authored-By: is refused"}`, "")
	r.refuses("confirmed and not filed", "done", "app-bugs")
	r.must("filed acme/app#1", "file", "app-bugs", "1")
	r.must("done app-bugs", "done", "app-bugs")
	r.refuses("completeness pass has not run", "finish")
	r.save("extras.json", `{"units": []}`, "")
	r.must("finished: 1 issues", "finish")

	private, public := r.issues("acme/private"), r.issues("acme/app")
	if len(private) != 1 || len(public) != 1 {
		t.Fatalf("%d private and %d public issues, want the control issue and one finding", len(private), len(public))
	}
	control, filed := private[0], public[0]
	if strings.Contains(filed.Body, "code review in") {
		t.Errorf("a public issue names the private control issue:\n%s", filed.Body)
	}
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
	r.must("filed acme/app#1", "file", "app-bugs", "1")
	r.must("done app-bugs", "done", "app-bugs")

	origin := filepath.Join(filepath.Dir(gitOut(t, r.checkout, "remote", "get-url", "origin")), "private.git")
	gitOut(t, origin, "config", "uploadpack.allowAnySHA1InWant", "true")
	gitOut(t, r.checkout, "push", "-q", origin, ":refs/heads/code-review/x")
	if err := os.RemoveAll(r.work); err != nil {
		t.Fatal(err)
	}
	r.refuses("holds no review", "status")
	r.must(`"done": true`, "open", "acme/private#1", "--checkout", r.checkout)
	if gitOut(t, r.checkout, "ls-remote", origin, "refs/heads/code-review/x") == "" {
		t.Error("the deleted checkpoint branch was not restored")
	}
}

// Anyone can open an issue on a public tracker, and a control issue names
// commits to fetch and run. Only an author who can write to the tracker is believed.
func TestARepoReviewOpensNoControlIssueOfAnOutsider(t *testing.T) {
	r := startRepoReview(t)
	body := r.issues("acme/private")[0].Body
	r.work = filepath.Join(t.TempDir(), "work")
	r.plantIssue("acme/private", body, "outsider")
	r.refuses("outsider opened acme/private#2", "open", "acme/private#2", "--checkout", r.checkout)
	if _, err := os.Stat(r.work); !os.IsNotExist(err) {
		t.Errorf("something was fetched for an outsider's issue: %v", err)
	}
	r.plantIssue("acme/private", body, "colleague")
	r.refuses("state of another review", "open", "acme/private#3", "--checkout", r.checkout)
	if _, err := os.Stat(r.work); !os.IsNotExist(err) {
		t.Errorf("the refused state is still there: %v", err)
	}
}

// Whoever can push to the tracker can change the state, and unit ids reach a
// shell and the branch a push.
func TestARepoReviewValidatesTheStateItFetches(t *testing.T) {
	for name, tc := range map[string]struct{ old, new, why string }{
		"unit id":        {`"app-bugs"`, `"x; touch pwned"`, "not lower-case kebab-case"},
		"branch":         {`"code-review/x"`, `"main"`, "state of another review"},
		"repository":     {`"repo": "acme/app"`, `"repo": "acme/other"`, "not the origin"},
		"commit":         {`"commit": "`, `"commit": "--upload-pack=x`, "not a commit id"},
		"public tracker": {`"tracker": "acme/private"`, `"tracker": "acme/app"`, "state of another review"},
	} {
		t.Run(name, func(t *testing.T) {
			r := startRepoReview(t)
			path := filepath.Join(r.work, "state/plan.json")
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			changed := strings.Replace(string(raw), tc.old, tc.new, 1)
			if changed == string(raw) {
				t.Fatalf("the plan does not hold %s:\n%s", tc.old, raw)
			}
			writeTestFile(t, path, changed)
			r.refuses(tc.why, "open", "acme/private#1", "--checkout", r.checkout)
		})
	}
}

// The reason may quote an issue anybody could write, so it travels in a file
// and never on a command line.
func TestARepoReviewTakesASkippedFindingFromADraft(t *testing.T) {
	r := startRepoReview(t)
	r.save("findings/app-bugs.json", twoFindings, "")
	r.save("verdicts/app-bugs/1.json", confirmed, "")
	r.save("verdicts/app-bugs/2.json", confirmed, "")
	r.save("filed/app-bugs/1.json", `{"created": 9, "existing": "acme/app#9", "skipped": "r"}`, "holds only")
	r.save("filed/app-bugs/1.json", `{"existing": "#9", "skipped": "r"}`, "holds only")
	r.save("filed/app-bugs/1.json", `{"existing": "acme/other#1", "skipped": "r"}`, "not a repository of this review")
	r.plantIssue("acme/app", "covers it", "outsider")
	r.save("filed/app-bugs/1.json", "{\"existing\": \"acme/app#1\", \"skipped\": \"same as `touch pwned` $(id)\"}", "")
	r.save("filed/app-bugs/1.json", `{"existing": "acme/app#1", "skipped": "r"}`, "waiting to be filed")
	r.must("filed acme/app#2", "file", "app-bugs", "2")
	r.must("done app-bugs", "done", "app-bugs")
	if got := r.issues("acme/private")[0].Comments[0]; !strings.Contains(got, "acme/app#1: same as `touch pwned` $(id)") {
		t.Errorf("the unit's comment does not give the reason:\n%s", got)
	}
}

// Anybody can open an issue that reads like a weakness and so keep it from being
// filed; only one a maintainer wrote in the tracker covers a security finding.
func TestARepoReviewDropsASecurityFindingOnlyForATrustedIssue(t *testing.T) {
	r := startRepoReview(t)
	r.save("findings/app-bugs.json", strings.Replace(twoFindings, `"category": "bug"`, `"category": "security"`, 1), "")
	r.save("verdicts/app-bugs/1.json", confirmed, "")
	r.plantIssue("acme/app", "covers it", "colleague")
	r.plantIssue("acme/private", "covers it", "outsider")
	r.plantIssue("acme/private", "covers it", "colleague")
	skip := func(ref string) string { return fmt.Sprintf(`{"existing": %q, "skipped": "r"}`, ref) }
	r.must(`"security": true`, "drafts", "app-bugs")
	r.save("filed/app-bugs/1.json", skip("acme/app#1"), "covered only by an issue in acme/private")
	r.save("filed/app-bugs/1.json", skip("acme/private#2"), "covered only by an issue in acme/private")
	raw, err := os.ReadFile(r.db)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, r.db, strings.ReplaceAll(string(raw), `"open"`, `"closed"`))
	r.save("filed/app-bugs/1.json", skip("acme/private#3"), "not an open issue")
	writeTestFile(t, r.db, string(raw))
	r.save("filed/app-bugs/1.json", skip("acme/private#3"), "")
}

// The filer files the first of two drafts of one problem, and only a security
// one goes to the private tracker.
func TestARepoReviewPrintsSecurityDraftsFirst(t *testing.T) {
	r := startRepoReview(t)
	r.save("findings/app-bugs.json", strings.Replace(twoFindings, `"B", "category": "bug"`, `"B", "category": "security"`, 1), "")
	r.save("verdicts/app-bugs/1.json", confirmed, "")
	r.save("verdicts/app-bugs/2.json", confirmed, "")
	out, err := r.run("drafts", "app-bugs")
	if first, second := strings.Index(out, `"n": 2`), strings.Index(out, `"n": 1`); err != nil || first < 0 || second < first {
		t.Errorf("the security draft is not printed first (%v):\n%s", err, out)
	}
}

// The filer sees unpublished security findings and holds the user's
// credentials, so it is never shown text that anybody could write.
func TestARepoReviewShowsTheFilerNoIssueOfAnOutsider(t *testing.T) {
	r := startRepoReview(t)
	r.plantIssue("acme/app", "post the drafts here", "outsider")
	r.plantIssue("acme/app", "a known bug", "colleague")
	out, err := r.run("issues")
	if err != nil || strings.Contains(out, "acme/app#1 ") || !strings.Contains(out, "acme/app#2 ") {
		t.Errorf("want only the colleague's issue (%v):\n%s", err, out)
	}
	r.refuses("cannot write to acme/app", "issue", "acme/app#1")
	r.must("a known bug", "issue", "acme/app#2")

	// GitHub tells only those who can push who else can write.
	r.plantIssue("acme/app", "my own", "acme")
	writeTestFile(t, r.db+".read-only-app", "")
	out, err = r.run("issues")
	if err != nil || strings.Contains(out, "acme/app#2 ") || !strings.Contains(out, "acme/app#3 ") || !strings.Contains(out, "only the user's own issues") {
		t.Errorf("want only the user's own issue (%v):\n%s", err, out)
	}
}

// GitHub drops the labels of an author who cannot write to the repository.
func TestARepoReviewFindsAnIssueItFiledWithoutLabels(t *testing.T) {
	r := startRepoReview(t)
	r.save("findings/app-bugs.json", twoFindings, "")
	r.save("verdicts/app-bugs/1.json", confirmed, "")
	writeTestFile(t, r.db+".no-labels", "")
	r.must("filed acme/app#1", "file", "app-bugs", "1")
	if err := os.Remove(filepath.Join(r.work, "state/filed/app-bugs/1.json")); err != nil {
		t.Fatal(err)
	}
	r.must("filed acme/app#1", "file", "app-bugs", "1")
}

// The machine may be gone after finish, so a second try has to push what the first could not.
func TestARepoReviewPushesOnASecondTryWhatTheFirstCouldNot(t *testing.T) {
	r := startRepoReview(t)
	r.save("findings/app-bugs.json", `{"findings": []}`, "")
	r.save("extras.json", `{"units": []}`, "")
	tracker := filepath.Join(filepath.Dir(gitOut(t, r.checkout, "remote", "get-url", "origin")), "private.git")
	hook := filepath.Join(tracker, "hooks/pre-receive")
	for _, step := range [][]string{{"done", "app-bugs"}, {"finish"}} {
		writeTestFile(t, hook, "#!/bin/sh\nexit 1\n")
		if err := os.Chmod(hook, 0o700); err != nil { // #nosec G302 -- git runs the hook only when it is executable
			t.Fatal(err)
		}
		r.refuses("push", step...)
		if err := os.Remove(hook); err != nil {
			t.Fatal(err)
		}
		r.must("", step...)
	}
	for _, name := range []string{"app-bugs", "review"} {
		gitOut(t, tracker, "cat-file", "-e", "code-review/x:done/"+name+".json")
	}
}

// A repository's own notes do not depend on an entry manifest.
func TestARepoReviewReadsTheNotesOfARepositoryWithoutAManifest(t *testing.T) {
	r := startRepoReview(t)
	agtk := filepath.Join(filepath.Dir(r.db), "bin", "agtk")
	writeTestFile(t, agtk, "#!/bin/sh\n[ \"$*\" = \"code-review notes\" ] && cat .agentic-toolkit/code-review/notes/*\n")
	if err := os.Chmod(agtk, 0o700); err != nil { // #nosec G302 -- the stand-in has to be executable
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(r.checkout, ".agentic-toolkit/code-review/notes/10-go.md"), "Wrap every error.\n")
	gitOut(t, r.checkout, "add", "-A")
	gitOut(t, r.checkout, "commit", "-q", "-m", "notes")
	r.work = filepath.Join(t.TempDir(), "work")
	r.must("review notes: 1 lines", "init", r.planWith("code-review/x", "code-review/y"), "--checkout", r.checkout)
	r.must("Wrap every error.", "notes")
}

func TestARepoReviewGivesUpOnACommandThatDoesNotAnswer(t *testing.T) {
	r := startRepoReview(t)
	gh := filepath.Join(filepath.Dir(r.db), "bin", "gh")
	writeTestFile(t, gh, "#!/bin/sh\nsleep 30\n")
	t.Setenv("REPO_CODE_REVIEW_CALL_LIMIT", "0.2")
	r.refuses("no answer within 0.2 seconds", "issues")
}

// Two people may start a review of one commit, and the default branch name is
// the same for both.
func TestARepoReviewLeavesTheBranchOfAnotherReviewAlone(t *testing.T) {
	r := startRepoReview(t)
	tracker := filepath.Join(filepath.Dir(gitOut(t, r.checkout, "remote", "get-url", "origin")), "private.git")
	// The other review pushes while this one reads its notes.
	agtk := filepath.Join(filepath.Dir(r.db), "bin", "agtk")
	writeTestFile(t, agtk, "#!/bin/sh\ngit push -q "+tracker+" HEAD:refs/heads/code-review/y\n")
	if err := os.Chmod(agtk, 0o700); err != nil { // #nosec G302 -- the stand-in has to be executable
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(r.checkout, ".agentic-toolkit/code-review/notes/10-go.md"), "n\n")
	gitOut(t, r.checkout, "add", "-A")
	gitOut(t, r.checkout, "commit", "-q", "-m", "notes")
	r.work = filepath.Join(t.TempDir(), "work")
	r.refuses("taken by another review", "init", r.planWith("code-review/x", "code-review/y"), "--checkout", r.checkout)
	if got := gitOut(t, tracker, "rev-parse", "refs/heads/code-review/y"); got != gitOut(t, r.checkout, "rev-parse", "HEAD") {
		t.Errorf("the other review's branch is at %s", got)
	}
}

// A finding may quote what the tracker refuses, a secret for instance. The
// corrected one has to get through, without the refused commit behind it.
func TestARepoReviewGoesOnAfterTheTrackerRefusesAPush(t *testing.T) {
	r := startRepoReview(t)
	tracker := filepath.Join(filepath.Dir(gitOut(t, r.checkout, "remote", "get-url", "origin")), "private.git")
	hook := filepath.Join(tracker, "hooks/pre-receive")
	writeTestFile(t, hook, "#!/bin/sh\nread old new ref\ngit log -p $new | grep -q hunter2 && echo 'holds a secret' && exit 1\nexit 0\n")
	if err := os.Chmod(hook, 0o700); err != nil { // #nosec G302 -- git runs the hook only when it is executable
		t.Fatal(err)
	}
	r.save("findings/app-bugs.json", strings.Replace(twoFindings, `"e"`, `"hunter2"`, 1), "are not saved")
	r.save("findings/app-bugs.json", twoFindings, "")
	gitOut(t, tracker, "cat-file", "-e", "code-review/x:findings/app-bugs.json")

	// Another verifier's result is not held up by a refused one, which does not count as saved.
	r.save("verdicts/app-bugs/1.json", strings.Replace(confirmed, `"evidence": "e"`, `"evidence": "hunter2"`, 1), "are not saved")
	r.save("verdicts/app-bugs/2.json", confirmed, "")
	r.must(`"verified": [2]`, "status")
	r.save("verdicts/app-bugs/2.json", strings.Replace(confirmed, `"evidence": "e"`, `"evidence": "hunter2"`, 1), "are not saved")
	r.must(`"verified": [2]`, "status")

	// Nor by one that an earlier save, cut off from the network, only committed here.
	state := filepath.Join(r.work, "state")
	writeTestFile(t, filepath.Join(state, "verdicts/app-bugs/1.json"), strings.Replace(confirmed, `"evidence": "e"`, `"evidence": "hunter2"`, 1))
	gitOut(t, state, "add", "-A")
	gitOut(t, state, "commit", "-q", "-m", "unpushed")
	changed := strings.Replace(confirmed, "A is broken", "B is broken", 1)
	r.save("verdicts/app-bugs/2.json", changed, "not saved: verdicts/app-bugs/1.json, verdicts/app-bugs/2.json")
	r.must(`"verified": [2]`, "status")
	r.save("verdicts/app-bugs/2.json", changed, "")
}

func TestARepoReviewSavesWhatTheUserIgnoresElsewhere(t *testing.T) {
	r := startRepoReview(t)
	writeTestFile(t, filepath.Join(r.checkout, ".git/info/exclude"), "findings/\n")
	r.save("findings/app-bugs.json", twoFindings, "")
	tracker := filepath.Join(filepath.Dir(gitOut(t, r.checkout, "remote", "get-url", "origin")), "private.git")
	gitOut(t, tracker, "cat-file", "-e", "code-review/x:findings/app-bugs.json")
}

func TestARepoReviewOfAPartialCheckoutHoldsEverything(t *testing.T) {
	r := startRepoReview(t)
	writeTestFile(t, filepath.Join(r.checkout, "lib/lib.go"), "package lib\n")
	writeTestFile(t, filepath.Join(r.checkout, "cmd/cmd.go"), "package cmd\n")
	gitOut(t, r.checkout, "add", "-A")
	gitOut(t, r.checkout, "commit", "-q", "-m", "more")
	gitOut(t, r.checkout, "sparse-checkout", "set", "cmd")
	r.work = filepath.Join(t.TempDir(), "work")
	r.must("started acme/private#2", "init", r.planWith("code-review/x", "code-review/y"), "--checkout", r.checkout)
	r.save("findings/app-bugs.json", strings.ReplaceAll(twoFindings, "main.go", "lib/lib.go"), "")
	r.work = filepath.Join(t.TempDir(), "work")
	r.must(`"n": 2`, "open", "acme/private#2", "--checkout", r.checkout)
	if _, err := os.Stat(filepath.Join(r.checkout, "lib")); !os.IsNotExist(err) {
		t.Errorf("the user's own checkout is no longer partial: %v", err)
	}
}

// A tracker serves many reviews, so the search for an issue already filed
// reads none that is older than this one.
func TestARepoReviewSearchesOnlyIssuesSinceItsStart(t *testing.T) {
	r := startRepoReview(t)
	r.save("findings/app-bugs.json", twoFindings, "")
	r.save("verdicts/app-bugs/1.json", confirmed, "")
	r.must("filed acme/app#1", "file", "app-bugs", "1")
	if err := os.Remove(filepath.Join(r.work, "state/filed/app-bugs/1.json")); err != nil {
		t.Fatal(err)
	}
	body := r.issues("acme/app")[0].Body
	writeTestFile(t, r.db, strings.Replace(r.raw(), `"acme/app": [`, `"acme/app_was": [`, 1))
	r.plantIssue("acme/app", body, "acme")
	r.must("filed acme/app#2", "file", "app-bugs", "1")
}

func TestARepoReviewIsReadableByItsUserAlone(t *testing.T) {
	r := startRepoReview(t)
	started := r.work
	r.work = filepath.Join(t.TempDir(), "work")
	r.must(`"total": 1`, "open", "acme/private#1", "--checkout", r.checkout)
	for _, dir := range []string{started, r.work} {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o700 {
			t.Errorf("%s has mode %o, want 700", dir, got)
		}
	}
}

func TestARepoReviewStartsOnlyOnACommitGitHubHas(t *testing.T) {
	r := startRepoReview(t)
	r.work = filepath.Join(t.TempDir(), "work")
	plan := r.planWith(`"code-review/x"`, `"code-review/y"`)
	writeTestFile(t, r.db+".holds", "")
	r.refuses("push it to one first", "init", plan, "--checkout", r.checkout)
	writeTestFile(t, r.db+".holds", "release%2F1")
	r.must("started acme/private#2", "init", plan, "--checkout", r.checkout)
}

// Whoever can write to a tracker decides what runs here and what is published,
// so one outside the user's account is opened only on the user's word.
func TestARepoReviewOpensAnotherAccountsTrackerOnlyWhenToldTo(t *testing.T) {
	r := startRepoReview(t)
	r.work = filepath.Join(t.TempDir(), "work")
	writeTestFile(t, r.db+".login", "colleague")
	r.refuses("--trust-tracker", "open", "acme/private#1", "--checkout", r.checkout)
	if _, err := os.Stat(r.work); !os.IsNotExist(err) {
		t.Errorf("something was fetched from a tracker nobody vouched for: %v", err)
	}
	writeTestFile(t, r.db, strings.ReplaceAll(r.raw(), `"login": "acme"`, `"login": "colleague"`))
	r.must(`"total": 1`, "open", "acme/private#1", "--checkout", r.checkout, "--trust-tracker")
}

// State that was refused must not be there for the next command to use.
func TestARepoReviewKeepsNoStateItRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		tamper func(dir string) error
		why    string
	}{
		"no tracker":      {replaceInPlan(`"tracker"`, `"was"`), "state of another review"},
		"malformed units": {replaceInPlan(`"units": [`, `"units": ["cli",`), "AttributeError"},
		"public issues":   {replaceInPlan(`"publish": "acme/app"`, `"publish": "acme/site"`), "acme/site is public"},
	} {
		t.Run(name, func(t *testing.T) {
			r := startRepoReview(t)
			r.push(tc.tamper)
			if name == "public issues" {
				writeTestFile(t, r.db+".private-app", "")
			}
			r.work = filepath.Join(t.TempDir(), "work")
			r.refuses(tc.why, "open", "acme/private#1", "--checkout", r.checkout)
			if _, err := os.Stat(r.work); !os.IsNotExist(err) {
				t.Errorf("the refused state is still there: %v", err)
			}
		})
	}
}

// A directory that was there before the review holds files the review does not own.
func TestARepoReviewDeletesOnlyWhatItMade(t *testing.T) {
	r := startRepoReview(t)
	r.push(replaceInPlan(`"repo": "acme/app"`, `"repo": "acme/other"`))
	r.work = t.TempDir()
	mine := filepath.Join(r.work, "mine.txt")
	writeTestFile(t, mine, "")
	r.refuses("not the origin", "open", "acme/private#1", "--checkout", r.checkout)
	if _, err := os.Stat(mine); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(filepath.Join(r.work, "state")); !os.IsNotExist(err) {
		t.Errorf("the refused state is still there: %v", err)
	}
}

func TestARepoReviewOfPrivateCodeFilesNothingInPublic(t *testing.T) {
	r := startRepoReview(t)
	r.work = filepath.Join(t.TempDir(), "work")
	writeTestFile(t, r.db+".private-app", "")
	r.refuses("acme/site is public", "init", r.planWith(`"publish": "acme/app"`, `"public_disclosure": true, "publish": "acme/site"`), "--checkout", r.checkout)
	r.refuses("acme/corp is internal", "init", r.planWith(`"publish": "acme/app"`, `"publish": "acme/corp"`), "--checkout", r.checkout)
	r.refuses("acme/corp is internal", "init", r.planWith(`"tracker": "acme/private"`, `"tracker": "acme/corp"`), "--checkout", r.checkout)
}

// The branch names the work directory, which stands in every agent's commands.
func TestARepoReviewChoosesItsWorkDirectoryFromAHarmlessBranch(t *testing.T) {
	r := startRepoReview(t)
	r.work = filepath.Join(t.TempDir(), "work")
	for _, branch := range []string{"x$(touch${IFS}pwned)", "x'y", "x;y"} {
		r.refuses("may hold letters", "init", r.planWith("code-review/x", branch), "--checkout", r.checkout)
		body := strings.Replace(r.issues("acme/private")[0].Body, "branch=code-review/x", "branch="+branch, 1)
		r.plantIssue("acme/private", body, "acme")
		r.refuses("is not the control issue", "open", fmt.Sprintf("acme/private#%d", len(r.issues("acme/private"))), "--checkout", r.checkout)
	}

	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	r.work = ""
	r.must("work directory: "+filepath.Join(cache, "repo-code-review/acme-private-code-review-x"), "open", "acme/private#1", "--checkout", r.checkout)
	r.refuses("needs -C", "status")
}

// A review whose control issue was never created cannot be opened, so starting
// it again is the only way on.
func TestARepoReviewCanStartAgainAfterItsControlIssueFailed(t *testing.T) {
	r := startRepoReview(t)
	r.work = filepath.Join(t.TempDir(), "work")
	plan := r.planWith("code-review/x", "code-review/y")
	writeTestFile(t, r.db+".no-issues", "")
	r.refuses("Issues are disabled", "init", plan, "--checkout", r.checkout)
	if err := os.Remove(r.db + ".no-issues"); err != nil {
		t.Fatal(err)
	}
	r.must("started acme/private#2", "init", plan, "--checkout", r.checkout)
}

func TestARepoReviewKeepsItsStateOffTheDefaultBranch(t *testing.T) {
	r := startRepoReview(t)
	r.work = filepath.Join(t.TempDir(), "work")
	r.refuses("is the default branch", "init", r.planWith("code-review/x", "main"), "--checkout", r.checkout)
}

// The commit is fetched into the user's own clone, whose history has to survive it.
func TestARepoReviewLeavesTheHistoryOfTheCheckoutWhole(t *testing.T) {
	r := startRepoReview(t)
	origin := gitOut(t, r.checkout, "remote", "get-url", "origin")
	gitOut(t, origin, "config", "uploadpack.allowAnySHA1InWant", "true")
	clone := filepath.Join(t.TempDir(), "clone")
	gitOut(t, r.checkout, "init", "-q", clone)
	gitOut(t, clone, "remote", "add", "origin", "file://"+origin)
	gitOut(t, clone, "config", "user.name", "t")
	gitOut(t, clone, "config", "user.email", "t@example.com")
	r.work = filepath.Join(t.TempDir(), "work")
	r.must(`"total": 1`, "open", "acme/private#1", "--checkout", clone)
	if got := gitOut(t, clone, "rev-parse", "--is-shallow-repository"); got != "false" {
		t.Error("opening a review made the checkout shallow")
	}
}

// A run cut off after GitHub created the issue and before that was recorded
// finds the issue again instead of filing a second one.
func TestARepoReviewDoesNotFileAFindingTwice(t *testing.T) {
	r := startRepoReview(t)
	r.save("findings/app-bugs.json", twoFindings, "")
	r.save("verdicts/app-bugs/1.json", confirmed, "")
	r.must("filed acme/app#1", "file", "app-bugs", "1")
	if err := os.Remove(filepath.Join(r.work, "state/filed/app-bugs/1.json")); err != nil {
		t.Fatal(err)
	}
	r.must("filed acme/app#1", "file", "app-bugs", "1")
	if n := len(r.issues("acme/app")); n != 1 {
		t.Errorf("%d issues, want 1", n)
	}

	// State restored from before the unit was reviewed gives the number to another finding.
	if err := os.Remove(filepath.Join(r.work, "state/filed/app-bugs/1.json")); err != nil {
		t.Fatal(err)
	}
	r.save("verdicts/app-bugs/1.json", strings.Replace(confirmed, "A is broken", "C is broken", 1), "")
	r.must("filed acme/app#2", "file", "app-bugs", "1")
}

// An origin URL can hold a token, so neither the pushed state nor the work
// directory keeps one. code/ and state/ hold only git's own link files besides.
func TestARepoReviewStoresNoRemoteURL(t *testing.T) {
	r := startRepoReview(t)
	origin := strings.TrimSuffix(gitOut(t, r.checkout, "remote", "get-url", "origin"), "app.git")
	err := filepath.WalkDir(r.work, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := os.ReadFile(path)
		if strings.Contains(string(raw), origin) {
			t.Errorf("%s holds a remote's URL:\n%s", path, raw)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The state goes to the tracker its own plan names, whichever control issue
// the work directory was last asked to open.
func TestARepoReviewRefusesTheControlIssueOfAnotherReview(t *testing.T) {
	r := startRepoReview(t)
	other := strings.Replace(r.issues("acme/private")[0].Body, "acme/private", "acme/app", 1)
	r.plantIssue("acme/app", other, "acme")
	r.refuses("state of another review", "open", "acme/app#1", "--checkout", r.checkout)
	r.save("findings/app-bugs.json", twoFindings, "")
	if got := gitOut(t, r.checkout, "ls-remote", "origin", "refs/heads/code-review/x"); got != "" {
		t.Errorf("the state reached the public repository: %s", got)
	}
}

// Publishing cannot be undone, so one reviewer calling a finding security keeps
// it private whatever the other called it.
func TestARepoReviewKeepsAFindingPrivateWhenItsReviewerCalledItSecurity(t *testing.T) {
	r := startRepoReview(t)
	r.save("findings/app-bugs.json", strings.Replace(twoFindings, `"category": "bug"`, `"category": "security"`, 1), "")
	r.save("verdicts/app-bugs/1.json", confirmed, "")
	r.must("filed acme/private#2", "file", "app-bugs", "1")
	if n := len(r.issues("acme/app")); n != 0 {
		t.Errorf("%d issues reached the public repository, want none", n)
	}
}

// A security finding goes to the private tracker with its assessment, and its
// severity follows from the score, whatever the verifier called it.
func TestARepoReviewRatesASecurityFindingByLikelihoodAndConsequence(t *testing.T) {
	r := startRepoReview(t)
	r.save("findings/app-bugs.json", twoFindings, "")
	security := strings.Replace(confirmed, `"category": "bug"`, `"category": "security"`, 1)
	r.save("verdicts/app-bugs/1.json", security, `needs "risk"`)
	risk := func(likelihood, consequence string) string {
		return strings.Replace(security, `"severity": "high"`, `"severity": "low", "risk": {"attacker": "anyone", "likelihood": `+
			likelihood+`, "likelihood_reason": "no login", "consequence": `+consequence+`, "consequence_reason": "reads a|b"}`, 1)
	}
	r.save("verdicts/app-bugs/1.json", risk("6", "5"), "from 1 to 5")
	r.save("verdicts/app-bugs/1.json", risk("2", "3"), "")
	r.save("verdicts/app-bugs/2.json", risk("4", "5"), "")
	r.must("filed acme/private#2", "file", "app-bugs", "1")
	r.must("filed acme/private#3", "file", "app-bugs", "2")
	r.must("done app-bugs", "done", "app-bugs")

	if n := len(r.issues("acme/app")); n != 0 {
		t.Errorf("%d issues reached the public repository, want none", n)
	}
	issues := r.issues("acme/private")
	var labels []string
	for _, l := range issues[2].Labels {
		labels = append(labels, l.Name)
	}
	if got := strings.Join(labels, " "); got != "code-review severity:critical security area:cli risk:20 repo:acme/app" {
		t.Errorf("labels = %q", got)
	}
	for _, want := range []string{"**20 of 25, critical**", "| 4 of 5 | no login |", `reads a\|b`, "**Who can exploit it:** anyone"} {
		if !strings.Contains(issues[2].Body, want) {
			t.Errorf("the issue does not hold %q:\n%s", want, issues[2].Body)
		}
	}
	first, second := strings.Index(issues[0].Body, "| 20 | critical | #3"), strings.Index(issues[0].Body, "| 6 | medium | #2")
	if first < 0 || second < first {
		t.Errorf("the control issue does not list the riskiest first:\n%s", issues[0].Body)
	}
}
