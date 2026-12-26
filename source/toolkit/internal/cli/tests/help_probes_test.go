package tests

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The probes below run `--help` the way the skills and hooks that probe for a
// capability run it. A caller treats the answer as the capability's presence,
// so each probe pins the exact thing the caller reads.

func TestCloudInitHelpNamesRender(t *testing.T) {
	res := runBinary(t, "cloud", "init", "--help")
	if !strings.Contains(res.Stdout+res.Stderr, "--render") {
		t.Errorf("cloud init --help does not name --render:\n%s%s", res.Stdout, res.Stderr)
	}
}

func TestGuardFootersHelpExitsZero(t *testing.T) {
	if res := runBinary(t, "guard", "footers", "--help"); res.Code != 0 {
		t.Errorf("exited %d: %s", res.Code, res.Stderr)
	}
}

func TestBacklogVerifyHelpCarriesTheUsageLine(t *testing.T) {
	res := runBinary(t, "backlog", "verify", "--help")
	if !strings.Contains(res.Stdout, "agtk backlog verify owner/repo#N") {
		t.Errorf("backlog verify --help does not carry the usage line on stdout:\n%s", res.Stdout)
	}
	if !strings.Contains(res.Stdout, "--sha256") {
		t.Errorf("backlog verify --help does not list --sha256:\n%s", res.Stdout)
	}
}

func TestBacklogStateHelpCarriesTheUsageLine(t *testing.T) {
	res := runBinary(t, "backlog", "state", "--help")
	if !strings.Contains(res.Stdout, "agtk backlog state owner/repo#N") {
		t.Errorf("backlog state --help does not carry the usage line on stdout:\n%s", res.Stdout)
	}
}

func TestBacklogClosesHelpCarriesTheUsageLine(t *testing.T) {
	res := runBinary(t, "backlog", "closes", "--help")
	if !strings.Contains(res.Stdout, "agtk backlog closes owner/repo#N") {
		t.Errorf("backlog closes --help does not carry the usage line on stdout:\n%s", res.Stdout)
	}
}

// stackedRunProbes are the lines a stacked run of implement-backlog-item greps
// for, by the command whose help it reads.
var stackedRunProbes = map[string]string{
	"backlog stack":   "agtk backlog stack owner/repo#N --stack-on <PR>",
	"backlog closes":  "agtk backlog closes owner/repo#N [--stack-on <PR>]",
	"backlog state":   "agtk:built",
	"code-review run": "--rules-base string",
}

func TestTheHelpAStackedRunProbesCarriesWhatItReads(t *testing.T) {
	stacked := readFile(t, filepath.Join(repoRoot(t), ".agentic-toolkit", "catalog",
		"skills", "implement-backlog-item", "references", "stacked.md"))
	for command, want := range stackedRunProbes {
		res := runBinary(t, append(strings.Fields(command), "--help")...)
		if !strings.Contains(res.Stdout, want) {
			t.Errorf("%s --help does not carry %q on stdout:\n%s", command, want, res.Stdout)
		}
		quoted := "'" + want + "'"
		if strings.HasPrefix(want, "-") {
			quoted = "-- " + quoted
		}
		if probe := "agtk " + command + " --help 2>/dev/null | grep -qF " + quoted; !strings.Contains(stacked, probe) {
			t.Errorf("a stacked run does not check `%s`", probe)
		}
	}
}

// prWaitExit8Probe is the fragment the implement-backlog-item and
// merge-dependabot skills grep for before they act on `agtk pr wait` exit codes.
const prWaitExit8Probe = "8  action needed:"

func TestPRWaitHelpListsExit8AsActionNeeded(t *testing.T) {
	res := runBinary(t, "pr", "wait", "--help")
	if !strings.Contains(res.Stdout, prWaitExit8Probe) {
		t.Errorf("pr wait --help does not carry %q on stdout:\n%s", prWaitExit8Probe, res.Stdout)
	}
}

func TestMemoryHitsFoldHelpNamesCheck(t *testing.T) {
	res := runBinary(t, "memory", "hits", "fold", "--help")
	if !strings.Contains(res.Stdout+res.Stderr, "--check") {
		t.Errorf("memory hits fold --help does not name --check:\n%s%s", res.Stdout, res.Stderr)
	}
}

func TestRenderHelpNamesWith(t *testing.T) {
	res := runBinary(t, "render", "--help")
	if !strings.Contains(res.Stdout, "--with") {
		t.Errorf("render --help does not name --with:\n%s", res.Stdout)
	}
}

// render --help describes the URL form --with takes and the --yes that
// confirms what it fetched live.
func TestRenderHelpDescribesAWithURLAndYes(t *testing.T) {
	res := runBinary(t, "render", "--help")
	for _, want := range []string{"URL[@ref]", "<repo>.git#<name>[@<ref>]", "--yes", "Proceed? [y/N]"} {
		if !strings.Contains(res.Stdout, want) {
			t.Errorf("render --help does not carry %q:\n%s", want, res.Stdout)
		}
	}
}

// helpInvocation finds `agtk <words> --help` in prose, scripts and hooks.
var helpInvocation = regexp.MustCompile(`agtk((?: [a-z][a-z-]*)+) --help`)

// A skill or hook that probes `agtk … --help` for a capability depends on that
// probe's answer, so each one found under the catalog and the repo's own definitions is listed
// in testdata/help-probes.txt, where this file's probe tests above cover it.
func TestEveryHelpProbeInTheDefinitionsIsListed(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "help-probes.txt"))
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			listed[line] = true
		}
	}

	repo := repoRoot(t)
	found := map[string][]string{}
	for _, dir := range []string{".agentic-toolkit/catalog", ".agentic-toolkit/definitions"} {
		err := filepath.WalkDir(filepath.Join(repo, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			body, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, m := range helpInvocation.FindAllStringSubmatch(string(body), -1) {
				probe := strings.TrimSpace(m[1])
				rel, _ := filepath.Rel(repo, path)
				found[probe] = append(found[probe], filepath.ToSlash(rel))
			}
			return nil
		})
		if err != nil && !os.IsNotExist(err) {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
	if len(found) == 0 {
		t.Fatal("no `agtk … --help` probe found under .agentic-toolkit/catalog or .agentic-toolkit/definitions, so the scan looks at nothing")
	}
	probes := make([]string, 0, len(found))
	for probe := range found {
		probes = append(probes, probe)
	}
	sort.Strings(probes)
	for _, probe := range probes {
		if !listed[probe] {
			t.Errorf("%v run `agtk %s --help`, which testdata/help-probes.txt does not list", found[probe], probe)
		}
	}
}
