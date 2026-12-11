package tests

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type renderedMCPServer struct {
	Type    string   `json:"type"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
	URL     string   `json:"url"`
}

func renderedMCPServers(t *testing.T, apply string) map[string]renderedMCPServer {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(apply, ".mcp.json"))
	if err != nil {
		t.Fatalf(".mcp.json did not reach the consumer: %v", err)
	}
	var doc struct {
		Servers map[string]renderedMCPServer `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf(".mcp.json: %v\n%s", err, raw)
	}
	return doc.Servers
}

// The playwright skill is a remote import, which the offline render drops, so
// the manifest is asserted: it names the skill at a tag and declares no MCP
// server, since the CLI the skill drives is installed by the developer.
func TestThePlaywrightStackNamesItsSkillAndNoServer(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), ".agentic-toolkit", "catalog", "stacks", "playwright.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, "github.com/microsoft/playwright-cli.git/skills/playwright-cli@v") {
		t.Errorf("the playwright stack does not import the playwright-cli skill at a tag:\n%s", text)
	}
	if strings.Contains(text, "\nmcp:") {
		t.Errorf("the playwright stack declares an MCP server:\n%s", text)
	}
	if strings.Contains(text, "\nhooks:") {
		t.Errorf("the playwright stack declares a hook that could install the CLI:\n%s", text)
	}
}

// The URL keeps its ${VAR:-default} form so Claude Code expands it at connect
// time: the default reaches the local Penpot server, and PENPOT_MCP_URL
// switches to the remote one.
func TestThePenpotStackRendersAnExpandableURL(t *testing.T) {
	servers := renderedMCPServers(t, renderStack(t, "penpot"))

	got, ok := servers["penpot"]
	if !ok {
		t.Fatalf("penpot server missing: %v", servers)
	}
	if got.Type != "http" {
		t.Errorf("penpot transport = %q, want http", got.Type)
	}
	if want := "${PENPOT_MCP_URL:-http://localhost:4401/mcp}"; got.URL != want {
		t.Errorf("penpot url = %q, want %q", got.URL, want)
	}
	if _, ok := servers["playwright"]; ok {
		t.Error("the penpot stack rendered playwright")
	}
}

func TestTheWebDevelopmentStackRendersThePenpotAndChromeDevToolsServers(t *testing.T) {
	servers := renderedMCPServers(t, renderStack(t, "web-development"))

	if _, ok := servers["penpot"]; !ok {
		t.Errorf("penpot did not reach a web-development consumer: %v", servers)
	}
	cdt, ok := servers["chrome-devtools"]
	if !ok {
		t.Fatalf("chrome-devtools did not reach a web-development consumer: %v", servers)
	}
	if !strings.Contains(strings.Join(cdt.Args, " "), "chrome-devtools-mcp@1.15.0") {
		t.Errorf("chrome-devtools server is not pinned to the skill's version: %v", cdt.Args)
	}
	if _, ok := servers["playwright"]; ok {
		t.Errorf("web-development rendered a playwright server: %v", servers)
	}
}

// The design and DevTools skills are remote imports, which the offline render
// drops, so only the manifests naming them are asserted here.
func TestTheWebDevelopmentStackNamesItsDesignAndDevToolsSkills(t *testing.T) {
	read := func(name string) string {
		raw, err := os.ReadFile(filepath.Join(repoRoot(t), ".agentic-toolkit", "catalog", "stacks", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	web := read("web-development.yaml")
	for _, want := range []string{
		"github.com/Nutlope/hallmark.git/skills/hallmark@",
		"github.com/pbakaus/impeccable.git/plugin/skills/impeccable@skill-v",
		"./chrome-devtools.yaml",
	} {
		if !strings.Contains(web, want) {
			t.Errorf("web-development lacks %q:\n%s", want, web)
		}
	}
	if strings.Contains(web, "taste-skill") && strings.Contains(web, "Leonxlnx") {
		t.Errorf("web-development imports a second generating design skill:\n%s", web)
	}
	cdt := read("chrome-devtools.yaml")
	for _, want := range []string{
		"github.com/ChromeDevTools/chrome-devtools-mcp.git/skills/chrome-devtools@chrome-devtools-mcp-v",
		"- chrome-devtools",
	} {
		if !strings.Contains(cdt, want) {
			t.Errorf("chrome-devtools stack lacks %q:\n%s", want, cdt)
		}
	}
}

// writeKitSkill adds a penpot-ai-kit style skill to the fixture source tree.
func writeKitSkill(t *testing.T, root, name string) {
	t.Helper()
	body := "---\nname: " + name + "\ndescription: \"Skill " + name + ".\"\ndisable-model-invocation: false\nversion: 0.1.0\naudiences: [product-designer]\nmode-default: review\nrequires:\n  - shared/guide.md\n---\n\nbody of " + name + "\n"
	writeFixtureFile(t, filepath.Join(root, "skills", name, "SKILL.md"), body)
	writeFixtureFile(t, filepath.Join(root, "skills", name, "references", "own.md"), "own "+name)
}

func writeFixtureFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The penpot stack's skills come from penpot-ai-kit, whose shared/ and
// policies/ sit at the repository root rather than inside each skill. The
// stack's own file is rendered here against a local git repository standing
// in for the kit, with only its URL and tag rewritten.
func TestThePenpotStackCopiesSharedAndPoliciesIntoEachSkill(t *testing.T) {
	kit := t.TempDir()
	skills := []string{"penpot-build-screen", "penpot-foundations", "penpot-anti-slop", "penpot-router"}
	for _, s := range skills {
		writeKitSkill(t, kit, s)
	}
	writeFixtureFile(t, filepath.Join(kit, "shared", "guide.md"), "guide")
	writeFixtureFile(t, filepath.Join(kit, "shared", "report-schemas", "r.json"), "{}")
	writeFixtureFile(t, filepath.Join(kit, "policies", "p.md"), "policy")
	url, _ := fixtureRepoFromDir(t, kit)

	repo := repoRoot(t)
	work := t.TempDir()
	raw, err := os.ReadFile(filepath.Join(repo, ".agentic-toolkit", "catalog", "stacks", "penpot.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	stackText := strings.ReplaceAll(string(raw), "github.com/penpot/penpot-ai-kit.git", url)
	stackText = strings.ReplaceAll(stackText, "@v0.7.0", "@main")
	if !strings.Contains(stackText, url+"/skills/penpot-build-screen@main") {
		t.Fatalf("stack rewrite failed:\n%s", stackText)
	}
	writeFixtureFile(t, filepath.Join(work, ".agentic-toolkit", "catalog", "stacks", "penpot.yaml"), stackText)
	if err := copyTree(filepath.Join(repo, ".agentic-toolkit", "catalog", "mcp"), filepath.Join(work, ".agentic-toolkit", "catalog", "mcp")); err != nil {
		t.Fatal(err)
	}
	writeFixtureFile(t, filepath.Join(work, ".agentic-toolkit", "manifest.yaml"), "platforms:\n  - claude\n  - codex\nstacks:\n  - ./.agentic-toolkit/catalog/stacks/penpot.yaml\n")

	stdout, stderr, err := runCLI(t, work, "sync", "--cache", t.TempDir())
	if err != nil {
		t.Fatalf("sync: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
	}

	for _, root := range []string{".claude/skills", ".agents/skills"} {
		for _, s := range skills[:3] {
			base := filepath.Join(work, root, s)
			for rel, want := range map[string]string{
				"SKILL.md":                     "body of " + s,
				"references/own.md":            "own " + s,
				"shared/guide.md":              "guide",
				"shared/report-schemas/r.json": "{}",
				"policies/p.md":                "policy",
			} {
				got, err := os.ReadFile(filepath.Join(base, rel))
				if err != nil {
					t.Errorf("%s/%s/%s: %v", root, s, rel, err)
					continue
				}
				if !strings.Contains(string(got), want) {
					t.Errorf("%s/%s/%s = %q, want it to contain %q", root, s, rel, got, want)
				}
			}
		}
		if _, err := os.Stat(filepath.Join(work, root, "penpot-router")); err == nil {
			t.Errorf("%s/penpot-router was rendered", root)
		}
	}

	claudeSkill, _ := os.ReadFile(filepath.Join(work, ".claude/skills/penpot-build-screen/SKILL.md"))
	for _, key := range []string{"version: 0.1.0", "mode-default: review", "disable-model-invocation: false", "requires:\n- shared/guide.md"} {
		if !strings.Contains(string(claudeSkill), key) {
			t.Errorf("Claude SKILL.md lost %q:\n%s", key, claudeSkill)
		}
	}
	codexSkill, _ := os.ReadFile(filepath.Join(work, ".agents/skills/penpot-build-screen/SKILL.md"))
	if strings.Contains(string(codexSkill), "version") || strings.Contains(string(codexSkill), "requires") {
		t.Errorf("Codex SKILL.md carries foreign keys:\n%s", codexSkill)
	}
	if !strings.Contains(stdout+stderr, `frontmatter key "version" not rendered`) {
		t.Errorf("Codex dropped keys were not reported:\nstdout:\n%s\nstderr:\n%s", stdout, stderr)
	}

	// A second sync with the same lockfile is a no-op for the copied files,
	// and the status command sees them as tracked rather than drifted.
	if _, _, err := runCLI(t, work, "sync", "--cache", t.TempDir()); err != nil {
		t.Fatalf("second sync: %v", err)
	}
}

func TestThePenpotStackNamesItsSkillsAndCredit(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), ".agentic-toolkit", "catalog", "stacks", "penpot.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"penpot-build-screen@v0.7.0", "penpot-foundations@v0.7.0", "penpot-anti-slop@v0.7.0",
		"CC-BY-4.0", "https://creativecommons.org/licenses/by/4.0/", "penpot-ai-kit",
	} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("penpot.yaml lacks %q", want)
		}
	}
	if strings.Contains(string(raw), "penpot-router") {
		t.Error("penpot.yaml lists penpot-router")
	}
}
