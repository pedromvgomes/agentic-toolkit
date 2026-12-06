package tests

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pedromvgomes/agentic-toolkit/internal/cli"
)

// runUsageAccountList runs `usage account list` with the given config.yaml
// content, under a HOME and an environment of its own.
func runUsageAccountList(t *testing.T, configYAML, home string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	return runWithUsageConfig(t, configYAML, home, append([]string{"usage", "account", "list"}, args...))
}

// runWithUsageConfig runs the command line args with the given config.yaml
// content, under a HOME and an environment of its own.
func runWithUsageConfig(t *testing.T, configYAML, home string, args []string) (code int, stdout, stderr string) {
	t.Helper()
	cfgHome := t.TempDir()
	writeFile(t, filepath.Join(cfgHome, "agentic-toolkit", "config.yaml"), configYAML)
	base := isolatedLookupEnv(t)
	lookup := func(key string) (string, bool) {
		switch key {
		case "XDG_CONFIG_HOME":
			return cfgHome, true
		case "HOME":
			return home, true
		case "CLAUDE_CONFIG_DIR", "CLAUDE_CODE_ACCOUNT_UUID", "CLAUDE_CODE_ORGANIZATION_UUID", "CLAUDE_CODE_USER_EMAIL":
			return "", false
		}
		return base(key)
	}
	var out, errb bytes.Buffer
	env := isolatedEnv(t, t.TempDir(), strings.NewReader(""), &out, &errb)
	env.LookupEnv = lookup
	code = cli.ExecuteApp(cli.Options{Env: env}, args)
	return code, out.String(), errb.String()
}

func TestUsageAccountListShowsAnExistingAndAMissingRoot(t *testing.T) {
	home := t.TempDir()
	present := filepath.Join(t.TempDir(), "work")
	writeFile(t, filepath.Join(present, "projects", "p", "s.jsonl"), "{}\n")
	missing := filepath.Join(t.TempDir(), "absent")
	cfg := "usage:\n  accounts:\n" +
		"    - harness: claude-code\n      root: " + present + "\n      user_email: work@example.com\n" +
		"    - harness: claude-code\n      root: " + missing + "\n      user_email: gone@example.com\n"

	code, stdout, stderr := runUsageAccountList(t, cfg, home, "--json")

	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr=%q", code, stderr)
	}
	var got struct {
		Own   *struct{ Root, Source string } `json:"own"`
		Roots []struct {
			Root           string `json:"root"`
			Exists         bool   `json:"exists"`
			HasTranscripts bool   `json:"has_transcripts"`
			Source         string `json:"source"`
			Account        struct {
				UserEmail *string `json:"user_email"`
			} `json:"account"`
		} `json:"roots"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, stdout)
	}
	if len(got.Roots) != 2 {
		t.Fatalf("roots = %d, want 2: %s", len(got.Roots), stdout)
	}
	if r := got.Roots[0]; !r.Exists || !r.HasTranscripts || r.Source != "map" || r.Account.UserEmail == nil || *r.Account.UserEmail != "work@example.com" {
		t.Errorf("existing root = %+v", r)
	}
	if r := got.Roots[1]; r.Exists || r.HasTranscripts || r.Source != "map" {
		t.Errorf("missing root = %+v", r)
	}
	if got.Own == nil || got.Own.Root != filepath.Join(home, ".claude") || got.Own.Source != "none" {
		t.Errorf("own = %+v, want the default root with no account", got.Own)
	}
}

func TestUsageAccountListReportsABlankEntryAsFromTheMap(t *testing.T) {
	root := filepath.Join(t.TempDir(), "blank")
	cfg := "usage:\n  accounts:\n    - harness: claude-code\n      root: " + root + "\n"

	code, stdout, stderr := runUsageAccountList(t, cfg, t.TempDir(), "--json")

	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr=%q", code, stderr)
	}
	var got struct {
		Roots []struct {
			Root    string `json:"root"`
			Source  string `json:"source"`
			Account struct {
				UserEmail *string `json:"user_email"`
			} `json:"account"`
		} `json:"roots"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, stdout)
	}
	if len(got.Roots) != 1 || got.Roots[0].Source != "map" || got.Roots[0].Account.UserEmail != nil {
		t.Errorf("roots = %+v, want one root from the map with a null account", got.Roots)
	}
}

func TestUsageAccountListReportsTheEnvironmentAsTheOwnRootsSource(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CLAUDE_CODE_USER_EMAIL", "env@example.com")
	cfgHome := t.TempDir()
	writeFile(t, filepath.Join(cfgHome, "agentic-toolkit", "config.yaml"), "")
	var out, errb bytes.Buffer
	env := isolatedEnv(t, t.TempDir(), strings.NewReader(""), &out, &errb)
	base := env.LookupEnv
	env.LookupEnv = func(key string) (string, bool) {
		switch key {
		case "XDG_CONFIG_HOME":
			return cfgHome, true
		case "HOME":
			return home, true
		case "CLAUDE_CONFIG_DIR", "CLAUDE_CODE_ACCOUNT_UUID", "CLAUDE_CODE_ORGANIZATION_UUID":
			return "", false
		}
		return base(key)
	}

	code := cli.ExecuteApp(cli.Options{Env: env}, []string{"usage", "account", "list"})

	if code != 0 {
		t.Fatalf("exit code = %d; stderr=%q", code, errb.String())
	}
	if !strings.Contains(out.String(), "env@example.com (from environment)") {
		t.Errorf("stdout = %q", out.String())
	}
}

func TestUsageAccountListWithAnUnreadableConfigExitsOneNamingTheKey(t *testing.T) {
	cfg := "usage:\n  accounts:\n    - harness: nope\n      root: /x\n"

	code, _, stderr := runUsageAccountList(t, cfg, t.TempDir())

	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if !strings.Contains(stderr, "usage.accounts.0.harness") {
		t.Errorf("stderr = %q, want it to name usage.accounts.0.harness", stderr)
	}
}

func TestUsageAccountListExpandsTildeAgainstTheInvocationsHome(t *testing.T) {
	home := t.TempDir()
	cfg := "usage:\n  accounts:\n    - harness: claude-code\n      root: ~/.claude\n      user_email: me@example.com\n"

	code, stdout, stderr := runUsageAccountList(t, cfg, home, "--json")

	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr=%q", code, stderr)
	}
	var got struct {
		Own *struct {
			Root, Source string
		} `json:"own"`
		Roots []struct{ Root string } `json:"roots"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, stdout)
	}
	want := filepath.Join(home, ".claude")
	if len(got.Roots) != 1 || got.Roots[0].Root != want {
		t.Fatalf("roots = %+v, want one at %q", got.Roots, want)
	}
	if got.Own == nil || got.Own.Root != want || got.Own.Source != "map" {
		t.Errorf("own = %+v, want %q from the map", got.Own, want)
	}
}

func TestUsageAccountListRejectsRootsThatCollideUnderTheInvocationsHome(t *testing.T) {
	home := t.TempDir()
	cfg := "usage:\n  accounts:\n" +
		"    - harness: claude-code\n      root: ~/x\n      user_email: a@example.com\n" +
		"    - harness: claude-code\n      root: " + filepath.Join(home, "x") + "\n      user_email: b@example.com\n"

	code, stdout, stderr := runUsageAccountList(t, cfg, home)

	if code != 1 {
		t.Fatalf("exit code = %d, want 1; stdout=%q stderr=%q", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "more than one account for") {
		t.Errorf("stderr does not name the duplicate root: %q", stderr)
	}
}

func TestUsageAccountListRejectsARelativeHome(t *testing.T) {
	cfg := "usage:\n  accounts:\n" +
		"    - harness: claude-code\n      root: ~/x\n      user_email: a@example.com\n"

	code, stdout, stderr := runUsageAccountList(t, cfg, "relative/home")

	if code != 1 {
		t.Fatalf("exit code = %d, want 1; stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestUsageAccountListPrintsAConfiguredRootWithItsStateAndAccountSource(t *testing.T) {
	present := filepath.Join(t.TempDir(), "work")
	writeFile(t, filepath.Join(present, "projects", "x.jsonl"), "{}\n")
	cfg := "usage:\n  accounts:\n    - harness: claude-code\n      root: " + present + "\n      user_email: work@example.com\n"

	code, stdout, stderr := runUsageAccountList(t, cfg, t.TempDir())

	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr=%q", code, stderr)
	}
	header := strings.Index(stdout, "configured roots:")
	if header < 0 {
		t.Fatalf("stdout has no configured roots header: %q", stdout)
	}
	section := stdout[header:]
	want := present + " (has transcripts)\n    account: work@example.com (from map)\n"
	if !strings.Contains(section, want) {
		t.Errorf("configured roots section = %q, want it to contain %q", section, want)
	}
}

func TestUsageAccountListWithNoOwnRootOmitsIt(t *testing.T) {
	cfgHome := t.TempDir()
	writeFile(t, filepath.Join(cfgHome, "agentic-toolkit", "config.yaml"), "")
	base := isolatedLookupEnv(t)
	run := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		env := isolatedEnv(t, t.TempDir(), strings.NewReader(""), &out, &errb)
		env.LookupEnv = func(key string) (string, bool) {
			switch key {
			case "XDG_CONFIG_HOME":
				return cfgHome, true
			case "HOME", "CLAUDE_CONFIG_DIR", "CLAUDE_CODE_ACCOUNT_UUID", "CLAUDE_CODE_ORGANIZATION_UUID", "CLAUDE_CODE_USER_EMAIL":
				return "", false
			}
			return base(key)
		}
		code := cli.ExecuteApp(cli.Options{Env: env}, append([]string{"usage", "account", "list"}, args...))
		return code, out.String(), errb.String()
	}

	code, stdout, stderr := run("--json")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr=%q", code, stderr)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, stdout)
	}
	if own, ok := got["own"]; !ok || string(own) != "null" {
		t.Errorf("own = %s (present=%v), want null", own, ok)
	}

	code, stdout, stderr = run()
	if code != 0 {
		t.Fatalf("text exit code = %d, want 0; stderr=%q", code, stderr)
	}
	if strings.Contains(stdout, "own root:") {
		t.Errorf("stdout names an own root: %q", stdout)
	}
}

func TestABadUsageAccountRootLoadsForACommandThatDoesNotReadIt(t *testing.T) {
	cfg := "usage:\n  accounts:\n" +
		"    - harness: claude-code\n      root: .claude-work\n      user_email: a@example.com\n"

	code, stdout, stderr := runWithUsageConfig(t, cfg, t.TempDir(), []string{"version"})
	if code != 0 {
		t.Fatalf("version exit code = %d, want 0; stdout=%q stderr=%q", code, stdout, stderr)
	}

	code, _, stderr = runUsageAccountList(t, cfg, t.TempDir())
	if code != 1 {
		t.Errorf("usage account list exit code = %d, want 1", code)
	}
	if !strings.Contains(stderr, "usage.accounts.0.root") {
		t.Errorf("stderr = %q, want it to name usage.accounts.0.root", stderr)
	}
}

func TestUsageAccountListPrintsTheOwnRootAndAnEmptyConfiguration(t *testing.T) {
	home := t.TempDir()

	code, stdout, stderr := runUsageAccountList(t, "", home)

	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr=%q", code, stderr)
	}
	want := "own root:\n  " + filepath.Join(home, ".claude") + " (missing)\n    account: none (from none)\n" +
		"no roots configured in usage.accounts\n"
	if stdout != want {
		t.Errorf("stdout = %q, want %q", stdout, want)
	}
}

func TestUsageAccountListFindsTranscriptsBehindASymlinkedProjectsDirectory(t *testing.T) {
	synced := t.TempDir()
	writeFile(t, filepath.Join(synced, "p", "x.jsonl"), "{}\n")
	root := filepath.Join(t.TempDir(), "work")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(synced, filepath.Join(root, "projects")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	cfg := "usage:\n  accounts:\n    - harness: claude-code\n      root: " + root + "\n      user_email: work@example.com\n"

	code, stdout, stderr := runUsageAccountList(t, cfg, t.TempDir())

	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr=%q", code, stderr)
	}
	if !strings.Contains(stdout, root+" (has transcripts)") {
		t.Errorf("stdout = %q, want the root to hold transcripts", stdout)
	}
}
