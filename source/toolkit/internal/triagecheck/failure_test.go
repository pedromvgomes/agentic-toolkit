package triagecheck

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/ledgerdoc"
	"github.com/pedromvgomes/agentic-toolkit/internal/reviewloop"
)

// attempt runs f and returns what it printed alongside the error it returned.
func (r *repo) attempt(f func(Options) (int, error)) (result, error) {
	r.t.Helper()
	var stdout, stderr bytes.Buffer
	code, err := f(Options{Dir: r.dir, Stdout: &stdout, Stderr: &stderr})
	return result{code, stdout.String(), stderr.String()}, err
}

func acceptIn(phase, fp string) func(Options) (int, error) {
	return func(o Options) (int, error) { return Accept(o, AcceptOptions{Phase: phase, Fingerprint: fp}) }
}

// unrecordedClaim is a pass's documents claiming fp-1 accepted while the
// owner never recorded it.
func (r *repo) unrecordedClaim() RecordOptions {
	return RecordOptions{Phase: "local",
		Findings: r.doc("review.json", obj{"findings": []any{finding("fp-1", "RED")}}),
		Report:   r.doc("report.json", obj{"entries": []any{acceptance("fp-1", "none")}})}
}

// readOnlyLedgerDir makes the ledger's directory unwritable for the rest of
// the test, so a save into it fails.
func (r *repo) readOnlyLedgerDir() {
	r.t.Helper()
	if os.Geteuid() == 0 {
		r.t.Skip("root writes into a directory whatever its mode")
	}
	dir := filepath.Dir(r.ledgerFile())
	if err := os.Chmod(dir, 0o500); err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _ = os.Chmod(dir, 0o750) })
}

// unbornHead deletes the branch's ref, so HEAD still names the branch and
// the ledger is still found, while git cannot resolve HEAD to a commit.
func (r *repo) unbornHead() {
	r.t.Helper()
	r.git("update-ref", "-d", "refs/heads/feat")
}

// wantGitRefusal fails unless res is the refusal of a git call that could
// not resolve HEAD.
func wantGitRefusal(t *testing.T, what string, res result) {
	t.Helper()
	if res.code != 1 || !strings.HasPrefix(res.stderr, "refused: git rev-parse HEAD: fatal: ") || res.stdout != "" {
		t.Errorf("%s exited %d:\n%s%s", what, res.code, res.stdout, res.stderr)
	}
}

// Every command that writes the ledger is keyed by branch, so on a detached
// HEAD each is refused before it reads or writes anything.
func TestEveryWriterRefusesADetachedHead(t *testing.T) {
	r := newRepo(t)
	r.git("checkout", "--quiet", "--detach")
	const detached = "refused: HEAD is detached: the ledger is keyed by branch\n"
	wantFailure(t, "begin on a detached HEAD", r.begin(reviewloop.BeginOptions{}), detached)
	wantFailure(t, "accept on a detached HEAD", r.run(acceptIn("local", "fp-1")), detached)
	if _, err := os.Stat(filepath.Join(r.dir, ".git", "agtk-review-ledger")); !os.IsNotExist(err) {
		t.Errorf("a refused command wrote under the git directory: %v", err)
	}
}

// A ledger whose lock cannot be opened is neither read nor written: each
// writer fails naming the lock, and no ledger appears.
func TestAWriterThatCannotOpenTheLockFails(t *testing.T) {
	for _, c := range []struct {
		name string
		run  func(r *repo) func(Options) (int, error)
	}{
		{"begin", func(r *repo) func(Options) (int, error) {
			return func(o Options) (int, error) {
				return reviewloop.Begin(o, reviewloop.BeginOptions{Phase: "local", Step: "pass", Max: reviewloop.Cap})
			}
		}},
		{"record", func(r *repo) func(Options) (int, error) {
			return func(o Options) (int, error) { return Record(o, r.unrecordedClaim()) }
		}},
		{"accept", func(r *repo) func(Options) (int, error) { return acceptIn("local", "fp-1") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRepo(t)
			if err := os.MkdirAll(r.ledgerFile()+".lock", 0o750); err != nil {
				t.Fatal(err)
			}
			res, err := r.attempt(c.run(r))
			if err == nil || !strings.Contains(err.Error(), "the ledger's lock ") ||
				!strings.Contains(err.Error(), filepath.Join("agtk-review-ledger", "feat", "local.json.lock")) {
				t.Fatalf("%s with a directory at the lock returned %v (exit %d):\n%s", c.name, err, res.code, res.stderr)
			}
			if _, err := os.Stat(r.ledgerFile()); !os.IsNotExist(err) {
				t.Errorf("%s wrote a ledger it held no lock on: %v", c.name, err)
			}
		})
	}
}

// An acceptance whose HEAD git cannot resolve is refused and recorded
// nowhere: a record names the commit it was made at.
func TestAnAcceptanceAtAnUnresolvableHeadIsRefused(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.unbornHead()
	wantGitRefusal(t, "accept at an unborn HEAD", r.run(acceptIn("local", "fp-1")))
	if got := ledgerdoc.AsList(r.ledger()["acceptances"]); len(got) != 0 {
		t.Errorf("an acceptance at an unborn HEAD was recorded: %v", got)
	}
}

// A ledger holding a recorded step is checked against the branch's history
// before anything reads it, so begin, accept and raise are refused while
// git cannot resolve HEAD, and the ledger is left as it was rather than set aside.
func TestALedgerWithStepsIsNotReadAtAnUnresolvableHead(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.mustRecordPass([]any{}, []any{})
	before, err := os.ReadFile(r.ledgerFile())
	if err != nil {
		t.Fatal(err)
	}
	r.unbornHead()
	wantGitRefusal(t, "begin at an unborn HEAD", r.begin(reviewloop.BeginOptions{}))
	wantGitRefusal(t, "accept at an unborn HEAD", r.run(acceptIn("local", "fp-1")))
	wantGitRefusal(t, "raise at an unborn HEAD", r.raise(reviewloop.Cap))
	if after, err := os.ReadFile(r.ledgerFile()); err != nil || !bytes.Equal(after, before) {
		t.Errorf("the ledger changed (%v):\n%s\nwant:\n%s", err, after, before)
	}
}

// Noting a claimed acceptance names the HEAD it was claimed at, so a record
// whose HEAD git cannot resolve is refused and notes nothing.
func TestARefusedAcceptanceIsNotNotedAtAnUnresolvableHead(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.unbornHead()
	wantGitRefusal(t, "record at an unborn HEAD", r.record(r.unrecordedClaim()))
	ledger := r.ledger()
	if got := ledgerdoc.AsList(ledger["refused_acceptances"]); len(got) != 0 {
		t.Errorf("a claim was noted at an unborn HEAD: %v", got)
	}
	if ledger["open"] == nil {
		t.Error("the refused record closed the step")
	}
}

// An acceptance that cannot be saved fails the command and leaves the ledger
// without it, so the owner is never told an acceptance holds that does not.
func TestAnAcceptanceThatCannotBeSavedFails(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.readOnlyLedgerDir()
	res, err := r.attempt(acceptIn("local", "fp-1"))
	if err == nil || res.stdout != "" {
		t.Fatalf("an unsaved acceptance exited %d, %v:\n%s", res.code, err, res.stdout)
	}
	if got := ledgerdoc.AsList(r.ledger()["acceptances"]); len(got) != 0 {
		t.Errorf("an unsaved acceptance is in the ledger: %v", got)
	}
}

// A refused report whose claimed acceptance cannot be noted fails the command
// before it prints the refusal, so no account names a note the ledger lacks.
func TestARefusedAcceptanceThatCannotBeNotedFails(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.readOnlyLedgerDir()
	res, err := r.attempt(func(o Options) (int, error) { return Record(o, r.unrecordedClaim()) })
	if err == nil || res.stderr != "" {
		t.Fatalf("an unsaved note exited %d, %v:\n%s", res.code, err, res.stderr)
	}
	if got := ledgerdoc.AsList(r.ledger()["refused_acceptances"]); len(got) != 0 {
		t.Errorf("an unsaved note is in the ledger: %v", got)
	}
}

// gh that cannot be run for an issue's read fails the acceptance tracked by
// it as a form error naming why, the same as gh answering with no issue.
func TestAnIssueGhCannotRunForIsRefused(t *testing.T) {
	r := newRepo(t)
	// Answering the repository's name, gh empties its own script, so the
	// issue's read finds a program that cannot be executed.
	r.withGH(`: > "$0"; echo owner/repo; exit 0`, labelled("open"))
	r.mustBegin("pass")
	r.accept("fp-1")
	res := r.recordPass([]any{finding("fp-1", "RED")}, []any{acceptance("fp-1", "owner/repo#7")})
	want := refusedReport("fp-1: could not confirm issue owner/repo#7 exists: fork/exec " +
		filepath.Join(r.bin, "gh") + ": exec format error")
	wantFailure(t, "an issue gh cannot run for", res, want)
}

// A pass that landed fixes is read up to HEAD, so status is refused while git
// cannot resolve HEAD.
func TestAPhaseWithFixesIsNotReadAtAnUnresolvableHead(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	fix := r.commit("a.go", 1)
	r.mustRecordPass([]any{finding("fp-1", "RED")}, []any{fixedBy("fp-1", fix)})
	r.unbornHead()
	wantGitRefusal(t, "status at an unborn HEAD", r.run(func(o Options) (int, error) { return reviewloop.Status(o, "local") }))
}

// A pass's findings are placed at the head its open step holds, and git empties
// the file `--output` names, so a ledger whose head reads as that option is
// refused and the file keeps its contents.
func TestALedgerWhoseHeadReadsAsAnOptionIsRefused(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	r.mustRecordPass([]any{finding("fp-1", "RED")}, []any{fixedBy("fp-1", r.commit("a.go", 1))})
	r.mustBegin("pass")
	kept := filepath.Join(t.TempDir(), "kept")
	if err := os.WriteFile(kept, []byte("kept\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.editLedger(func(ledger map[string]any) { ledger["open"].(map[string]any)["head"] = "--output=" + kept })
	res := r.recordPass([]any{finding("fp-2", "RED")}, []any{dismissal("fp-2")})
	if want := "unreadable: the open step 'head' is '--output=" + kept + "', not a full commit id"; res.code != 1 || !strings.Contains(res.stderr, want) {
		t.Errorf("record exited %d, want 1 and %q:\n%s", res.code, want, res.stderr)
	}
	if body, err := os.ReadFile(kept); err != nil || string(body) != "kept\n" {
		t.Errorf("the file holds %q (%v), want its contents kept", body, err)
	}
}

// A capped phase lists the commits since its last pass began, so a last pass
// whose start git cannot find refuses status rather than listing none.
func TestACappedPhaseWhoseLastPassStartIsUnknownIsRefused(t *testing.T) {
	r := newRepo(t)
	if res := r.begin(reviewloop.BeginOptions{Max: 1}); res.code != 0 {
		t.Fatalf("begin exited %d:\n%s", res.code, res.stderr)
	}
	fix := r.commit("a.go", 1)
	r.mustRecordPass([]any{finding("fp-1", "RED")}, []any{fixedBy("fp-1", fix)})
	unknown := strings.Repeat("0", 40)
	r.editLedger(func(ledger map[string]any) {
		steps := ledger["steps"].([]any)
		steps[len(steps)-1].(map[string]any)["head_before"] = unknown
	})
	res := r.run(func(o Options) (int, error) { return reviewloop.Status(o, "local") })
	if res.code != 1 || !strings.HasPrefix(res.stderr, "refused: git rev-list --reverse --first-parent --end-of-options "+unknown+".."+fix+": ") || res.stdout != "" {
		t.Errorf("status of a capped phase whose last pass began at an unknown commit exited %d:\n%s%s", res.code, res.stdout, res.stderr)
	}
}

// A report that does not hold together and claims no unrecorded acceptance
// notes nothing, so refusing it writes nothing to the ledger.
func TestARefusedReportClaimingNoAcceptanceWritesNothing(t *testing.T) {
	r := newRepo(t)
	r.mustBegin("pass")
	before, err := os.Stat(r.ledgerFile())
	if err != nil {
		t.Fatal(err)
	}
	bytesBefore, err := os.ReadFile(r.ledgerFile())
	if err != nil {
		t.Fatal(err)
	}
	res, err := r.attempt(func(o Options) (int, error) {
		return Record(o, RecordOptions{Phase: "local",
			Findings: r.doc("review.json", obj{"findings": []any{finding("fp-1", "RED")}}),
			Report:   r.doc("report.json", obj{"entries": []any{}})})
	})
	if err != nil {
		t.Fatalf("refusing a report that notes nothing failed: %v", err)
	}
	after, err := os.Stat(r.ledgerFile())
	if err != nil {
		t.Fatal(err)
	}
	bytesAfter, err := os.ReadFile(r.ledgerFile())
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) || !bytes.Equal(bytesBefore, bytesAfter) {
		t.Error("refusing a report that notes nothing rewrote the ledger")
	}
	if res.code != 1 || !strings.HasPrefix(res.stderr, "refused: the report does not hold together") {
		t.Errorf("the report was not refused (exit %d):\n%s", res.code, res.stderr)
	}
}
