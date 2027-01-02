package tests

import (
	"bytes"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"go.vipengele.org/cli/spec"

	"go.pedromvgomes.dev/agentic-toolkit/backlog"

	"github.com/pedromvgomes/agentic-toolkit/internal/cli"
)

// running is the retired label every --full test retires, replaced by
// agtk:in-progress.
const running = "agtk:running"

// runAtTerminal runs agtk with args, as runBacklog does, with stdin presented
// as a terminal a person typed answer into.
func runAtTerminal(t *testing.T, answer string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var outBuf, errBuf bytes.Buffer
	env := isolatedEnv(t, t.TempDir(), strings.NewReader(answer), &outBuf, &errBuf)
	env.Terminal = func(s spec.Stream) bool { return s == spec.Stdin }
	code = cli.ExecuteApp(cli.Options{Env: env}, args)
	return code, outBuf.String(), errBuf.String()
}

// fullSync is the command every --full test runs.
var fullSync = []string{"backlog", "labels", "sync", "--repo", "o/r", "--full"}

// retiringRepo is a repository holding every canonical label, agtk:running,
// and items: #3, an open issue, and #4, an open pull request, both carrying
// agtk:running, and #5, a closed issue carrying it.
func retiringRepo() *labelsOnGitHub {
	return &labelsOnGitHub{
		repo:   "o/r",
		labels: append(backlog.Labels(), backlog.Label{Name: running, Color: "0e8a16"}),
		issues: []*labelledIssue{
			{number: 3, title: "first \"one\"", labels: []string{running}},
			{number: 4, title: "second", pullRequest: true, labels: []string{running}},
			{number: 5, title: "done", closed: true, labels: []string{running}},
		},
	}
}

func (l *labelsOnGitHub) hasLabel(name string) bool {
	return slices.ContainsFunc(l.labels, func(label backlog.Label) bool { return label.Name == name })
}

func (l *labelsOnGitHub) issue(number int) *labelledIssue {
	return l.issues[slices.IndexFunc(l.issues, func(i *labelledIssue) bool { return i.number == number })]
}

func TestLabelsSyncFullWithNothingToChangeSaysSoAndAsksNothing(t *testing.T) {
	withToken(t)
	repo := &labelsOnGitHub{repo: "o/r", labels: append(backlog.Labels(), backlog.Label{Name: "bug", Color: "d73a4a"})}
	fake := useGitHub(t, repo.handle)

	code, stdout, stderr := runAtTerminal(t, "y\n", fullSync...)
	if code != 0 {
		t.Fatalf("exit %d, stderr:\n%s", code, stderr)
	}
	if stderr != "" {
		t.Errorf("unexpected prompt on stderr: %q", stderr)
	}
	if stdout != "nothing to change on o/r\n" {
		t.Errorf("stdout = %q, want only that there is nothing to change", stdout)
	}
	if got := writes(fake); len(got) != 0 {
		t.Errorf("writes = %v, want none", got)
	}
}

func TestLabelsSyncFullPrintsEveryChangeBeforeAsking(t *testing.T) {
	withToken(t)
	repo := retiringRepo()
	stale := canonicalLabel(backlog.LabelBlocked)
	stale.Description = "out of date"
	repo.labels = append(canonicalExcept(backlog.LabelQueued, backlog.LabelBlocked), stale, backlog.Label{Name: running, Color: "0e8a16"})
	fake := useGitHub(t, repo.handle)

	code, stdout, stderr := runAtTerminal(t, "n\n", fullSync...)
	if code != 1 {
		t.Errorf("a declined run exited %d, want 1", code)
	}
	if stdout != "" {
		t.Errorf("declining the plan wrote to stdout: %q", stdout)
	}
	for _, want := range []string{
		"create " + backlog.LabelQueued,
		"update " + backlog.LabelBlocked,
		running,
		`#3 "first \"one\""`,
		`pull request #4 "second"`,
		"closed issues and pull requests carrying " + running + " lose it when it is deleted",
		"a Factory that still applies " + running + " by name fails",
		"Proceed? [y/N]",
	} {
		if !strings.Contains(stderr, want) {
			t.Errorf("the plan does not say %q:\n%s", want, stderr)
		}
	}
	if strings.Contains(stderr, "#5") {
		t.Errorf("the plan lists the closed issue as one to carry over:\n%s", stderr)
	}
	if strings.Index(stderr, "Proceed?") < strings.Index(stderr, "Factory") {
		t.Errorf("the question comes before the plan:\n%s", stderr)
	}
	if !strings.Contains(stderr, "nothing was changed") {
		t.Errorf("stderr does not say nothing was changed:\n%s", stderr)
	}
	if got := writes(fake); len(got) != 0 {
		t.Errorf("a declined run wrote %v", got)
	}
}

// Without a terminal to ask on, --full refuses before anything reaches
// GitHub, whatever stdin holds. Exit 1: the invocation is well formed, and
// exit 2 is a usage error (ADR 0036).
func TestLabelsSyncFullRefusesWithoutATerminal(t *testing.T) {
	withToken(t)
	repo := retiringRepo()
	fake := useGitHub(t, repo.handle)

	// runBacklog leaves StdinIsTerminal unset, so this is the default
	// answer for a stdin that is not the process's own.
	code, stdout, stderr := runBacklog(t, fullSync...)
	if code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
	if stdout != "" {
		t.Errorf("a refused run printed %q", stdout)
	}
	if !strings.Contains(stderr, "terminal") {
		t.Errorf("stderr does not say a terminal is needed:\n%s", stderr)
	}
	if len(fake.requests) != 0 {
		t.Errorf("a refused run made requests: %v", fake.requests)
	}
	if !repo.hasLabel(running) {
		t.Errorf("a refused run deleted %s", running)
	}
}

func TestLabelsSyncFullWritesNothingWithoutAYes(t *testing.T) {
	for name, answer := range map[string]string{
		"no": "n\n", "an empty line": "\n", "end of input": "", "anything else": "yep\n", "yes after a word": "ok yes\n",
	} {
		t.Run(name, func(t *testing.T) {
			withToken(t)
			repo := retiringRepo()
			repo.labels = canonicalExcept(backlog.LabelQueued)
			repo.labels = append(repo.labels, backlog.Label{Name: running, Color: "0e8a16"})
			fake := useGitHub(t, repo.handle)

			code, _, stderr := runAtTerminal(t, answer, fullSync...)
			if code != 1 {
				t.Errorf("exit %d, want 1", code)
			}
			if !strings.Contains(stderr, "nothing was changed on o/r") {
				t.Errorf("stderr does not say nothing was changed:\n%s", stderr)
			}
			if got := writes(fake); len(got) != 0 {
				t.Errorf("writes = %v, want none", got)
			}
		})
	}
}

// Every open item carrying the retired label gains its replacement, page two
// of the read included, before the label is deleted; the canonical labels are
// written before either.
func TestLabelsSyncFullOnYesCarriesEveryItemOverThenDeletes(t *testing.T) {
	for _, answer := range []string{"y\n", "Yes\n", "YES"} {
		t.Run(strings.TrimSpace(answer), func(t *testing.T) {
			withToken(t)
			repo := retiringRepo()
			repo.labels = append(canonicalExcept(backlog.LabelQueued), backlog.Label{Name: running, Color: "0e8a16"})
			for n := 10; n < 40; n++ {
				repo.issues = append(repo.issues, &labelledIssue{number: n, title: fmt.Sprintf("item %d", n), labels: []string{running, "bug"}})
			}
			fake := useGitHub(t, repo.handle)

			code, stdout, stderr := runAtTerminal(t, answer, fullSync...)
			if code != 0 {
				t.Fatalf("exit %d, stderr:\n%s\nstdout:\n%s", code, stderr, stdout)
			}

			if !strings.HasSuffix(stderr, "Proceed? [y/N] ") {
				t.Errorf("stderr does not end with the question: %q", stderr)
			}
			if !strings.HasPrefix(stdout, "created "+backlog.LabelQueued+"\n") {
				t.Errorf("stdout does not start with the first change: %q", stdout)
			}

			var open []int
			for _, issue := range repo.issues {
				if !issue.closed {
					open = append(open, issue.number)
				}
			}
			want := []string{"POST /repos/o/r/labels"}
			for _, n := range open {
				want = append(want, fmt.Sprintf("POST /repos/o/r/issues/%d/labels", n))
			}
			want = append(want, "DELETE /repos/o/r/labels/"+running)
			if got := writes(fake); fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("writes =\n%v\nwant\n%v", got, want)
			}
			if !slices.ContainsFunc(fake.requests, func(r string) bool {
				return strings.HasPrefix(r, "GET /repos/o/r/issues?") && strings.Contains(r, "page=2")
			}) {
				t.Errorf("the items were never read past page one: %v", fake.requests)
			}

			for _, n := range open {
				if !strings.Contains(stdout, fmt.Sprintf("carried over #%d: added %s in place of %s\n", n, backlog.LabelInProgress, running)) {
					t.Errorf("the summary does not list #%d as carried over:\n%s", n, stdout)
				}
				if labels := repo.issue(n).labels; !slices.Contains(labels, backlog.LabelInProgress) || slices.Contains(labels, running) {
					t.Errorf("#%d carries %v", n, labels)
				}
			}
			if !strings.Contains(stdout, "created "+backlog.LabelQueued+"\n") || !strings.Contains(stdout, "deleted "+running+"\n") {
				t.Errorf("the summary does not list the create and the delete:\n%s", stdout)
			}
			if repo.hasLabel(running) {
				t.Errorf("%s is still on the repository", running)
			}
			if labels := repo.issue(5).labels; len(labels) != 0 {
				t.Errorf("the closed issue carries %v, want nothing", labels)
			}
		})
	}
}

// A carry-over that fails leaves the retired label in place, so nothing loses
// its state, and stderr names the item it failed on.
func TestLabelsSyncFullLeavesALabelWhoseCarryOverFailsAndNamesTheIssue(t *testing.T) {
	withToken(t)
	repo := retiringRepo()
	repo.refuse = func(r *http.Request, name string) (int, string, bool) {
		if r.URL.Path == "/repos/o/r/issues/4/labels" {
			return 403, `{"message":"Resource not accessible by personal access token"}`, true
		}
		return 0, "", false
	}
	fake := useGitHub(t, repo.handle)

	code, stdout, stderr := runAtTerminal(t, "y\n", fullSync...)
	if code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
	if !strings.Contains(stdout, "carried over #3: ") {
		t.Errorf("the summary does not list the carry-over that succeeded:\n%s", stdout)
	}
	if !strings.Contains(stderr, "left "+running+" in place") || !strings.Contains(stderr, "#4") || !strings.Contains(stderr, "Resource not accessible") {
		t.Errorf("stderr does not name the label, the issue and GitHub's answer:\n%s", stderr)
	}
	if !strings.Contains(stderr, "left "+running+" in place: its replacement was not added to #4: \"") {
		t.Errorf("stderr does not say the replacement was not added to #4:\n%s", stderr)
	}
	for _, w := range writes(fake) {
		if strings.HasPrefix(w, "DELETE ") {
			t.Errorf("a failed carry-over went on to %s", w)
		}
	}
	if !repo.hasLabel(running) || !slices.Contains(repo.issue(4).labels, running) {
		t.Errorf("%s did not stay where it was", running)
	}
}

// A canonical label that fails to write stops the run before any carry-over
// or delete: a replacement that may not exist is never what an item is moved
// to.
func TestLabelsSyncFullCarriesNothingOverWhenACanonicalLabelFails(t *testing.T) {
	withToken(t)
	repo := retiringRepo()
	repo.labels = append(canonicalExcept(backlog.LabelInProgress), backlog.Label{Name: running, Color: "0e8a16"})
	repo.refuse = func(r *http.Request, name string) (int, string, bool) {
		if r.Method == http.MethodPost && name == backlog.LabelInProgress {
			return 403, `{"message":"Resource not accessible by personal access token"}`, true
		}
		return 0, "", false
	}
	fake := useGitHub(t, repo.handle)

	code, _, stderr := runAtTerminal(t, "y\n", fullSync...)
	if code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
	if !strings.Contains(stderr, "failed "+backlog.LabelInProgress+": ") {
		t.Errorf("stderr does not name the failed label:\n%s", stderr)
	}
	if got := writes(fake); len(got) != 1 || got[0] != "POST /repos/o/r/labels" {
		t.Errorf("writes = %v, want the one refused create", got)
	}
}

// Only a label agtk names as retired is deleted: an agtk: label a newer
// release made canonical is one this binary has never heard of (ADR 0034).
func TestLabelsSyncFullNeverDeletesAnAgtkLabelThatIsNeitherCanonicalNorRetired(t *testing.T) {
	withToken(t)
	repo := retiringRepo()
	repo.labels = append(repo.labels, backlog.Label{Name: "agtk:from-a-newer-release", Color: "ffffff"})
	repo.issues = append(repo.issues, &labelledIssue{number: 8, title: "newer", labels: []string{"agtk:from-a-newer-release"}})
	fake := useGitHub(t, repo.handle)

	code, stdout, stderr := runAtTerminal(t, "y\n", fullSync...)
	if code != 0 {
		t.Fatalf("exit %d, stderr:\n%s", code, stderr)
	}
	if strings.Contains(stdout+stderr, "agtk:from-a-newer-release") {
		t.Errorf("the plan or summary names a label it must leave alone:\n%s", stdout+stderr)
	}
	var deletes []string
	for _, w := range writes(fake) {
		if strings.HasPrefix(w, "DELETE ") {
			deletes = append(deletes, w)
		}
	}
	if want := []string{"DELETE /repos/o/r/labels/" + running}; fmt.Sprint(deletes) != fmt.Sprint(want) {
		t.Errorf("deletes = %v, want %v", deletes, want)
	}
	if !repo.hasLabel("agtk:from-a-newer-release") || !slices.Contains(repo.issue(8).labels, "agtk:from-a-newer-release") {
		t.Errorf("a label neither canonical nor retired was removed")
	}
}

// Plain sync, the mode every skill runs, deletes nothing and labels no issue,
// even on a repository holding a retired label in use.
func TestPlainLabelsSyncNeverDeletesARetiredLabel(t *testing.T) {
	withToken(t)
	repo := retiringRepo()
	repo.labels = append(canonicalExcept(backlog.LabelQueued), backlog.Label{Name: running, Color: "0e8a16"})
	fake := useGitHub(t, repo.handle)

	code, stdout, stderr := runAtTerminal(t, "y\n", "backlog", "labels", "sync", "--repo", "o/r")
	if code != 0 {
		t.Fatalf("exit %d, stderr:\n%s", code, stderr)
	}
	if stdout != "created "+backlog.LabelQueued+"\n" {
		t.Errorf("plain sync printed %q", stdout)
	}
	if got := writes(fake); len(got) != 1 || got[0] != "POST /repos/o/r/labels" {
		t.Errorf("writes = %v, want the one create", got)
	}
	if !repo.hasLabel(running) || !slices.Contains(repo.issue(3).labels, running) {
		t.Errorf("plain sync touched %s", running)
	}
}

// The plan is printed whole, one line per change in the order they are made:
// a missing canonical label is created, a stale one updated, one spelled in
// another case updated under its canonical name, and the retired label's open
// items each gain its replacement before it is deleted.
func TestLabelsSyncFullPrintsThePlanLineByLine(t *testing.T) {
	withToken(t)
	repo := retiringRepo()
	stale := canonicalLabel(backlog.LabelBlocked)
	stale.Description = "out of date"
	shouted := canonicalLabel(backlog.LabelFailed)
	shouted.Name = strings.ToUpper(backlog.LabelFailed)
	repo.labels = append(canonicalExcept(backlog.LabelQueued, backlog.LabelBlocked, backlog.LabelFailed),
		stale, shouted, backlog.Label{Name: running, Color: "0e8a16"})
	fake := useGitHub(t, repo.handle)

	code, stdout, stderr := runAtTerminal(t, "n\n", fullSync...)
	if code != 1 {
		t.Errorf("a declined run exited %d, want 1; stderr:\n%s", code, stderr)
	}
	want := "agtk backlog labels sync --full will change o/r:\n" +
		"  update " + backlog.LabelBlocked + "\n" +
		"  create " + backlog.LabelQueued + "\n" +
		"  update " + backlog.LabelFailed + " (renaming " + shouted.Name + ")\n" +
		"  retire " + running + ", replaced by " + backlog.LabelInProgress + ":\n" +
		"    add " + backlog.LabelInProgress + ` to issue #3 "first \"one\""` + "\n" +
		"    add " + backlog.LabelInProgress + ` to pull request #4 "second"` + "\n" +
		"    then delete " + running + "\n" +
		"    closed issues and pull requests carrying " + running + " lose it when it is deleted\n" +
		"    a Factory that still applies " + running + " by name fails once it is deleted\n" +
		"Proceed? [y/N] "
	if stdout != "" {
		t.Errorf("declining the plan wrote to stdout: %q", stdout)
	}
	if !strings.HasPrefix(stderr, want) {
		t.Errorf("stderr =\n%s\nwant prefix\n%s", stderr, want)
	}
	if got := writes(fake); len(got) != 0 {
		t.Errorf("a declined run wrote %v", got)
	}
}

// A retired label no open item carries is still planned for deletion, and the
// plan says no item carries it rather than listing none silently.
func TestLabelsSyncFullPlanSaysWhenNoOpenItemCarriesARetiredLabel(t *testing.T) {
	withToken(t)
	repo := retiringRepo()
	repo.issues = []*labelledIssue{{number: 5, title: "done", closed: true, labels: []string{running}}}
	useGitHub(t, repo.handle)

	code, stdout, stderr := runAtTerminal(t, "n\n", fullSync...)
	if code != 1 {
		t.Errorf("a declined run exited %d, want 1; stderr:\n%s", code, stderr)
	}
	want := "agtk backlog labels sync --full will change o/r:\n" +
		"  retire " + running + ", replaced by " + backlog.LabelInProgress + ":\n" +
		"    no open issue or pull request carries it\n" +
		"    then delete " + running + "\n" +
		"    closed issues and pull requests carrying " + running + " lose it when it is deleted\n" +
		"    a Factory that still applies " + running + " by name fails once it is deleted\n" +
		"Proceed? [y/N] "
	if stdout != "" {
		t.Errorf("declining the plan wrote to stdout: %q", stdout)
	}
	if !strings.HasPrefix(stderr, want) {
		t.Errorf("stderr =\n%s\nwant prefix\n%s", stderr, want)
	}
}

// GitHub answering the delete with 404 means the label is already gone, which
// is what the delete was for: the run counts it deleted and succeeds.
func TestLabelsSyncFullCountsADeleteAnsweredNotFoundAsDeleted(t *testing.T) {
	withToken(t)
	repo := retiringRepo()
	repo.refuse = func(r *http.Request, name string) (int, string, bool) {
		if r.Method == http.MethodDelete && name == running {
			return 404, `{"message":"Not Found"}`, true
		}
		return 0, "", false
	}
	useGitHub(t, repo.handle)

	code, stdout, stderr := runAtTerminal(t, "y\n", fullSync...)
	if code != 0 {
		t.Fatalf("exit %d, stderr:\n%s\nstdout:\n%s", code, stderr, stdout)
	}
	if !strings.Contains(stdout, "deleted "+running+"\n") {
		t.Errorf("the summary does not list %s as deleted:\n%s", running, stdout)
	}
	if !strings.HasSuffix(stderr, "Proceed? [y/N] ") {
		t.Errorf("unexpected output after the prompt: %q", stderr)
	}
}

// Any other failed delete leaves the label in place and fails the run.
func TestLabelsSyncFullLeavesALabelWhoseDeleteFails(t *testing.T) {
	withToken(t)
	repo := retiringRepo()
	repo.refuse = func(r *http.Request, name string) (int, string, bool) {
		if r.Method == http.MethodDelete && name == running {
			return 500, `{"message":"Server Error"}`, true
		}
		return 0, "", false
	}
	useGitHub(t, repo.handle)

	code, stdout, stderr := runAtTerminal(t, "y\n", fullSync...)
	if code != 1 {
		t.Errorf("exit %d, want 1; stderr:\n%s", code, stderr)
	}
	if strings.Contains(stdout, "deleted "+running) {
		t.Errorf("the summary lists %s as deleted:\n%s", running, stdout)
	}
	if !strings.Contains(stderr, "left "+running+" in place") || !strings.Contains(stderr, "Server Error") {
		t.Errorf("stderr does not name the label and GitHub's answer:\n%s", stderr)
	}
	if !strings.Contains(stderr, "left "+running+" in place: \"") {
		t.Errorf("stderr does not quote GitHub's answer straight after the label:\n%s", stderr)
	}
	if strings.Contains(stderr, "its replacement was not added") {
		t.Errorf("stderr claims a replacement was not added for a failed delete:\n%s", stderr)
	}
	if !repo.hasLabel(running) {
		t.Errorf("%s was removed", running)
	}
}
