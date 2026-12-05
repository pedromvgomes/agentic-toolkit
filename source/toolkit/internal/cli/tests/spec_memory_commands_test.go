package tests

import (
	"bytes"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/cli"
)

// memoryScenario is one memory command line run against both fronts.
type memoryScenario struct {
	name string
	// repo lays out a fresh working directory and returns it.
	repo     func(t *testing.T) string
	args     []string
	wantCode int
	// wantOut is text both fronts must print to stdout, empty for none.
	wantOut string
}

// emptyMemoryProject is a repo that has not adopted memory.
func emptyMemoryProject(t *testing.T) string {
	t.Helper()
	return memoryProject(t, "stacks: []\n")
}

// readMemoryProject is a repo with one anchored note, indexed.
func readMemoryProject(t *testing.T) string {
	t.Helper()
	work := hitsProject(t)
	if _, _, err := runCLI(t, work, "memory", "index"); err != nil {
		t.Fatalf("memory index: %v", err)
	}
	return work
}

// staleMemoryProject is readMemoryProject with a file the note anchors edited.
func staleMemoryProject(t *testing.T) string {
	t.Helper()
	work := readMemoryProject(t)
	writeFile(t, filepath.Join(work, "internal/resolver/graph.go"), "package resolver\n\nvar edited = true\n")
	return work
}

// unstampedMemoryProject holds a note never anchored and no index, which lint
// fails on.
func unstampedMemoryProject(t *testing.T) string {
	t.Helper()
	work := emptyMemoryProject(t)
	writeFile(t, filepath.Join(work, ".memory/notes/pins-shas.md"), memoryNote)
	return work
}

// unfoldedMemoryProject has two reads in the local hits log.
func unfoldedMemoryProject(t *testing.T) string {
	t.Helper()
	work := readMemoryProject(t)
	for range 2 {
		if _, _, err := runCLI(t, work, "memory", "show", "pins-shas"); err != nil {
			t.Fatalf("memory show: %v", err)
		}
	}
	return work
}

// stagedMemoryProject has one candidate staged for curation.
func stagedMemoryProject(t *testing.T) string {
	t.Helper()
	work := readMemoryProject(t)
	writeFile(t, filepath.Join(work, ".memory/candidates", curateCandidateID+".md"),
		"---\nabout: lock resolution pins SHAs\nsaw:\n  - internal/resolver/graph.go\n---\n\nSee internal/resolver/graph.go.\n")
	return work
}

// curatedBy returns a repo whose curator answers with report, a candidate
// staged when staged is set.
func curatedBy(report string, staged bool) func(t *testing.T) string {
	return func(t *testing.T) string {
		t.Helper()
		return curateProject(t, report, staged)
	}
}

// contradictedReport resolves a candidate that was never staged, which the
// store contradicts, so curator.Run returns its account beside the error.
var contradictedReport = curateReport("never-staged")

// failedTurnReport is a turn the CLI itself declared a failure.
const failedTurnReport = `{"type":"result","subtype":"success","is_error":true,"session_id":"s1","result":"Gave up: nothing to rule on",` +
	`"structured_output":{"candidatesResolved":[],"notesRetracted":[],"notesTouched":[]}}`

func memoryScenarios() []memoryScenario {
	return []memoryScenario{
		{"index scaffolds the store", emptyMemoryProject, []string{"memory", "index"}, 0, ""},
		{"index json", readMemoryProject, []string{"memory", "index", "--json"}, 0, ""},
		{"anchor all", unstampedMemoryProject, []string{"memory", "anchor", "--all"}, 0, ""},
		{"anchor named", unstampedMemoryProject, []string{"memory", "anchor", "pins-shas", "--json"}, 0, ""},
		{"anchor naming nothing", unstampedMemoryProject, []string{"memory", "anchor"}, 1, ""},
		{"anchor an unknown note", unstampedMemoryProject, []string{"memory", "anchor", "nope"}, 1, ""},
		{"audit fresh", readMemoryProject, []string{"memory", "audit"}, 0, ""},
		{"audit stale", staleMemoryProject, []string{"memory", "audit"}, 1, "stale (1 of 1)"},
		{"audit json stale", staleMemoryProject, []string{"memory", "audit", "--json"}, 1, `"pins-shas"`},
		{"lint clean", readMemoryProject, []string{"memory", "lint"}, 0, ""},
		{"lint failure", unstampedMemoryProject, []string{"memory", "lint"}, 1, "issue"},
		{"lint json failure", unstampedMemoryProject, []string{"memory", "lint", "--json"}, 1, ""},
		{"show", readMemoryProject, []string{"memory", "show", "pins-shas"}, 0, ""},
		{"show json without a hit", readMemoryProject, []string{"memory", "show", "pins-shas", "--json", "--no-hit"}, 0, ""},
		{"show an unknown note", readMemoryProject, []string{"memory", "show", "nope"}, 1, ""},
		{"search files and words", readMemoryProject,
			[]string{"memory", "search", "--files", "internal/resolver/graph.go,internal/lockfile/types.go", "--files", "x.go", "pins"}, 0, ""},
		{"search json with a limit", readMemoryProject, []string{"memory", "search", "--json", "--limit", "1", "lock"}, 0, ""},
		{"search an empty query", readMemoryProject, []string{"memory", "search"}, 1, ""},
		{"search a zero limit", readMemoryProject, []string{"memory", "search", "--limit", "0", "pins"}, 1, ""},
		{"stats", readMemoryProject, []string{"memory", "stats"}, 0, ""},
		{"stats json", readMemoryProject, []string{"memory", "stats", "--json"}, 0, ""},
		{"hits fold with nothing to fold", readMemoryProject, []string{"memory", "hits", "fold"}, 0, "nothing to fold"},
		{"hits fold", unfoldedMemoryProject, []string{"memory", "hits", "fold"}, 0, "folded 2 reads"},
		{"hits fold json", unfoldedMemoryProject, []string{"memory", "hits", "fold", "--json"}, 0, ""},
		{"hits fold check unfolded", unfoldedMemoryProject, []string{"memory", "hits", "fold", "--check"}, 1, "not yet folded"},
		{"hits fold check json unfolded", unfoldedMemoryProject, []string{"memory", "hits", "fold", "--check", "--json"}, 1, `"check": true`},
		{"candidates none", readMemoryProject, []string{"memory", "candidates"}, 0, "no candidates staged"},
		{"candidates staged", stagedMemoryProject, []string{"memory", "candidates", "--json"}, 0, curateCandidateID},
		{"curate", curatedBy(curateReport(curateCandidateID), true), []string{"memory", "curate", "--timeout", "1m"}, 0, "cleared: " + curateCandidateID},
		{"curate json", curatedBy(curateReport(), false), []string{"memory", "curate", "--json"}, 0, `"cleared": []`},
		{"curate verification failure", curatedBy(contradictedReport, false), []string{"memory", "curate"}, 1, "Rejected: re-derivable"},
		{"curate json verification failure", curatedBy(contradictedReport, false), []string{"memory", "curate", "--json"}, 1, `"failed": true`},
		{"curate a failed turn", curatedBy(failedTurnReport, false), []string{"memory", "curate"}, 1, "Gave up: nothing to rule on"},
		{"curate limit beside stale", curatedBy(curateReport(), false), []string{"memory", "curate", "--limit", "1", "--stale"}, 1, ""},
		{"curate check without a provider", readMemoryProject, []string{"memory", "curate", "--check"}, 1, ""},
	}
}

// foldShard is the name of a shard a fold writes, whose date and suffix differ
// from one run to the next.
var foldShard = regexp.MustCompile(`hits/[^/\s"]+\.json`)

// runMemoryFront runs sc against one front in a working directory sc.repo lays
// out, the cobra front through ExecuteArgs and the spec front through the App.
func runMemoryFront(t *testing.T, sc memoryScenario, viaSpec bool) frontRun {
	t.Helper()
	work := sc.repo(t)
	var stdout, stderr bytes.Buffer
	var code int
	if viaSpec {
		env := &spec.Env{Stdout: &stdout, Stderr: &stderr, WorkDir: work}
		code = cli.ExecuteApp(cli.Options{Env: env}, sc.args)
	} else {
		env := &cli.Env{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, WorkDir: work}
		code = cli.ExecuteArgs(env, sc.args)
	}
	out := strings.ReplaceAll(stdout.String(), work, "<work>")
	out = foldShard.ReplaceAllString(out, "hits/<shard>.json")
	tree := listTree(t, work)
	for i, p := range tree {
		tree[i] = foldShard.ReplaceAllString(p, "hits/<shard>.json")
	}
	return frontRun{code: code, stdout: out, tree: tree}
}

func TestEveryMemoryCommandRunsTheSameUnderTheAppAsUnderCobra(t *testing.T) {
	for _, sc := range memoryScenarios() {
		t.Run(sc.name, func(t *testing.T) {
			viaCobra := runMemoryFront(t, sc, false)
			viaSpec := runMemoryFront(t, sc, true)
			if viaCobra.code != sc.wantCode {
				t.Errorf("cobra front exited %d, want %d\n%s", viaCobra.code, sc.wantCode, viaCobra.stdout)
			}
			if viaSpec.code != viaCobra.code {
				t.Errorf("spec front exited %d, cobra front %d", viaSpec.code, viaCobra.code)
			}
			if viaSpec.stdout != viaCobra.stdout {
				t.Errorf("stdout differs\nspec:  %q\ncobra: %q", viaSpec.stdout, viaCobra.stdout)
			}
			if !strings.Contains(viaSpec.stdout, sc.wantOut) {
				t.Errorf("stdout does not say %q:\n%s", sc.wantOut, viaSpec.stdout)
			}
			if !reflect.DeepEqual(viaSpec.tree, viaCobra.tree) {
				t.Errorf("files written differ\nspec:  %v\ncobra: %v", viaSpec.tree, viaCobra.tree)
			}
		})
	}
}

// A sentinel exit follows a report the command already printed, so the spec
// front writes nothing to stderr for it, as the cobra front does.
func TestMemorySentinelExitsPrintNoErrorUnderTheApp(t *testing.T) {
	for _, sc := range []memoryScenario{
		{"stale", staleMemoryProject, []string{"memory", "audit"}, 1, ""},
		{"lint", unstampedMemoryProject, []string{"memory", "lint", "--json"}, 1, ""},
		{"unfolded", unfoldedMemoryProject, []string{"memory", "hits", "fold", "--check"}, 1, ""},
		{"curate", curatedBy(failedTurnReport, false), []string{"memory", "curate"}, 1, ""},
	} {
		t.Run(sc.name, func(t *testing.T) {
			var stderr bytes.Buffer
			env := &spec.Env{Stdout: &bytes.Buffer{}, Stderr: &stderr, WorkDir: sc.repo(t)}
			if code := cli.ExecuteApp(cli.Options{Env: env}, sc.args); code != 1 {
				t.Errorf("exited %d, want 1", code)
			}
			if stderr.Len() != 0 {
				t.Errorf("stderr = %q, want nothing", stderr.String())
			}
		})
	}
}

// A verification failure is not a sentinel: the curator's account is on
// stdout and the mismatch it names is on stderr.
func TestMemoryCurateVerificationFailureNamesTheMismatchUnderTheApp(t *testing.T) {
	work := curateProject(t, contradictedReport, false)
	var stdout, stderr bytes.Buffer
	env := &spec.Env{Stdout: &stdout, Stderr: &stderr, WorkDir: work}
	if code := cli.ExecuteApp(cli.Options{Env: env}, []string{"memory", "curate"}); code != 1 {
		t.Errorf("exited %d, want 1", code)
	}
	if !strings.Contains(stdout.String(), "Rejected: re-derivable") {
		t.Errorf("the curator's account is missing from stdout:\n%s", stdout.String())
	}
	if !strings.Contains(stderr.String(), "never staged") {
		t.Errorf("stderr does not name the mismatch:\n%s", stderr.String())
	}
}

// Bare `agtk memory` and `agtk memory hits` are groups: each prints its help
// and exits 0, while a word naming no subcommand is a usage error.
func TestMemoryGroupsPrintHelpAndRefuseAnUnknownSubcommandUnderTheApp(t *testing.T) {
	for _, c := range []struct {
		args     []string
		wantCode int
		wantOut  string
	}{
		{[]string{"memory"}, 0, "audit"},
		{[]string{"memory", "hits"}, 0, "fold"},
		{[]string{"memory", "nope"}, 2, ""},
		{[]string{"memory", "hits", "nope"}, 2, ""},
	} {
		var stdout, stderr bytes.Buffer
		env := &spec.Env{Stdout: &stdout, Stderr: &stderr, WorkDir: emptyMemoryProject(t)}
		code := cli.ExecuteApp(cli.Options{Env: env}, c.args)
		if code != c.wantCode {
			t.Errorf("agtk %s exited %d, want %d: %s", strings.Join(c.args, " "), code, c.wantCode, stderr.String())
		}
		if !strings.Contains(stdout.String(), c.wantOut) {
			t.Errorf("agtk %s printed no %q:\n%s", strings.Join(c.args, " "), c.wantOut, stdout.String())
		}
	}
}

func TestMemoryCommandsRefuseStackWithoutSourceAsAUsageError(t *testing.T) {
	var stderr bytes.Buffer
	env := &spec.Env{Stdout: &bytes.Buffer{}, Stderr: &stderr, WorkDir: emptyMemoryProject(t)}
	if code := cli.ExecuteApp(cli.Options{Env: env}, []string{"memory", "audit", "--stack", "x"}); code != 2 {
		t.Errorf("exited %d, want 2: %s", code, stderr.String())
	}
}
