package tests

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/adapters/claude"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
)

const (
	beginLine = "<!-- BEGIN AGTK MANAGED -->"
	endLine   = "<!-- END AGTK MANAGED -->"
)

func instructionsPlan(body string) *resolver.Plan {
	return makePlan([]resolver.PlannedDefinition{pdInstruction("rule-a", "rule a", body, "default")}, "default")
}

// renderOver writes content as the project's CLAUDE.md, renders plan and
// returns the render's error and what the file holds afterwards.
func renderOver(t *testing.T, content string, plan *resolver.Plan, dryRun bool) (string, string, error) {
	t.Helper()
	dir := t.TempDir()
	target := filepath.Join(dir, "CLAUDE.md")
	if err := os.WriteFile(target, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := claude.Render(plan, claude.Options{
		Scope:       claude.ScopeProject,
		ScopeRoot:   filepath.Join(dir, ".claude"),
		ProjectRoot: dir,
		DryRun:      dryRun,
		Stdout:      &out,
	})
	return mustRead(t, target), strings.ReplaceAll(out.String(), dir, "DIR"), err
}

func TestAMarkerNamedInProseAboveTheRegionLeavesTheUsersTextAlone(t *testing.T) {
	user := "# Mine\n\nagtk owns what follows `" + beginLine + "`.\n\n## My rules\nnever deploy on friday\n"
	plan := instructionsPlan("Rule one")
	want := user + "\n" + beginLine + "\nRule one\n" + endLine + "\n"

	first, _, err := renderOver(t, user, plan, false)
	if err != nil || first != want {
		t.Fatalf("first render = %q, %v; want %q", first, err, want)
	}
	second, out, err := renderOver(t, first, plan, false)
	if err != nil || second != want {
		t.Errorf("second render = %q, %v; want %q", second, err, want)
	}
	if !strings.Contains(out, "unchanged DIR/CLAUDE.md\n") {
		t.Errorf("second render reported %q", out)
	}
}

func TestAMarkerNamedInAnInstructionRendersStably(t *testing.T) {
	plan := instructionsPlan("The region ends at `" + endLine + "`.\nTAIL text")
	want := beginLine + "\nThe region ends at `" + endLine + "`.\nTAIL text\n" + endLine + "\n"

	first, _, err := renderOver(t, "", plan, false)
	if err != nil || first != want {
		t.Fatalf("first render = %q, %v; want %q", first, err, want)
	}
	second, _, err := renderOver(t, first, plan, false)
	if err != nil || second != want {
		t.Errorf("second render = %q, %v; want %q", second, err, want)
	}
}

func TestMarkerLinesThatDoNotBoundOneRegionAreRefusedAndTheFileKept(t *testing.T) {
	for name, tc := range map[string]struct{ content, counts string }{
		"reversed":       {endLine + "\nmine\n" + beginLine + "\n", "1 BEGIN and 1 END"},
		"begin alone":    {beginLine + "\nmine\n", "1 BEGIN and 0 END"},
		"end alone":      {"mine\n" + endLine + "\n", "0 BEGIN and 1 END"},
		"begin repeated": {beginLine + "\n" + beginLine + "\n" + endLine + "\n", "2 BEGIN and 1 END"},
		"end repeated":   {beginLine + "\n" + endLine + "\nmine\n" + endLine + "\n", "1 BEGIN and 2 END"},
		"two regions":    {beginLine + "\n" + endLine + "\n" + beginLine + "\n" + endLine + "\n", "2 BEGIN and 2 END"},
	} {
		for planName, plan := range map[string]*resolver.Plan{"instructions": instructionsPlan("body"), "none": makePlan(nil, "default")} {
			for _, dryRun := range []bool{false, true} {
				got, out, err := renderOver(t, tc.content, plan, dryRun)
				if got != tc.content {
					t.Errorf("%s/%s dry=%v: CLAUDE.md = %q, want it unchanged %q", name, planName, dryRun, got, tc.content)
				}
				if strings.Contains(out, "CLAUDE.md") {
					t.Errorf("%s/%s dry=%v: reported %q for a refused file", name, planName, dryRun, out)
				}
				want := "CLAUDE.md: found " + tc.counts + " marker lines; keep one \"" + beginLine + "\" line followed by one \"" + endLine + "\" line, or delete them all"
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("%s/%s dry=%v: error = %v, want it to contain %q", name, planName, dryRun, err, want)
				}
			}
		}
	}
}

func TestAnInstructionWithAMarkerLineIsRefusedByName(t *testing.T) {
	for _, body := range []string{"before\n" + beginLine + "\nafter", "  " + endLine + "\nafter", "before\r\n" + endLine + " \r\nafter"} {
		for _, dryRun := range []bool{false, true} {
			got, _, err := renderOver(t, "mine\n", instructionsPlan(body), dryRun)
			if got != "mine\n" {
				t.Errorf("%q dry=%v: CLAUDE.md = %q, want it unchanged", body, dryRun, got)
			}
			want := `claude: instruction "rule-a" has an agtk marker alone on a line; put the marker inside a sentence or a code span`
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%q dry=%v: error = %v, want %q", body, dryRun, err, want)
			}
		}
	}
}

func TestAppendingTheRegionSeparatesItFromTheUsersTextByABlankLine(t *testing.T) {
	region := beginLine + "\nbody\n" + endLine + "\n"
	for content, want := range map[string]string{
		"mine":     "mine\n\n" + region,
		"mine\n":   "mine\n\n" + region,
		"mine\n\n": "mine\n\n\n" + region,
	} {
		got, out, err := renderOver(t, content, instructionsPlan("body"), false)
		if err != nil || got != want || !strings.Contains(out, "wrote DIR/CLAUDE.md\n") {
			t.Errorf("over %q: CLAUDE.md = %q, output %q, error %v; want %q", content, got, out, err, want)
		}
	}
}

func TestARenderWithNothingToDoSaysNothingAboutCLAUDEmd(t *testing.T) {
	_, out, err := renderOver(t, "mine\n", makePlan(nil, "default"), false)
	if err != nil || strings.Contains(out, "CLAUDE.md") {
		t.Errorf("output %q, error %v", out, err)
	}
}

func TestMarkerLinesWithWhitespaceAroundThemBoundTheRegion(t *testing.T) {
	for name, tc := range map[string]struct{ content, want string }{
		"crlf": {
			"top\r\n\r\n" + beginLine + "\r\nold\r\n" + endLine + "\r\nbottom\r\n",
			"top\r\n\r\n" + beginLine + "\nnew\n" + endLine + "\r\nbottom\r\n",
		},
		"spaces and tabs": {
			beginLine + " \t\nold\n" + endLine + " \t\nbottom\n",
			beginLine + "\nnew\n" + endLine + " \t\nbottom\n",
		},
		"indented": {
			"- agtk:\n  " + beginLine + "\n  old\n\t" + endLine + "\nbottom\n",
			"- agtk:\n  " + beginLine + "\nnew\n" + endLine + "\nbottom\n",
		},
		"byte order mark": {
			"\ufeff" + beginLine + "\nold\n" + endLine + "\n",
			"\ufeff" + beginLine + "\nnew\n" + endLine + "\n",
		},
	} {
		got, _, err := renderOver(t, tc.content, instructionsPlan("new"), false)
		if err != nil || got != tc.want {
			t.Errorf("%s: CLAUDE.md = %q, %v; want %q", name, got, err, tc.want)
		}
		again, _, err := renderOver(t, got, instructionsPlan("new"), false)
		if err != nil || again != tc.want {
			t.Errorf("%s: second render = %q, %v; want %q", name, again, err, tc.want)
		}
	}
}

func TestRemovingTheRegionTakesItsLinesAndTheBlankLineBeforeItOnly(t *testing.T) {
	region := beginLine + "\nbody\n" + endLine
	for name, tc := range map[string]struct{ content, want string }{
		"between text":       {"top\n\n" + region + "\nbottom\n", "top\nbottom\n"},
		"no blank before":    {"top\n" + region + "\nbottom\n", "top\nbottom\n"},
		"two blanks before":  {"top\n\n\n" + region + "\n", "top\n\n"},
		"blank first line":   {"\n" + region + "\n", ""},
		"crlf":               {"top\r\n\r\n" + region + "\r\nbottom\r\n", "top\r\nbottom\r\n"},
		"no final newline":   {"top\n\n" + region, "top\n"},
		"indented":           {"- agtk:\n\n  " + beginLine + "\n  body\n\t" + endLine + "\nbottom\n", "- agtk:\nbottom\n"},
		"trailing spaces":    {region + "  \nbottom\n", "bottom\n"},
		"mixed line ends":    {"top\n\n\r\n" + region + "\n", "top\n\n"},
		"inline mention too": {"see `" + beginLine + "`\n\n" + region + "\n", "see `" + beginLine + "`\n"},
	} {
		got, _, err := renderOver(t, tc.content, makePlan(nil, "default"), false)
		if err != nil || got != tc.want {
			t.Errorf("%s: CLAUDE.md = %q, %v; want %q", name, got, err, tc.want)
		}
	}
}

func TestADryRunReportsWhatWouldHappenToTheRegion(t *testing.T) {
	region := beginLine + "\nbody\n" + endLine + "\n"
	for name, tc := range map[string]struct {
		content string
		plan    *resolver.Plan
		want    string
	}{
		"write":   {region, instructionsPlan("body"), "would update DIR/CLAUDE.md (managed region)\n"},
		"clear":   {region, makePlan(nil, "default"), "would update DIR/CLAUDE.md (clearing managed region)\n"},
		"nothing": {"mine `" + beginLine + "` `" + endLine + "`\n", makePlan(nil, "default"), ""},
	} {
		got, out, err := renderOver(t, tc.content, tc.plan, true)
		if err != nil || got != tc.content || out != tc.want {
			t.Errorf("%s: file %q, output %q, error %v; want the file kept and output %q", name, got, out, err, tc.want)
		}
	}
}

// What cannot be read is not known to be empty, so nothing is written over it.
func TestACLAUDEmdThatCannotBeReadFailsTheRender(t *testing.T) {
	for _, dryRun := range []bool{false, true} {
		dir := t.TempDir()
		target := filepath.Join(dir, "CLAUDE.md")
		if err := os.Mkdir(target, 0o755); err != nil {
			t.Fatal(err)
		}
		err := claude.Render(instructionsPlan("body"), claude.Options{
			Scope: claude.ScopeProject, ScopeRoot: filepath.Join(dir, ".claude"), ProjectRoot: dir, DryRun: dryRun,
		})
		if err == nil || !strings.Contains(err.Error(), "claude: read "+target) {
			t.Errorf("dry=%v: error = %v, want the failed read of %s", dryRun, err, target)
		}
	}
}
