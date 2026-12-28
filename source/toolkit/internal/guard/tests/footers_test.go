package tests

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mvdan.cc/sh/v3/syntax"

	"github.com/pedromvgomes/agentic-toolkit/internal/guard"
)

func payload(t *testing.T, toolName, command, cwd string) []byte {
	t.Helper()
	body := map[string]any{
		"tool_name": toolName,
		"tool_input": map[string]any{
			"command": command,
		},
		"cwd": cwd,
	}
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	return b
}

const coAuthoredFooter = "\n\nCo-Authored-By: Someone <someone@example.com>\n"
const sessionFooter = "\n\nClaude-Session: https://claude.ai/code/session_abc\n"
const urlFooter = "\n\nSee https://claude.ai/code/session_abc for context.\n"
const generatedFooter = "\n\n🤖 Generated with [Claude Code]\n"

var footerCases = []struct {
	name   string
	footer string
}{
	{"co-authored-by", coAuthoredFooter},
	{"claude-session", sessionFooter},
	{"session-url", urlFooter},
	{"generated-with", generatedFooter},
}

var publishingCommands = []struct {
	name    string
	command func(text string) string
}{
	{"git commit -m", func(text string) string { return `git commit -m "message` + text + `"` }},
	{"git tag -m", func(text string) string { return `git tag -m "message` + text + `" v1.0.0` }},
	{"gh pr create", func(text string) string { return `gh pr create --title "t" --body "body` + text + `"` }},
	{"gh pr edit", func(text string) string { return `gh pr edit 1 --body "body` + text + `"` }},
	{"gh pr comment", func(text string) string { return `gh pr comment 1 --body "body` + text + `"` }},
	{"gh pr review", func(text string) string { return `gh pr review 1 --body "body` + text + `"` }},
	{"gh issue create", func(text string) string { return `gh issue create --title "t" --body "body` + text + `"` }},
	{"gh issue comment", func(text string) string { return `gh issue comment 1 --body "body` + text + `"` }},
	{"gh issue edit", func(text string) string { return `gh issue edit 1 --body "body` + text + `"` }},
	{"gh release create", func(text string) string { return `gh release create v1.0.0 --notes "body` + text + `"` }},
	{"gh release edit", func(text string) string { return `gh release edit v1.0.0 --notes "body` + text + `"` }},
	{"gh api", func(text string) string { return `gh api repos/o/r/issues -f body=body` + text }},
}

func TestDecideFootersDeniesEachVerbWithEachPattern(t *testing.T) {
	for _, verb := range publishingCommands {
		for _, fc := range footerCases {
			t.Run(verb.name+"/"+fc.name, func(t *testing.T) {
				cmd := verb.command(fc.footer)
				d := guard.DecideFooters(payload(t, "Bash", cmd, "/tmp"))
				if !d.Deny {
					t.Fatalf("command %q: want deny, got allow", cmd)
				}
			})
		}
	}
}

func TestDecideFootersAllowsCleanText(t *testing.T) {
	for _, verb := range publishingCommands {
		t.Run(verb.name, func(t *testing.T) {
			cmd := verb.command("")
			d := guard.DecideFooters(payload(t, "Bash", cmd, "/tmp"))
			if d.Deny {
				t.Fatalf("command %q: want allow, got deny on %s", cmd, d.Pattern)
			}
		})
	}
}

func TestDecideFootersAllowsNonPublishingMentionOfAPattern(t *testing.T) {
	cases := []string{
		`git grep Claude-Session`,
		`rg "Co-Authored-By"`,
		`git log --grep="claude.ai/code/session"`,
		`echo "Generated with something"`,
	}
	for _, cmd := range cases {
		t.Run(cmd, func(t *testing.T) {
			d := guard.DecideFooters(payload(t, "Bash", cmd, "/tmp"))
			if d.Deny {
				t.Fatalf("command %q: want allow, got deny on %s", cmd, d.Pattern)
			}
		})
	}
}

func TestDecideFootersDeniesFooterInCommitMessageFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "msg.txt"), []byte("subject\n\nCo-Authored-By: Someone <s@example.com>\n"), 0o644); err != nil {
		t.Fatalf("write msg file: %v", err)
	}
	d := guard.DecideFooters(payload(t, "Bash", "git commit -F msg.txt", dir))
	if !d.Deny {
		t.Fatalf("want deny, got allow")
	}
}

func TestDecideFootersDeniesFooterInGhBodyFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "body.md"), []byte("summary\n\nGenerated with [Claude Code]\n"), 0o644); err != nil {
		t.Fatalf("write body file: %v", err)
	}
	d := guard.DecideFooters(payload(t, "Bash", "gh pr create --title t --body-file body.md", dir))
	if !d.Deny {
		t.Fatalf("want deny, got allow")
	}
}

func TestDecideFootersAllowsGeneratedWithProse(t *testing.T) {
	cases := []string{
		`git commit -m "docs: CONFIG-SCHEMA.md is generated with make generate"`,
		`gh pr create --title t --body "this file is generated with schemagen"`,
	}
	for _, cmd := range cases {
		t.Run(cmd, func(t *testing.T) {
			d := guard.DecideFooters(payload(t, "Bash", cmd, "/tmp"))
			if d.Deny {
				t.Fatalf("command %q: want allow, got deny on %s", cmd, d.Pattern)
			}
		})
	}
}

func TestDecideFootersDeniesGeneratedWithLine(t *testing.T) {
	cases := []string{
		`git commit -m "summary` + "\n\n" + `🤖 Generated with [Claude Code](https://claude.com/claude-code)"`,
		`git commit -m "summary` + "\n\n" + `Generated with Claude Code"`,
	}
	for _, cmd := range cases {
		t.Run(cmd, func(t *testing.T) {
			d := guard.DecideFooters(payload(t, "Bash", cmd, "/tmp"))
			if !d.Deny {
				t.Fatalf("command %q: want deny, got allow", cmd)
			}
		})
	}
}

func TestDecideFootersDeniesGhAPIFieldFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "reply.md"), []byte("thanks\n\nCo-Authored-By: Someone <s@example.com>\n"), 0o644); err != nil {
		t.Fatalf("write reply file: %v", err)
	}
	d := guard.DecideFooters(payload(t, "Bash", `gh api repos/o/r/pulls/1/comments -F body=@reply.md`, dir))
	if !d.Deny {
		t.Fatalf("want deny, got allow")
	}
}

func TestDecideFootersAllowsGhAPIFieldFileClean(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "reply.md"), []byte("thanks for the review\n"), 0o644); err != nil {
		t.Fatalf("write reply file: %v", err)
	}
	d := guard.DecideFooters(payload(t, "Bash", `gh api repos/o/r/pulls/1/comments -F body=@reply.md`, dir))
	if d.Deny {
		t.Fatalf("want allow, got deny on %s", d.Pattern)
	}
}

func TestDecideFootersAllowsNonBashTool(t *testing.T) {
	d := guard.DecideFooters(payload(t, "Write", `git commit -m "x`+coAuthoredFooter+`"`, "/tmp"))
	if d.Deny {
		t.Fatalf("non-Bash tool should always allow, got deny on %s", d.Pattern)
	}
}

func TestDecideFootersAllowsMalformedJSON(t *testing.T) {
	d := guard.DecideFooters([]byte(`{not json`))
	if d.Deny {
		t.Fatalf("malformed payload should allow, got deny on %s", d.Pattern)
	}
}

func TestDecideFootersAllowsSessionLinkProse(t *testing.T) {
	cmd := `git commit -m "docs: mention there is no claude.ai/code/session link here"`
	d := guard.DecideFooters(payload(t, "Bash", cmd, "/tmp"))
	if d.Deny {
		t.Fatalf("command %q: want allow, got deny on %s", cmd, d.Pattern)
	}
}

func TestDecideFootersDeniesSessionLink(t *testing.T) {
	cases := []string{
		`git commit -m "see https://claude.ai/code/session_01ABC for context"`,
		`git commit -m "see claude.ai/code/session_01ABC for context"`,
	}
	for _, cmd := range cases {
		t.Run(cmd, func(t *testing.T) {
			d := guard.DecideFooters(payload(t, "Bash", cmd, "/tmp"))
			if !d.Deny {
				t.Fatalf("command %q: want deny, got allow", cmd)
			}
		})
	}
}

func TestDecideFootersSeesGitCommitPastGlobalOptions(t *testing.T) {
	commands := []struct {
		name    string
		command func(text string) string
	}{
		{"-C", func(text string) string { return `git -C repo commit -m "message` + text + `"` }},
		{"-c", func(text string) string { return `git -c user.name=x commit -m "message` + text + `"` }},
		{"--no-pager", func(text string) string { return `git --no-pager commit -m "message` + text + `"` }},
		{"--git-dir=", func(text string) string { return `git --git-dir=.git commit -m "message` + text + `"` }},
		{"--git-dir", func(text string) string { return `git --git-dir .git commit -m "message` + text + `"` }},
		{"after cd", func(text string) string { return `cd x && git commit -m "message` + text + `"` }},
	}
	for _, c := range commands {
		t.Run(c.name+"/footer", func(t *testing.T) {
			cmd := c.command(coAuthoredFooter)
			if d := guard.DecideFooters(payload(t, "Bash", cmd, "/tmp")); !d.Deny {
				t.Fatalf("command %q: want deny, got allow", cmd)
			}
		})
		t.Run(c.name+"/clean", func(t *testing.T) {
			cmd := c.command("")
			if d := guard.DecideFooters(payload(t, "Bash", cmd, "/tmp")); d.Deny {
				t.Fatalf("command %q: want allow, got deny on %s", cmd, d.Pattern)
			}
		})
	}
}

func TestDecideFootersReadsFileNamesContainingSpaces(t *testing.T) {
	cases := []struct {
		command string
		file    string
	}{
		{`git commit -F "release notes.md"`, "release notes.md"},
		{`git commit -F release\ notes.md`, "release notes.md"},
		{`gh pr create --title t --body-file 'pr body.md'`, "pr body.md"},
		{`gh release create v1 --notes-file "notes file.md"`, "notes file.md"},
		{`gh api repos/o/r/pulls/1/comments -F 'body=@my reply.md'`, "my reply.md"},
		{`git -C sub commit -F msg.txt`, filepath.Join("sub", "msg.txt")},
	}
	for _, c := range cases {
		t.Run(c.command+"/footer", func(t *testing.T) {
			dir := writeFile(t, c.file, "subject"+coAuthoredFooter)
			if d := guard.DecideFooters(payload(t, "Bash", c.command, dir)); !d.Deny {
				t.Fatalf("command %q: want deny, got allow", c.command)
			}
		})
		t.Run(c.command+"/clean", func(t *testing.T) {
			dir := writeFile(t, c.file, "subject\n\nbody\n")
			if d := guard.DecideFooters(payload(t, "Bash", c.command, dir)); d.Deny {
				t.Fatalf("command %q: want allow, got deny on %s", c.command, d.Pattern)
			}
		})
	}
}

func TestDecideFootersJudgesUnparseableCommandOnItsText(t *testing.T) {
	cases := []struct {
		command string
		deny    bool
	}{
		{"git commit -m \"x" + coAuthoredFooter + "\" && (", true},
		{"git commit -m \"clean message\" && (", false},
		{"echo \"x" + coAuthoredFooter + "\" && (", false},
	}
	for _, c := range cases {
		t.Run(c.command, func(t *testing.T) {
			if _, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(c.command), ""); err == nil {
				t.Fatalf("command %q parses; the case needs a command the parser rejects", c.command)
			}
			if d := guard.DecideFooters(payload(t, "Bash", c.command, "/tmp")); d.Deny != c.deny {
				t.Fatalf("command %q: want deny=%v, got deny=%v", c.command, c.deny, d.Deny)
			}
		})
	}
}

func TestDecideFootersAllowsNonPublishingGitWithGlobalOptions(t *testing.T) {
	cases := []string{
		`git -C repo log --grep "x` + coAuthoredFooter + `"`,
		`git -C repo tag v1 && echo "x` + coAuthoredFooter + `"`,
	}
	for _, cmd := range cases {
		t.Run(cmd, func(t *testing.T) {
			if d := guard.DecideFooters(payload(t, "Bash", cmd, "/tmp")); d.Deny {
				t.Fatalf("command %q: want allow, got deny on %s", cmd, d.Pattern)
			}
		})
	}
}

func TestDecideFootersSeesPublishingCallBehindWrapper(t *testing.T) {
	commands := []struct {
		name    string
		command func(text string) string
	}{
		{"command", func(text string) string { return `command git commit -m "message` + text + `"` }},
		{"command -p", func(text string) string { return `command -p git commit -m "message` + text + `"` }},
		{"builtin", func(text string) string { return `builtin git commit -m "message` + text + `"` }},
		{"exec", func(text string) string { return `exec -a name git commit -m "message` + text + `"` }},
		{"nohup", func(text string) string { return `nohup git commit -m "message` + text + `"` }},
		{"time", func(text string) string { return `/usr/bin/time -o t.log git commit -m "message` + text + `"` }},
		{"time keyword", func(text string) string { return `time -p git commit -m "message` + text + `"` }},
		{"nice -n N", func(text string) string { return `nice -n 10 git commit -m "message` + text + `"` }},
		{"nice -nN", func(text string) string { return `nice -n10 git commit -m "message` + text + `"` }},
		{"timeout", func(text string) string {
			return `timeout -s KILL --kill-after=5 30s git commit -m "message` + text + `"`
		}},
		{"env", func(text string) string { return `env -i -u HOME X=1 Y=2 git commit -m "message` + text + `"` }},
		{"env -", func(text string) string { return `env - X=1 git commit -m "message` + text + `"` }},
		{"env -S", func(text string) string { return `env -S 'X=1 git commit' -m "message` + text + `"` }},
		{"sudo", func(text string) string { return `sudo -E -u root HOME=/root git commit -m "message` + text + `"` }},
		{"sudo attached", func(text string) string { return `sudo -uroot gh pr create --title t --body "body` + text + `"` }},
		{"doas", func(text string) string { return `doas -u root git commit -m "message` + text + `"` }},
		{"xargs", func(text string) string { return `echo | xargs -0 -I {} git commit -m "message` + text + `"` }},
		{"nested", func(text string) string { return `sudo -u root env X=1 nice -n 5 git commit -m "message` + text + `"` }},
		{"bash -c", func(text string) string { return `bash -c 'git commit -m "message` + text + `"'` }},
		{"sh -lc", func(text string) string { return `sh -lc 'git commit -m "message` + text + `"'` }},
		{"bash -ec", func(text string) string { return `bash -ec 'cd sub && git commit -m "message` + text + `"'` }},
		{"bash -o -c", func(text string) string { return `bash -o pipefail -c 'git commit -m "message` + text + `"'` }},
		{"zsh -c", func(text string) string { return `zsh -c 'gh pr create --title t --body "body` + text + `"'` }},
		{"dash -c", func(text string) string { return `dash -c 'git commit -m "message` + text + `"'` }},
		{"ksh -c", func(text string) string { return `ksh -c 'git commit -m "message` + text + `"'` }},
		{"sudo bash -c", func(text string) string { return `sudo bash -c 'git commit -m "message` + text + `"'` }},
		{"bash -c bash -c", func(text string) string { return `bash -c "bash -c 'git commit -m \"message` + text + `\"'"` }},
		{"eval quoted", func(text string) string { return `eval 'git commit -m "message` + text + `"'` }},
		{"eval words", func(text string) string { return `eval git commit -m "'message` + text + `'"` }},
	}
	for _, c := range commands {
		t.Run(c.name+"/footer", func(t *testing.T) {
			cmd := c.command(coAuthoredFooter)
			if d := guard.DecideFooters(payload(t, "Bash", cmd, "/tmp")); !d.Deny {
				t.Fatalf("command %q: want deny, got allow", cmd)
			}
		})
		t.Run(c.name+"/clean", func(t *testing.T) {
			cmd := c.command("")
			if d := guard.DecideFooters(payload(t, "Bash", cmd, "/tmp")); d.Deny {
				t.Fatalf("command %q: want allow, got deny on %s", cmd, d.Pattern)
			}
		})
	}
}

func TestDecideFootersReadsMessageFileBehindWrapper(t *testing.T) {
	cases := []struct {
		command string
		file    string
	}{
		{`command git commit -F msg.txt`, "msg.txt"},
		{`nohup git -C sub commit -F msg.txt`, filepath.Join("sub", "msg.txt")},
		{`env -C sub git commit -F msg.txt`, filepath.Join("sub", "msg.txt")},
		{`env --chdir=sub git -C inner commit -F msg.txt`, filepath.Join("sub", "inner", "msg.txt")},
		{`sudo -D sub git commit -F msg.txt`, filepath.Join("sub", "msg.txt")},
		{`timeout 5 gh pr create --title t --body-file body.md`, "body.md"},
		{`env -S 'git commit' -F msg.txt`, "msg.txt"},
		{`bash -c 'git commit -F "release notes.md"'`, "release notes.md"},
		{`bash -c "git commit -F msg.txt"`, "msg.txt"},
		{`env -C sub bash -c 'git commit -F msg.txt'`, filepath.Join("sub", "msg.txt")},
		{`eval git commit -F msg.txt`, "msg.txt"},
		{`gh api repos/o/r/issues/1/comments -Fbody=@reply.md`, "reply.md"},
		{`gh pr -R o/r create --title t --body-file body.md`, "body.md"},
		{`gh pr create --title t -Fbody.md`, "body.md"},
	}
	for _, c := range cases {
		t.Run(c.command+"/footer", func(t *testing.T) {
			dir := writeFile(t, c.file, "subject"+coAuthoredFooter)
			if d := guard.DecideFooters(payload(t, "Bash", c.command, dir)); !d.Deny {
				t.Fatalf("command %q: want deny, got allow", c.command)
			}
		})
		t.Run(c.command+"/clean", func(t *testing.T) {
			dir := writeFile(t, c.file, "subject\n\nbody\n")
			if d := guard.DecideFooters(payload(t, "Bash", c.command, dir)); d.Deny {
				t.Fatalf("command %q: want allow, got deny on %s", c.command, d.Pattern)
			}
		})
	}
}

func TestDecideFootersJudgesUnparseableShellStringOnItsText(t *testing.T) {
	cases := []struct {
		script string
		deny   bool
	}{
		{"git commit -m \"x" + coAuthoredFooter + "\" && (", true},
		{"git commit -m \"clean message\" && (", false},
		{"echo \"x" + coAuthoredFooter + "\" && (", false},
	}
	for _, c := range cases {
		t.Run(c.script, func(t *testing.T) {
			if _, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(c.script), ""); err == nil {
				t.Fatalf("script %q parses; the case needs a script the parser rejects", c.script)
			}
			cmd := `bash -c '` + c.script + `'`
			if d := guard.DecideFooters(payload(t, "Bash", cmd, "/tmp")); d.Deny != c.deny {
				t.Fatalf("command %q: want deny=%v, got deny=%v", cmd, c.deny, d.Deny)
			}
		})
	}
}

func TestDecideFootersJudgesUnsplittableEnvStringOnItsText(t *testing.T) {
	cases := []struct {
		script string
		deny   bool
	}{
		{"git commit -m \"x" + coAuthoredFooter + "\" && (", true},
		{"git commit -m \"clean message\" && (", false},
		{"echo \"x" + coAuthoredFooter + "\" && (", false},
	}
	for _, c := range cases {
		t.Run(c.script, func(t *testing.T) {
			if _, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(c.script), ""); err == nil {
				t.Fatalf("script %q parses; the case needs a script splitWords cannot read as a single command", c.script)
			}
			cmd := `env -S '` + c.script + `'`
			if d := guard.DecideFooters(payload(t, "Bash", cmd, "/tmp")); d.Deny != c.deny {
				t.Fatalf("command %q: want deny=%v, got deny=%v", cmd, c.deny, d.Deny)
			}
		})
	}
}

func TestDecideFootersAllowsWrappedNonPublishingCall(t *testing.T) {
	cases := []string{
		`env X=1 git log --grep "x` + coAuthoredFooter + `"`,
		`sudo git -C repo log --grep "x` + coAuthoredFooter + `"`,
		`command -v git && echo "x` + coAuthoredFooter + `"`,
		`bash -c 'git log' && echo "x` + coAuthoredFooter + `"`,
		`eval git status && echo "x` + coAuthoredFooter + `"`,
		`bash script.sh git commit && echo "x` + coAuthoredFooter + `"`,
	}
	for _, cmd := range cases {
		t.Run(cmd, func(t *testing.T) {
			if d := guard.DecideFooters(payload(t, "Bash", cmd, "/tmp")); d.Deny {
				t.Fatalf("command %q: want allow, got deny on %s", cmd, d.Pattern)
			}
		})
	}
}

// writeFile writes content to rel under a fresh temp dir and returns the dir.
func writeFile(t *testing.T, rel, content string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
	return dir
}

// fileCase is a command that publishes the content of file, a path
// relative to the hook's cwd.
type fileCase struct {
	command string
	file    string
}

func assertFileCasesJudgeContent(t *testing.T, cases []fileCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.command+"/footer", func(t *testing.T) {
			dir := writeFile(t, c.file, "subject"+coAuthoredFooter)
			if d := guard.DecideFooters(payload(t, "Bash", c.command, dir)); !d.Deny {
				t.Fatalf("command %q: want deny, got allow", c.command)
			}
		})
		t.Run(c.command+"/clean", func(t *testing.T) {
			dir := writeFile(t, c.file, "subject\n\nbody\n")
			if d := guard.DecideFooters(payload(t, "Bash", c.command, dir)); d.Deny {
				t.Fatalf("command %q: want allow, got deny on %s", c.command, d.Pattern)
			}
		})
	}
}

func TestDecideFootersReadsMessageFileAfterCd(t *testing.T) {
	assertFileCasesJudgeContent(t, []fileCase{
		{`cd sub && git commit -F msg.txt`, filepath.Join("sub", "msg.txt")},
		{`cd a && cd b && git commit -F m`, filepath.Join("a", "b", "m")},
		{`cd a; cd b; git commit -F m`, filepath.Join("a", "b", "m")},
		{`pushd sub && gh pr create --title t --body-file b.md`, filepath.Join("sub", "b.md")},
		{`bash -c 'cd sub && git commit -F msg.txt'`, filepath.Join("sub", "msg.txt")},
		{`eval 'cd sub && git commit -F msg.txt'`, filepath.Join("sub", "msg.txt")},
		{`cd sub && bash -c 'cd inner && git commit -F msg.txt'`, filepath.Join("sub", "inner", "msg.txt")},
		{`cd sub && git -C inner commit -F msg.txt`, filepath.Join("sub", "inner", "msg.txt")},
		{`cd -P sub && git commit -F msg.txt`, filepath.Join("sub", "msg.txt")},
		{`cd && cd - && cd "$HOME" && git commit -F msg.txt`, "msg.txt"},
		{`cd sub && git commit -F msg.txt && cd ..`, filepath.Join("sub", "msg.txt")},
	})
}

func TestDecideFootersReadsMessageFileAfterAbsoluteCd(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content string
		deny    bool
	}{
		{"footer", "subject" + coAuthoredFooter, true},
		{"clean", "subject\n\nbody\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := writeFile(t, filepath.Join("abs", "msg.txt"), tc.content)
			cmd := `cd other && cd '` + filepath.Join(dir, "abs") + `' && git commit -F msg.txt`
			if d := guard.DecideFooters(payload(t, "Bash", cmd, dir)); d.Deny != tc.deny {
				t.Fatalf("command %q: want deny=%v, got deny=%v", cmd, tc.deny, d.Deny)
			}
		})
	}
}

func TestDecideFootersReadsMessageFileByAbsolutePath(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content string
		deny    bool
	}{
		{"footer", "subject" + coAuthoredFooter, true},
		{"clean", "subject\n\nbody\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := writeFile(t, "msg.txt", tc.content)
			cmd := `git commit -F '` + filepath.Join(dir, "msg.txt") + `'`
			if d := guard.DecideFooters(payload(t, "Bash", cmd, "/")); d.Deny != tc.deny {
				t.Fatalf("command %q: want deny=%v, got deny=%v", cmd, tc.deny, d.Deny)
			}
		})
	}
}

func TestDecideFootersReadsFileAPublishingCommandTakesTextFrom(t *testing.T) {
	assertFileCasesJudgeContent(t, []fileCase{
		{`body=$(cat body.md); gh pr create --title t --body "$body"`, "body.md"},
		{`gh pr create --title t --body "$(< body.md)"`, "body.md"},
		{`git commit -m "$(cat msg.txt)"`, "msg.txt"},
		{`git commit -m "$(cat -- msg.txt)"`, "msg.txt"},
		{`git commit -m "$(/bin/cat "$x" msg.txt)"`, "msg.txt"},
		{`cd sub && git commit -m "$(cat msg.txt)"`, filepath.Join("sub", "msg.txt")},
		{`git commit -F - < msg.txt`, "msg.txt"},
	})
}

func TestDecideFootersAllowsNonPublishingCommandReadingFooterFile(t *testing.T) {
	cases := []string{
		`cat notes.md | grep x`,
		`grep x < notes.md`,
		`git log > out.txt < notes.md`,
	}
	for _, cmd := range cases {
		t.Run(cmd, func(t *testing.T) {
			dir := writeFile(t, "notes.md", "notes"+coAuthoredFooter)
			if d := guard.DecideFooters(payload(t, "Bash", cmd, dir)); d.Deny {
				t.Fatalf("command %q: want allow, got deny on %s", cmd, d.Pattern)
			}
		})
	}
}

func TestDecideFootersJudgesHeredocCommitMessage(t *testing.T) {
	command := func(text string) string {
		return "git commit -m \"$(cat <<'EOF'\nsubject" + text + "\nEOF\n)\""
	}
	if d := guard.DecideFooters(payload(t, "Bash", command(""), "/tmp")); d.Deny {
		t.Fatalf("clean heredoc: want allow, got deny on %s", d.Pattern)
	}
	if d := guard.DecideFooters(payload(t, "Bash", command(coAuthoredFooter), "/tmp")); !d.Deny {
		t.Fatalf("heredoc with footer: want deny, got allow")
	}
}

func TestDecideFootersReadsGhAPIInputFile(t *testing.T) {
	cases := []struct {
		name    string
		command string
		content string
		deny    bool
	}{
		{"json footer", `gh api repos/o/r/issues --input body.json`, `{"title":"t","body":"x\n\nCo-Authored-By: S <s@example.com>"}`, true},
		{"json clean", `gh api repos/o/r/issues --input body.json`, `{"title":"t","body":"x\n\nthanks","draft":false,"n":1}`, false},
		{"nested json footer", `gh api repos/o/r/issues --input body.json`, `{"items":[1,{"body":"x\n\nClaude-Session: abc"}]}`, true},
		{"nested json clean", `gh api repos/o/r/issues --input body.json`, `{"items":[1,{"body":"x\n\ny"}],"x":null}`, false},
		{"json array footer", `gh api repos/o/r/issues --input body.json`, `["x\n\n🤖 Generated with [Claude Code]"]`, true},
		{"non-json footer", `gh api repos/o/r/issues --input body.json`, "title: t\n\nCo-Authored-By: S <s@example.com>\n", true},
		{"non-json clean", `gh api repos/o/r/issues --input body.json`, "title: t\n\nbody\n", false},
		{"attached footer", `gh api repos/o/r/issues --input=body.json`, `{"body":"x\n\nCo-Authored-By: S <s@example.com>"}`, true},
		{"attached clean", `gh api repos/o/r/issues --input=body.json`, `{"body":"x"}`, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := writeFile(t, "body.json", c.content)
			if d := guard.DecideFooters(payload(t, "Bash", c.command, dir)); d.Deny != c.deny {
				t.Fatalf("command %q with %q: want deny=%v, got deny=%v", c.command, c.content, c.deny, d.Deny)
			}
		})
	}
}

func TestDecideFootersReadsMessageFileInEachFlagForm(t *testing.T) {
	assertFileCasesJudgeContent(t, []fileCase{
		{`git commit --file=msg.txt`, "msg.txt"},
		{`git commit --file msg.txt`, "msg.txt"},
		{`git commit -Fmsg.txt`, "msg.txt"},
		{`git tag --file=msg.txt v1`, "msg.txt"},
		{`gh pr create --title t -F body.md`, "body.md"},
		{`gh pr create --title t --body-file=body.md`, "body.md"},
		{`gh -R o/r pr create --title t --body-file body.md`, "body.md"},
		{`gh --repo o/r issue comment 1 --body-file body.md`, "body.md"},
		{`gh api repos/o/r/issues --field body=@body.md`, "body.md"},
		{`gh api repos/o/r/issues --raw-field body=@body.md`, "body.md"},
		{`gh api repos/o/r/issues -fbody=@body.md`, "body.md"},
		{`gh api repos/o/r/issues -f body=@body.md`, "body.md"},
		{`bash --rcfile rc -c 'git commit -F body.md'`, "body.md"},
	})
}

func TestDecideFootersJudgesPublishingCallInEachForm(t *testing.T) {
	commands := []struct {
		name    string
		command func(text string) string
	}{
		{"stdin message", func(text string) string { return `printf '%s' "x` + text + `" | git commit -F -` }},
		{"tag --message=", func(text string) string { return `git tag --message="x` + text + `" v1` }},
		{"tag --message", func(text string) string { return `git tag --message "x` + text + `" v1` }},
		{"tag after unknown word", func(text string) string { return `git tag "$v" -m "x` + text + `"` }},
		{"brace expansion word", func(text string) string { return `git commit -m "x` + text + `" -- {a,b}.txt` }},
		{"sudo --", func(text string) string { return `sudo -- git commit -m "message` + text + `"` }},
		{"sudo --user", func(text string) string { return `sudo --user root git commit -m "message` + text + `"` }},
		{"sudo --user=", func(text string) string { return `sudo --user=root git commit -m "message` + text + `"` }},
		{"env --split-string", func(text string) string {
			return `env --split-string 'git commit' -m "message` + text + `"`
		}},
		{"xargs -i", func(text string) string { return `echo | xargs -i git commit -m "message` + text + `"` }},
		{"xargs -i attached", func(text string) string { return `echo | xargs -i{} git commit -m "message` + text + `"` }},
		{"env -S subshell", func(text string) string { return `env -S '(git commit)' -m "$x" "message` + text + `"` }},
		{"env -S list", func(text string) string { return `env -S 'git status; git commit' -m "message` + text + `"` }},
		{"bash --norc", func(text string) string { return `bash --norc -c 'git commit -m "message` + text + `"'` }},
		{"bash +x", func(text string) string { return `bash +x -c 'git commit -m "message` + text + `"'` }},
		{"eval --", func(text string) string { return `eval -- git commit -m "'message` + text + `'"` }},
		{"gh with flags only then publish", func(text string) string {
			return `gh --help; gh pr create --title t --body "body` + text + `"`
		}},
	}
	for _, c := range commands {
		t.Run(c.name+"/footer", func(t *testing.T) {
			cmd := c.command(coAuthoredFooter)
			if d := guard.DecideFooters(payload(t, "Bash", cmd, "/tmp")); !d.Deny {
				t.Fatalf("command %q: want deny, got allow", cmd)
			}
		})
		t.Run(c.name+"/clean", func(t *testing.T) {
			cmd := c.command("")
			if d := guard.DecideFooters(payload(t, "Bash", cmd, "/tmp")); d.Deny {
				t.Fatalf("command %q: want allow, got deny on %s", cmd, d.Pattern)
			}
		})
	}
}

func TestDecideFootersAllowsCallThatDoesNotPublish(t *testing.T) {
	cases := []string{
		`git --no-pager`,
		`gh --help`,
		`gh repo view`,
		`gh pr view 1`,
		`"$EDITOR" notes.md`,
		`sudo "$x" git status`,
		`sudo -u root`,
		`nice`,
		`env -S "$x" git status`,
		`env X=1 "$y" git status`,
		`timeout 5 "$cmd"`,
		`bash "$x" -c 'git status'`,
		`bash -- script.sh`,
		`bash - script.sh`,
		`bash -o`,
		`eval "$x"`,
		`sudo env -S`,
	}
	for _, c := range cases {
		cmd := c + ` && echo "x` + coAuthoredFooter + `"`
		t.Run(c, func(t *testing.T) {
			if d := guard.DecideFooters(payload(t, "Bash", cmd, "/tmp")); d.Deny {
				t.Fatalf("command %q: want allow, got deny on %s", cmd, d.Pattern)
			}
		})
	}
}

// Each command gives a footer line of its own to a publishing call, in a
// place where no line of the command's text starts with it.
func TestDecideFootersDeniesAFooterThatStartsNoLineOfTheCommand(t *testing.T) {
	for _, command := range []func(footer string) string{
		func(f string) string { return `git commit -m "feat: x" -m "` + f + `"` },
		func(f string) string { return `git commit -m "feat: x" -m"` + f + `"` },
		func(f string) string { return `git commit -am"` + f + `"` },
		func(f string) string { return `git commit -m x --trailer "` + f + `"` },
		func(f string) string { return `git commit -m x --trailer="` + f + `"` },
		func(f string) string { return `git commit -m $'feat: x\n\n` + f + `'` },
		func(f string) string { return `gh pr create --title t --body $'x\n\n` + f + `'` },
		func(f string) string { return `gh pr create --title t -b"` + f + `"` },
		func(f string) string { return `gh release create v1 -n"` + f + `"` },
		func(f string) string { return `gh pr close 1 -c"` + f + `"` },
		func(f string) string { return `gh api repos/o/r/issues -f body='` + f + `'` },
		func(f string) string { return `gh api repos/o/r/issues -fbody='` + f + `'` },
		func(f string) string { return `gh api repos/o/r/issues --raw-field=body='` + f + `'` },
		func(f string) string { return `printf 'feat: x\n\n` + f + `\n' | git commit -F -` },
		func(f string) string { return `echo -e "x\n\n` + f + `" | git commit -F -` },
		func(f string) string { return `/bin/echo "` + f + `" | git commit -F -` },
		func(f string) string { return `git commit -F - <<< $'x\n\n` + f + `'` },
		func(f string) string { return `msg="` + f + `"; git commit -m "$msg"` },
		func(f string) string { return `msg="` + f + `"; git tag -am "$msg" v1` },
		func(f string) string { return `msg="` + f + `"; git tag --message "$msg" v1` },
		func(f string) string { return `msg="` + f + `"; git merge -m"$msg" b` },
		func(f string) string { return `msg="` + f + `"; git merge --message="$msg" b` },
		func(f string) string { return `git commit -nm"` + f + `"` },
		func(f string) string { return `gh pr review 1 -cb"` + f + `"` },
		func(f string) string { return `gh pr merge 1 -mb"` + f + `"` },
		func(f string) string { return `git commit -m x -m "` + f + ` $NAME"` },
		func(f string) string { return `git commit -m x "--trailer=` + f + `"` },
		func(f string) string { return `gh api repos/o/r/issues -f "body=` + f + `"` },
		func(f string) string { return `echo "` + f + ` $NAME" | git commit -F -` },
		func(f string) string { return `args=(-m "feat: x" -m "` + f + `"); git commit "${args[@]}"` },
		func(f string) string { return `env msg="` + f + `" bash -c 'git commit -m "$msg"'` },
		func(f string) string { return `bash -c 'echo "` + f + `"' | git commit -F -` },
		func(f string) string { return `bash -c "git commit -m x -m \"` + f + `\""` },
		func(f string) string { return `gh api repos/o/r/issues --input - <<< '{"body":"x\n\n` + f + `"}'` },
		func(f string) string { return `body='{"body":"` + f + `"}'; gh api x --input - <<< "$body"` },
		func(f string) string {
			return "gh api repos/o/r/issues --input - <<EOF\n{\"title\":\"$t\",\"body\":\"x\\n\\n" + f + "\"}\nEOF"
		},
		func(f string) string { return `msg="` + f + `" bash -c 'git commit -m "$msg"'` },
		func(f string) string { return `bash -c 'git commit -m x -m "` + f + `"'` },
		func(f string) string { return `sudo git commit -m x -m "` + f + `"` },
		func(f string) string {
			return "gh api repos/o/r/issues --input - <<'EOF'\n{\"body\":\"x\\n\\n" + f + "\"}\nEOF"
		},
	} {
		for _, footer := range []string{
			"Co-Authored-By: Someone <s@example.com>",
			"Claude-Session: abc",
			"🤖 Generated with [Claude Code](https://claude.com/claude-code)",
		} {
			cmd := command(footer)
			if d := guard.DecideFooters(payload(t, "Bash", cmd, "/tmp")); !d.Deny {
				t.Errorf("command %q: want deny, got allow", cmd)
			}
		}
		cmd := command("no footer")
		if d := guard.DecideFooters(payload(t, "Bash", cmd, "/tmp")); d.Deny {
			t.Errorf("command %q: want allow, got deny on %s", cmd, d.Pattern)
		}
	}
}

func TestDecideFootersDeniesAnUnquotedTrailer(t *testing.T) {
	for _, cmd := range []string{
		`git commit -m x --trailer Co-Authored-By:someone`,
		`git commit -m x --trailer=Co-Authored-By:someone`,
		`gh api repos/o/r/issues -f body=Claude-Session:abc`,
		`gh api repos/o/r/issues -fbody=Claude-Session:abc`,
		`gh api repos/o/r/issues --raw-field=body=Claude-Session:abc`,
	} {
		if d := guard.DecideFooters(payload(t, "Bash", cmd, "/tmp")); !d.Deny {
			t.Errorf("command %q: want deny, got allow", cmd)
		}
	}
}

// Naming a footer is not publishing one.
func TestDecideFootersAllowsAPublishingCallThatNamesAFooter(t *testing.T) {
	for _, cmd := range []string{
		`git commit -m "docs: name the Co-Authored-By: line"`,
		`git commit -m "docs: refuse 'Co-Authored-By:' lines"`,
		`git commit -m "docs: refuse \"Claude-Session:\" lines"`,
		`git commit -m "docs: refuse body=Co-Authored-By: lines"`,
		`git commit -m "docs: refuse 'Generated with' lines"`,
		`git commit -m "docs: the --help text generated with the CLI"`,
		`git commit -F msg.txt && git log -1 | grep -i "co-authored-by:"`,
		`git commit -m`,
		`git commit -F`,
	} {
		if d := guard.DecideFooters(payload(t, "Bash", cmd, "/tmp")); d.Deny {
			t.Errorf("command %q: want allow, got deny on %s", cmd, d.Pattern)
		}
	}
}

func TestDecideFootersAllowsATagOrMergeWithoutAMessage(t *testing.T) {
	for _, cmd := range []string{
		`git merge "$branch" && echo "Co-Authored-By: x"`,
		`git tag "$v"; echo "Co-Authored-By: x"`,
		`git merge -"$x"; echo "Co-Authored-By: x"`,
	} {
		if d := guard.DecideFooters(payload(t, "Bash", cmd, "/tmp")); d.Deny {
			t.Errorf("command %q: want allow, got deny on %s", cmd, d.Pattern)
		}
	}
}

func TestDecideFootersReadsFileANestedScriptPassesOn(t *testing.T) {
	assertFileCasesJudgeContent(t, []fileCase{
		{`bash -c 'cat msg.txt' | git commit -F -`, "msg.txt"},
	})
}

func TestDecideFootersReadsShortOptionsGivenInACluster(t *testing.T) {
	assertFileCasesJudgeContent(t, []fileCase{
		{`git commit -aF msg.txt`, "msg.txt"},
		{`git commit -sF msg.txt`, "msg.txt"},
		{`git commit -aFmsg.txt`, "msg.txt"},
		{`git tag -aF msg.txt v1`, "msg.txt"},
		{`git tag v1 -aF msg.txt`, "msg.txt"},
		{`git merge --no-ff -F msg.txt b`, "msg.txt"},
		{`git merge --file=msg.txt b`, "msg.txt"},
		{`gh pr create -dF body.md -t x`, "body.md"},
		{`gh release create v1 -dF notes.md`, "notes.md"},
		{`gh api repos/o/r/issues -iF body=@body.md`, "body.md"},
		{`gh pr merge 1 --squash --body-file body.md`, "body.md"},
		{`gh pr revert 1 -F body.md`, "body.md"},
	})
}

func TestDecideFootersSeesEverySubcommandThatPublishes(t *testing.T) {
	for _, command := range []string{
		`git tag -am "%" v1`, `git tag -sm "%" v1`, `git tag v1 -am "%"`,
		`git merge --no-ff -m "%" b`, `git merge --message="%" b`,
		`gh pr new --title t --body "%"`, `gh issue new --title t --body "%"`, `gh release new v1 --notes "%"`,
		`gh pr merge 1 --squash --body "%"`, `gh pr revert 1 --body "%"`,
		`gh pr close 1 --comment "%"`, `gh pr reopen 1 --comment "%"`,
		`gh issue close 1 --comment "%"`, `gh issue reopen 1 --comment "%"`,
	} {
		for text, deny := range map[string]bool{"x" + coAuthoredFooter: true, "x": false} {
			cmd := strings.Replace(command, "%", text, 1)
			if d := guard.DecideFooters(payload(t, "Bash", cmd, "/tmp")); d.Deny != deny {
				t.Errorf("command %q: want deny=%v, got deny=%v", cmd, deny, d.Deny)
			}
		}
	}
}
