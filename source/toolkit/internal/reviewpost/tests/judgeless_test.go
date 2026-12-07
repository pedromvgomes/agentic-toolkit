package tests

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-driver/agentictest"

	"github.com/pedromvgomes/agentic-toolkit/internal/githubapp"
	"github.com/pedromvgomes/agentic-toolkit/internal/review"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewpost"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewrun"
)

// judgeLess is a review of a panel with no judge that set validate: false:
// its reviewer answered, and its findings are the review, unchecked by
// choice.
func judgeLess(findings ...reviewrun.Finding) *reviewrun.Review {
	r := reviewWith(findings...)
	r.Validates, r.Validated, r.Good = false, false, nil
	return r
}

// A panel that opted out of validation asked for its findings unchecked, so
// the posted review does not report that as a gap.
func TestAReviewThatOptedOutOfValidationDoesNotSayItsFindingsWereNotChecked(t *testing.T) {
	payload, _ := reviewpost.Build(judgeLess(finding("a.go", at(10), at(10), "correctness")), pr, added)
	if strings.Contains(payload.Body, "not checked") {
		t.Errorf("a panel that opted out of validation reports unchecked findings:\n%s", payload.Body)
	}
}

// A panel that asked for validation and got none still says so.
func TestAReviewWhoseValidatorDidNotAnswerSaysItsFindingsWereNotChecked(t *testing.T) {
	r := reviewWith(finding("a.go", at(10), at(10), "correctness"))
	r.Validates, r.Validated = true, false
	payload, _ := reviewpost.Build(r, pr, added)
	if !strings.Contains(payload.Body, "These findings were not checked") {
		t.Errorf("a review whose validator did not answer does not say so:\n%s", payload.Body)
	}
}

// A judge-less review whose reviewers answered and whose threads were read is
// complete under the same rules as a judged one, and has no praise to list.
func TestAJudgeLessReviewIsCompleteAndHasNoGoodSection(t *testing.T) {
	r := judgeLess(finding("a.go", at(10), at(10), "correctness"))
	if marker := markerOf(t, r); !marker.Complete || len(marker.Findings) != 1 {
		t.Errorf("marker = %+v, want a complete record of one finding", marker)
	}
	payload, _ := reviewpost.Build(r, pr, added)
	if strings.Contains(payload.Body, "What's good") {
		t.Errorf("a review with nothing praised carries the section:\n%s", payload.Body)
	}

	r.Reports = append(r.Reports, reviewrun.RunReport{
		Label: "security", Role: reviewrun.RoleReviewer, Provider: "claudecode",
		Report: reviewrun.Unavailable("timed out"),
	})
	if markerOf(t, r).Complete {
		t.Error("a judge-less review missing a reviewer records itself as complete")
	}
}

// A judge-less, one-reviewer panel that opts out of validation, reviewed in a
// posting context end to end through the real driver: the one reviewer run is
// the review, the posted body says nothing about unchecked findings, and its
// marker reads complete.
func TestAJudgeLessReviewPostsItsReviewersFindingsEndToEnd(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(path, body string) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-b", "main")
	git("config", "user.email", "test@example.invalid")
	git("config", "user.name", "Test")
	git("config", "commit.gpgsign", "false")
	write(review.ManifestRelPath, `version: 1
reviewers:
  unified: {provider: claudecode, model: opus, prompt: "builtin:unified"}
panels:
  solo: {reviewers: [unified], validate: false}
defaults: {worktree: solo, pr: solo}
`)
	write("a.go", "package main\n\nfunc main() {}\n")
	git("add", "-A")
	git("commit", "-m", "base")
	base := git("rev-parse", "HEAD")
	write("a.go", "package main\n\nfunc main() { panic(\"boom\") }\n")
	git("add", "-A")
	git("commit", "-m", "the change")
	head := git("rev-parse", "HEAD")

	fake := (&agentictest.Fake{Stdout: `{"type":"result","subtype":"success","is_error":false,` +
		`"session_id":"s","result":"","structured_output":{"findings":[{"path":"a.go","start_line":3,"end_line":3,` +
		`"category":"correctness","severity":"RED","confidence":"high","issue":"main panics",` +
		`"failure_scenario":"any run of the program","evidence":"func main() { panic(\"boom\") }","suggestion":""}],"attacks":[]}}`}).Build(t)

	out, err := reviewrun.Run(context.Background(), reviewrun.Options{
		Dir: dir, Base: base, Head: head, Context: review.ContextPR, Binary: fake.Path(),
		Threads: reviewrun.ThreadsRead(nil),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Available || len(out.Findings) != 1 {
		t.Fatalf("available %v, findings %+v: %s", out.Available, out.Findings, out.Reason)
	}

	pull := githubapp.PullRequest{Number: 1, BaseSHA: base, HeadSHA: head}
	payload, place := reviewpost.Build(out, pull, reviewpost.AddedLines{"a.go": {3: true}})
	if len(place.Inline) != 1 {
		t.Errorf("the finding was not posted inline: %+v", place)
	}
	if strings.Contains(payload.Body, "not checked") {
		t.Errorf("a panel that opted out of validation reports unchecked findings:\n%s", payload.Body)
	}
	marker, ok := reviewrun.ParseReviewMarker(payload.Body)
	if !ok || !marker.Complete || marker.Head != head {
		t.Errorf("marker = %+v (parsed %v), want a complete review of %s", marker, ok, head)
	}
}
