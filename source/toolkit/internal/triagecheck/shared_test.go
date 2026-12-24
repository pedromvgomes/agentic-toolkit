package triagecheck

import (
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
)

// A step of the pr phase opened in one clone is recorded from another, whose own
// untracked files are named and refuse nothing: the step cannot say which files
// the machine that opened it had. A tracked change is still refused.
func TestAPullRequestStepIsRecordedFromAnotherClone(t *testing.T) {
	r := newRepo(t)
	r.writeFile("here.txt", "of the first machine\n")
	r.beginIn("pr")
	other := r.clone()
	other.writeFile("there.txt", "of the second machine\n")
	sha := other.commitTracked("a.go", "fixed\n")
	red := []any{finding("fp-1", "RED")}

	other.writeFile("a.go", "changed\n")
	wantFailure(t, "a tracked change", other.recordIn("pr", red, []any{fixedBy("fp-1", sha)}),
		violating("the worktree holds changes no commit accounts for: M a.go"))
	other.git("checkout", "--quiet", "a.go")

	res := other.recordIn("pr", red, []any{fixedBy("fp-1", sha)})
	warning := "no commit holds these untracked files: there.txt"
	if res.code != 0 || res.stderr != "warning: "+warning+"\n" {
		t.Fatalf("the step was not recorded with a warning (exit %d):\n%s", res.code, res.stderr)
	}
	wantFields(t, "the record", res.out(t), map[string]any{"warnings": []any{warning}})

	r.git("pull", "--quiet", "origin", "feat")
	ledger, lost, err := reviewloop.Load(r.dir, "pr")
	if err != nil || ledger == nil {
		t.Fatalf("the first clone reads no ledger: %v %q", err, lost)
	}
	steps, err := ledger.Summary(nil)
	if err != nil {
		t.Fatal(err)
	}
	wantFields(t, "the phase", steps, map[string]any{"next": "review"})
	if e := ledger.Entries(); len(e) != 1 || e[0]["commit"] != sha {
		t.Errorf("the first clone reads the entries %v, want the fix %s", e, sha)
	}
}

// commitTracked commits path alone, so an untracked file stays one.
func (r *repo) commitTracked(path, body string) string {
	r.t.Helper()
	r.writeFile(path, body)
	r.git("commit", "--quiet", "-m", "fix: change "+path, path)
	return r.head()
}

// A pr step is recorded only from the branch's head on GitHub, and one refused for
// it stays open.
func TestAPullRequestStepIsRecordedOnlyAtTheHeadOnGitHub(t *testing.T) {
	r := newRepo(t)
	r.beginIn("pr")
	behind := r.clone()
	tip := r.head()
	sha := r.commit("a.go", 1)
	record := func(r *repo) result {
		return r.record(RecordOptions{Phase: "pr", Findings: r.doc("review.json", obj{"findings": []any{finding("fp-1", "RED")}}),
			Report: r.doc("report.json", obj{"entries": []any{fixedBy("fp-1", sha)}})})
	}
	wantFailure(t, "an unpushed fix", record(r),
		"refused: push first: feat is at "+tip[:12]+" on GitHub, and HEAD is "+sha[:12]+"\n")
	r.push()
	wantFailure(t, "a clone behind the branch", record(behind),
		"refused: pull first: feat is at "+sha[:12]+" on GitHub, and HEAD is "+tip[:12]+"\n")
	mustHold(t, record(r))
}

// A remote that cannot be reached fails the record, which never reads as a phase
// with no ledger.
func TestAPullRequestStepIsNotRecordedWhileTheRemoteCannotBeReached(t *testing.T) {
	r := newRepo(t)
	r.beginIn("pr")
	r.git("remote", "set-url", "origin", "file://"+r.files+"/none.git")
	res, err := r.attempt(func(o Options) (int, error) {
		return Record(o, RecordOptions{Phase: "pr", Findings: r.doc("review.json", obj{"findings": []any{}}),
			Report: r.doc("report.json", obj{"entries": []any{}})})
	})
	if said := res.stderr + errText(err); res.code == 0 && err == nil || !strings.Contains(said, "none.git") || strings.Contains(said, "no ledger") {
		t.Errorf("an unreachable remote exited %d: %s", res.code, said)
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// A fingerprint copied wrongly from its thread would leave a ledger no command can
// read, so nothing is saved: the step stays open for the right one, and what earlier
// passes recorded is still there.
func TestALedgerThatCouldNotBeReadBackIsNotSaved(t *testing.T) {
	r := newRepo(t)
	r.beginIn("pr")
	mustHold(t, r.recordIn("pr", []any{finding("fp-1", "RED")}, []any{fixedBy("fp-1", r.commit("a.go", 1))}))
	r.beginIn("pr")
	res := r.recordIn("pr", []any{finding("v1 0123456789ab", "GREEN")}, []any{})
	want := "nothing was saved, since the ledger could not be read back: entry 1 'fingerprint' is 'v1 0123456789ab', not a fingerprint"
	if res.code != 1 || !strings.HasPrefix(res.stderr, "refused: "+want) {
		t.Fatalf("record exited %d, want 1 and %q:\n%s", res.code, want, res.stderr)
	}
	ledger, lost, err := reviewloop.Load(r.dir, "pr")
	if err != nil || ledger == nil {
		t.Fatalf("the ledger is not there any more: %v %q", err, lost)
	}
	if open, ok := ledger.Open(); !ok || open.Pass != 2 || len(ledger.Entries()) != 1 {
		t.Errorf("the ledger holds %+v open and the entries %v, want pass 2 and the first pass's", open, ledger.Entries())
	}
	mustHold(t, r.recordIn("pr", []any{finding("0123456789ab", "GREEN")}, []any{}))
}
