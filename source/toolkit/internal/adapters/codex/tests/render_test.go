package tests

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"

	"github.com/goccy/go-yaml"
	"github.com/pedromvgomes/agentic-toolkit/internal/adapters/codex"
	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
	"github.com/pedromvgomes/agentic-toolkit/internal/resolver"
)

// TestRender_AllCategories renders one of every category codex handles
// and verifies each lands at its expected path, that AGENTS.md carries
// both the instruction body and the rule's index entry, and that the
// manifest keys every whole-owned path relative to ProjectRoot — the
// deliberate divergence from Claude's single-scope-root manifest, since
// subagents land under .codex/agents/ while skills and rules land under
// .agents/.
func TestRender_AllCategories(t *testing.T) {
	tmp := t.TempDir()

	skillFS := makeFS(map[string]string{
		"definitions/skills/foo/SKILL.md":         "ignored — body comes from def.Body\n",
		"definitions/skills/foo/prompts/extra.md": "extra prompt\n",
	})

	plan := makePlan([]resolver.PlannedDefinition{
		pdSkill("foo", "skill desc", "skill body\n", "definitions/skills/foo", "default", skillFS),
		pdRule("style", "style rule", "style body\n", "default"),
		pdAgent("bar", "agent desc", "agent body\n", "sonnet", "default", nil),
		pdInstruction("plan-approval", "approve plans", "approve plans body", "default"),
	}, "default")

	if err := codex.Render(plan, codex.Options{
		Scope:       codex.ScopeProject,
		ProjectRoot: tmp,
	}); err != nil {
		t.Fatalf("Render: %v", err)
	}

	expectFile(t, filepath.Join(tmp, ".agents/skills/foo/SKILL.md"), "skill body")
	expectFile(t, filepath.Join(tmp, ".agents/skills/foo/prompts/extra.md"), "extra prompt")
	expectFile(t, filepath.Join(tmp, ".agents/rules/style.md"), "style body")
	expectFile(t, filepath.Join(tmp, ".codex/agents/bar.toml"), "agent body")

	agentsMD := mustRead(t, filepath.Join(tmp, "AGENTS.md"))
	if !strings.Contains(agentsMD, "approve plans body") {
		t.Errorf("AGENTS.md missing instruction body: %q", agentsMD)
	}
	if !strings.Contains(agentsMD, "[style](.agents/rules/style.md)") || !strings.Contains(agentsMD, "style rule") {
		t.Errorf("AGENTS.md missing rule index entry: %q", agentsMD)
	}

	manifest := mustReadJSON(t, filepath.Join(tmp, ".agents/.agtk-manifest.json"))
	files, _ := manifest["files"].(map[string]any)
	for _, want := range []string{
		".agents/skills/foo/SKILL.md",
		".agents/skills/foo/prompts/extra.md",
		".agents/rules/style.md",
		".codex/agents/bar.toml",
		"AGENTS.md",
	} {
		if _, ok := files[want]; !ok {
			t.Errorf("manifest missing %q (got %v)", want, mapKeys(files))
		}
	}
}

// TestRender_SkillFrontmatter_NameAndDescriptionOnly: Codex's documented
// SKILL.md frontmatter is just name and description — no Claude-only
// keys like allowed-tools or argument-hint leak into it.
func TestRender_SkillFrontmatter_NameAndDescriptionOnly(t *testing.T) {
	tmp := t.TempDir()
	fsys := makeFS(map[string]string{"skills/foo/SKILL.md": "ignored\n"})
	plan := makePlan([]resolver.PlannedDefinition{
		pdSkill("foo", "skill desc", "skill body\n", "skills/foo", "default", fsys),
	}, "default")

	if err := codex.Render(plan, codex.Options{Scope: codex.ScopeProject, ProjectRoot: tmp}); err != nil {
		t.Fatalf("Render: %v", err)
	}

	got := mustRead(t, filepath.Join(tmp, ".agents/skills/foo/SKILL.md"))
	if !strings.HasPrefix(got, "---\nname: foo\ndescription: skill desc\n---\n") {
		t.Errorf("unexpected SKILL.md frontmatter: %q", got)
	}
}

// TestRender_AgentTOML_Extensions verifies CodexAgentExt fields render
// into the subagent's TOML alongside the canonical name/description/
// developer_instructions; the model is the Codex one, not the canonical one.
func TestRender_AgentTOML_Extensions(t *testing.T) {
	tmp := t.TempDir()
	plan := makePlan([]resolver.PlannedDefinition{
		pdAgent("reviewer", "reviews things", "review body\n", "opus", "default", &definitions.CodexAgentExt{
			Model:                "gpt-6.2-sol",
			ModelReasoningEffort: "high",
			SandboxMode:          "workspace-write",
			MCPServers:           []string{"git"},
			SkillsConfig:         []map[string]any{{"name": "foo", "enabled": false}},
		}),
		pdMCP("git", definitions.TransportStdio, &definitions.MCPServer{Command: "git-mcp", Args: []string{"-q"}}, nil, "default"),
	}, "default")

	if err := codex.Render(plan, codex.Options{Scope: codex.ScopeProject, ProjectRoot: tmp}); err != nil {
		t.Fatalf("Render: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(tmp, ".codex/agents/reviewer.toml"))
	if err != nil {
		t.Fatalf("read agent toml: %v", err)
	}
	var got map[string]any
	if err := toml.Unmarshal(raw, &got); err != nil {
		t.Fatalf("parse agent toml: %v\n--- got ---\n%s", err, raw)
	}
	if got["name"] != "reviewer" || got["description"] != "reviews things" {
		t.Errorf("unexpected name/description: %v", got)
	}
	if got["developer_instructions"] != "review body\n" {
		t.Errorf("unexpected developer_instructions: %v", got)
	}
	if got["model"] != "gpt-6.2-sol" {
		t.Errorf("unexpected model: %v", got)
	}
	if got["model_reasoning_effort"] != "high" {
		t.Errorf("unexpected model_reasoning_effort: %v", got)
	}
	if got["sandbox_mode"] != "workspace-write" {
		t.Errorf("unexpected sandbox_mode: %v", got)
	}
	wantServers := map[string]any{"git": map[string]any{"command": "git-mcp", "args": []any{"-q"}}}
	if !reflect.DeepEqual(got["mcp_servers"], wantServers) {
		t.Errorf("mcp_servers = %#v, want %#v", got["mcp_servers"], wantServers)
	}
	wantSkills := map[string]any{"config": []any{map[string]any{"name": "foo", "enabled": false}}}
	if !reflect.DeepEqual(got["skills"], wantSkills) {
		t.Errorf("skills = %#v, want %#v", got["skills"], wantSkills)
	}
}

// TestRender_BearerTokenByTransport: the bearer token variable reaches a
// streamable-http server only; Codex rejects the whole file for it on stdio.
func TestRender_BearerTokenByTransport(t *testing.T) {
	tmp := t.TempDir()
	ext := &definitions.CodexMCPExt{BearerTokenEnvVar: "TOKEN"}
	plan := makePlan([]resolver.PlannedDefinition{
		pdMCP("local", definitions.TransportStdio, &definitions.MCPServer{Command: "run"}, ext, "default"),
		pdMCP("remote", definitions.TransportHTTP, &definitions.MCPServer{URL: "https://x.test"}, ext, "default"),
	}, "default")

	var out bytes.Buffer
	if err := codex.Render(plan, codex.Options{Scope: codex.ScopeProject, ProjectRoot: tmp, Stdout: &out}); err != nil {
		t.Fatalf("Render: %v", err)
	}
	got := mustReadTOML(t, filepath.Join(tmp, ".codex/config.toml"))["mcp_servers"]
	want := map[string]any{
		"local":  map[string]any{"command": "run"},
		"remote": map[string]any{"url": "https://x.test", "bearer_token_env_var": "TOKEN"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("mcp_servers = %#v, want %#v", got, want)
	}
	const note = "codex: mcp \"local\": extensions.codex.bearer_token_env_var not rendered: Codex rejects it on a stdio server\n"
	if strings.Count(out.String(), "bearer_token_env_var not rendered") != 1 || !strings.Contains(out.String(), note) {
		t.Errorf("output = %q, want exactly the note %q", out.String(), note)
	}
}

// TestRender_AgentMCPServerSkipped: a server Codex cannot express, or that the
// plan does not hold, is left out of the subagent that names it and reported.
func TestRender_AgentMCPServerSkipped(t *testing.T) {
	tmp := t.TempDir()
	plan := makePlan([]resolver.PlannedDefinition{
		pdAgent("reviewer", "d", "b\n", "", "default", &definitions.CodexAgentExt{MCPServers: []string{"legacy", "git", "nowhere"}}),
		pdMCP("git", definitions.TransportStdio, &definitions.MCPServer{Command: "git-mcp"}, nil, "default"),
		pdMCP("legacy", definitions.TransportSSE, &definitions.MCPServer{URL: "https://x.test"}, nil, "default"),
	}, "default")

	var out bytes.Buffer
	if err := codex.Render(plan, codex.Options{Scope: codex.ScopeProject, ProjectRoot: tmp, Stdout: &out}); err != nil {
		t.Fatalf("Render: %v", err)
	}
	for _, want := range []string{
		"codex: agent \"reviewer\": mcp \"legacy\" left out: no mcp definition of that name is rendered for Codex\n",
		"codex: agent \"reviewer\": mcp \"nowhere\" left out: no mcp definition of that name is rendered for Codex\n",
		"codex: mcp \"legacy\" not rendered: sse transport has no Codex equivalent (Codex speaks stdio and streamable http)\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	got := mustReadTOML(t, filepath.Join(tmp, ".codex/agents/reviewer.toml"))
	want := map[string]any{"git": map[string]any{"command": "git-mcp"}}
	if !reflect.DeepEqual(got["mcp_servers"], want) {
		t.Errorf("mcp_servers = %#v, want %#v", got["mcp_servers"], want)
	}
}

// TestRender_AgentLossNotes: a tool list with no sandbox mode, and the files
// beside AGENT.md, have no Codex rendering, and each is reported on one line.
func TestRender_AgentLossNotes(t *testing.T) {
	const toolsNote = "codex: agent \"reviewer\": tools not rendered: the subagent is not restricted to them (extensions.codex.sandbox_mode limits what it may write)\n"
	const filesNote = "codex: agent \"reviewer\": companion files not rendered: notes.md, ref/a.txt\n"
	bundle := makeFS(map[string]string{"AGENT.md": "a", "notes.md": "n", "ref/a.txt": "a"})
	for _, c := range []struct {
		name  string
		tools []string
		ext   *definitions.CodexAgentExt
		files fs.FS
		want  string
	}{
		{name: "tools", tools: []string{"Read"}, want: toolsNote},
		{name: "tools, extension without sandbox", tools: []string{"Read"}, ext: &definitions.CodexAgentExt{ModelReasoningEffort: "low"}, want: toolsNote},
		{name: "tools with sandbox", tools: []string{"Read"}, ext: &definitions.CodexAgentExt{SandboxMode: "read-only"}},
		{name: "companions", files: bundle, want: filesNote},
		{name: "entry only", files: makeFS(map[string]string{"AGENT.md": "a"})},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := pdAgent("reviewer", "d", "b\n", "", "default", c.ext)
			d.Definition.(*definitions.Agent).Tools = c.tools
			d.EntryPath, d.SourceFS = "AGENT.md", c.files
			var out bytes.Buffer
			err := codex.Render(makePlan([]resolver.PlannedDefinition{d}, "default"), codex.Options{Scope: codex.ScopeProject, ProjectRoot: t.TempDir(), DryRun: true, Stdout: &out})
			if err != nil {
				t.Fatalf("Render: %v", err)
			}
			var notes strings.Builder
			for _, line := range strings.SplitAfter(out.String(), "\n") {
				if strings.HasPrefix(line, "codex: ") {
					notes.WriteString(line)
				}
			}
			if notes.String() != c.want {
				t.Errorf("notes = %q, want %q", notes.String(), c.want)
			}
		})
	}
}

// TestRender_SkillInvocationNotice: a skill the model may not invoke says so
// at the top of its Codex body; any other skill's body is its own.
func TestRender_SkillInvocationNotice(t *testing.T) {
	const notice = "> Run this only when the user explicitly asks for it — do not invoke it on your own."
	const head = "---\nname: foo\ndescription: d\n---\n\n"
	for _, c := range []struct {
		name, body, want string
		ext              *definitions.ClaudeSkillExt
	}{
		{name: "disabled", body: "\nbody\n", ext: &definitions.ClaudeSkillExt{DisableModelInvocation: true}, want: head + notice + "\n\nbody\n"},
		{name: "disabled, empty body", ext: &definitions.ClaudeSkillExt{DisableModelInvocation: true}, want: head + notice + "\n"},
		{name: "allowed", body: "body\n", ext: &definitions.ClaudeSkillExt{}, want: head + "body\n"},
		{name: "no extension", body: "body\n", want: head + "body\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			tmp := t.TempDir()
			d := pdSkill("foo", "d", c.body, ".", "default", makeFS(map[string]string{"SKILL.md": "s"}))
			d.EntryPath = "SKILL.md"
			d.Definition.(*definitions.Skill).Extensions.Claude = c.ext
			if err := codex.Render(makePlan([]resolver.PlannedDefinition{d}, "default"), codex.Options{Scope: codex.ScopeProject, ProjectRoot: tmp}); err != nil {
				t.Fatalf("Render: %v", err)
			}
			got, err := os.ReadFile(filepath.Join(tmp, ".agents/skills/foo/SKILL.md"))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != c.want {
				t.Errorf("SKILL.md = %q, want %q", got, c.want)
			}
			_, err = os.Stat(filepath.Join(tmp, ".agents/skills/foo/agents/openai.yaml"))
			if written, want := err == nil, strings.HasPrefix(c.name, "disabled"); written != want {
				t.Errorf("invocation policy written = %v, want %v", written, want)
			}
		})
	}
}

// An imported skill keeps its author's frontmatter, where the restriction has
// Claude's own spelling. It is rendered, so it is not reported as dropped.
func TestRender_AnImportedSkillsOwnRestrictionIsKept(t *testing.T) {
	const dropped = `frontmatter key "disable-model-invocation" not rendered`
	for _, c := range []struct {
		item     yaml.MapItem
		disabled bool
	}{
		{yaml.MapItem{Key: "disable-model-invocation", Value: true}, true},
		{yaml.MapItem{Key: "disable-model-invocation", Value: false}, false},
		{yaml.MapItem{Key: "license", Value: true}, false},
	} {
		tmp := t.TempDir()
		d := pdSkill("foo", "d", "b\n", ".", "default", makeFS(map[string]string{"SKILL.md": "s"}))
		d.EntryPath = "SKILL.md"
		d.Definition.(*definitions.Skill).Foreign = yaml.MapSlice{c.item}
		var out bytes.Buffer
		if err := codex.Render(makePlan([]resolver.PlannedDefinition{d}, "default"), codex.Options{Scope: codex.ScopeProject, ProjectRoot: tmp, Stdout: &out}); err != nil {
			t.Fatalf("Render: %v", err)
		}
		_, err := os.Stat(filepath.Join(tmp, ".agents/skills/foo/agents/openai.yaml"))
		if (err == nil) != c.disabled {
			t.Errorf("%v: policy written = %v, want %v", c.item, err == nil, c.disabled)
		}
		if want := c.item.Key == "disable-model-invocation" && !c.disabled; strings.Contains(out.String(), dropped) != want {
			t.Errorf("%v: reported as dropped = %v, want %v:\n%s", c.item, !want, want, out.String())
		}
	}
}

// A skill's own metadata file is the author's, so agtk's policy does not
// replace it, and the render says what is lost.
func TestRender_ASkillsOwnMetadataFileIsKept(t *testing.T) {
	tmp := t.TempDir()
	d := pdSkill("foo", "d", "b\n", ".", "default", makeFS(map[string]string{"SKILL.md": "s", "agents/openai.yaml": "own"}))
	d.EntryPath = "SKILL.md"
	d.Definition.(*definitions.Skill).Extensions.Claude = &definitions.ClaudeSkillExt{DisableModelInvocation: true}
	var out bytes.Buffer
	if err := codex.Render(makePlan([]resolver.PlannedDefinition{d}, "default"), codex.Options{Scope: codex.ScopeProject, ProjectRoot: tmp, Stdout: &out}); err != nil {
		t.Fatalf("Render: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(tmp, ".agents/skills/foo/agents/openai.yaml"))
	if err != nil || string(got) != "own" {
		t.Errorf("agents/openai.yaml = %q, %v; want the skill's own", got, err)
	}
	const note = "codex: skill \"foo\": disable_model_invocation only stated in its body: the skill ships its own agents/openai.yaml\n"
	if !strings.Contains(out.String(), note) {
		t.Errorf("output = %q, want %q", out.String(), note)
	}
}

// TestRender_AgentModel: the canonical model names Claude's models, so it
// stays out of the TOML, and the render says so only when a named model is
// left out with nothing in its place.
func TestRender_AgentModel(t *testing.T) {
	const note = "codex: agent \"reviewer\": model \"opus\" not rendered: the subagent inherits the session's model (extensions.codex.model names a Codex one)\n"
	for _, c := range []struct {
		name, model, wantNote string
		ext                   *definitions.CodexAgentExt
		wantModel             any
	}{
		{name: "claude name", model: "opus", wantNote: note},
		{name: "extension without model", model: "opus", ext: &definitions.CodexAgentExt{SandboxMode: "read-only"}, wantNote: note},
		{name: "codex model", model: "opus", ext: &definitions.CodexAgentExt{Model: "gpt-6.2-sol"}, wantModel: "gpt-6.2-sol"},
		{name: "inherit", model: "inherit"},
		{name: "unset"},
	} {
		t.Run(c.name, func(t *testing.T) {
			tmp := t.TempDir()
			var out bytes.Buffer
			plan := makePlan([]resolver.PlannedDefinition{
				pdAgent("reviewer", "reviews things", "review body\n", c.model, "default", c.ext),
			}, "default")
			if err := codex.Render(plan, codex.Options{Scope: codex.ScopeProject, ProjectRoot: tmp, Stdout: &out}); err != nil {
				t.Fatalf("Render: %v", err)
			}
			got := mustReadTOML(t, filepath.Join(tmp, ".codex/agents/reviewer.toml"))
			if got["model"] != c.wantModel {
				t.Errorf("model = %v, want %v", got["model"], c.wantModel)
			}
			if _, ok := got["skills"]; ok {
				t.Errorf("skills = %v for an agent that configures none", got["skills"])
			}
			var notes string
			for _, line := range strings.SplitAfter(out.String(), "\n") {
				if !strings.HasPrefix(line, "wrote ") {
					notes += line
				}
			}
			if notes != c.wantNote {
				t.Errorf("notes = %q, want %q", notes, c.wantNote)
			}
		})
	}
}

// TestRender_AgentsMD_OmittedWhenNothingToSay: with no instructions and
// no rules, AGENTS.md is neither written nor tracked.
func TestRender_AgentsMD_OmittedWhenNothingToSay(t *testing.T) {
	tmp := t.TempDir()
	fsys := makeFS(map[string]string{"skills/foo/SKILL.md": "ignored\n"})
	plan := makePlan([]resolver.PlannedDefinition{
		pdSkill("foo", "skill desc", "skill body\n", "skills/foo", "default", fsys),
	}, "default")

	if err := codex.Render(plan, codex.Options{Scope: codex.ScopeProject, ProjectRoot: tmp}); err != nil {
		t.Fatalf("Render: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "AGENTS.md")); !os.IsNotExist(err) {
		t.Errorf("AGENTS.md written despite nothing to say (err=%v)", err)
	}
}

// TestRender_Idempotent re-runs the same plan and verifies no errors and
// stable output.
func TestRender_Idempotent(t *testing.T) {
	tmp := t.TempDir()
	plan := simpleProjectPlan()

	for i := range 2 {
		if err := codex.Render(plan, codex.Options{Scope: codex.ScopeProject, ProjectRoot: tmp}); err != nil {
			t.Fatalf("run %d: Render: %v", i, err)
		}
	}
}

// TestRender_DryRun reports planned actions without touching disk.
func TestRender_DryRun(t *testing.T) {
	tmp := t.TempDir()
	plan := simpleProjectPlan()

	var stdout bytes.Buffer
	if err := codex.Render(plan, codex.Options{
		Scope:       codex.ScopeProject,
		ProjectRoot: tmp,
		DryRun:      true,
		Stdout:      &stdout,
	}); err != nil {
		t.Fatalf("Render dry-run: %v", err)
	}
	if !strings.Contains(stdout.String(), "would write") {
		t.Errorf("dry-run output missing 'would write': %q", stdout.String())
	}
	if _, err := os.Stat(filepath.Join(tmp, ".agents")); !os.IsNotExist(err) {
		t.Errorf("dry-run created .agents (should not have)")
	}
}

// TestRender_CollisionRefusedWithoutForce: an existing whole-owned file
// not in the manifest blocks the render.
func TestRender_CollisionRefusedWithoutForce(t *testing.T) {
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, ".agents/rules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, ".agents/rules/style.md"), []byte("user-wrote-this"), 0o644); err != nil {
		t.Fatal(err)
	}

	plan := makePlan([]resolver.PlannedDefinition{
		pdRule("style", "style rule", "agtk body\n", "default"),
	}, "default")

	err := codex.Render(plan, codex.Options{Scope: codex.ScopeProject, ProjectRoot: tmp})
	if err == nil {
		t.Fatalf("expected collision error")
	}
	if !strings.Contains(err.Error(), ".agents/rules/style.md") || !strings.Contains(err.Error(), "--force") {
		t.Errorf("error message should name the colliding path and --force: %v", err)
	}
	got := mustRead(t, filepath.Join(tmp, ".agents/rules/style.md"))
	if got != "user-wrote-this" {
		t.Errorf("collided file overwritten despite refusal: %q", got)
	}
}

// TestRender_CollisionForceOverwrites: --force overwrites a colliding
// file and tracks it in the manifest going forward.
func TestRender_CollisionForceOverwrites(t *testing.T) {
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, ".agents/rules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, ".agents/rules/style.md"), []byte("user-wrote-this"), 0o644); err != nil {
		t.Fatal(err)
	}

	plan := makePlan([]resolver.PlannedDefinition{
		pdRule("style", "style rule", "agtk body\n", "default"),
	}, "default")

	if err := codex.Render(plan, codex.Options{Scope: codex.ScopeProject, ProjectRoot: tmp, Force: true}); err != nil {
		t.Fatalf("Render --force: %v", err)
	}

	got := mustRead(t, filepath.Join(tmp, ".agents/rules/style.md"))
	if !strings.Contains(got, "agtk body") {
		t.Errorf("file not overwritten under --force: %q", got)
	}
	manifest := mustReadJSON(t, filepath.Join(tmp, ".agents/.agtk-manifest.json"))
	files, _ := manifest["files"].(map[string]any)
	if _, ok := files[".agents/rules/style.md"]; !ok {
		t.Errorf("manifest should track the forced file: %v", files)
	}
}

// TestRender_StaleCleanup: a rule dropped from the plan is removed, and
// the manifest keys prove RemoveStale reconstructed its path relative to
// ProjectRoot (not to the manifest's own .agents/ directory).
func TestRender_StaleCleanup(t *testing.T) {
	tmp := t.TempDir()

	planA := makePlan([]resolver.PlannedDefinition{
		pdRule("style", "style rule", "agtk body\n", "default"),
		pdRule("naming", "naming rule", "naming body\n", "default"),
	}, "default")
	if err := codex.Render(planA, codex.Options{Scope: codex.ScopeProject, ProjectRoot: tmp}); err != nil {
		t.Fatalf("Render A: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, ".agents/rules/naming.md")); err != nil {
		t.Fatalf("rules/naming.md not written: %v", err)
	}

	planB := makePlan([]resolver.PlannedDefinition{
		pdRule("style", "style rule", "agtk body\n", "default"),
	}, "default")
	if err := codex.Render(planB, codex.Options{Scope: codex.ScopeProject, ProjectRoot: tmp}); err != nil {
		t.Fatalf("Render B: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, ".agents/rules/naming.md")); !os.IsNotExist(err) {
		t.Errorf("stale rule file was not removed (err=%v)", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, ".agents/rules/style.md")); err != nil {
		t.Errorf("kept rule file disappeared: %v", err)
	}
}

// TestRender_StaleCleanup_AGENTSmd: once the last instruction and rule
// disappear from the plan, AGENTS.md — itself just another whole-owned
// file in this manifest — is cleaned up like any other.
func TestRender_StaleCleanup_AGENTSmd(t *testing.T) {
	tmp := t.TempDir()

	planA := makePlan([]resolver.PlannedDefinition{
		pdInstruction("only", "i", "i body", "default"),
	}, "default")
	if err := codex.Render(planA, codex.Options{Scope: codex.ScopeProject, ProjectRoot: tmp}); err != nil {
		t.Fatalf("Render A: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "AGENTS.md")); err != nil {
		t.Fatalf("AGENTS.md not written: %v", err)
	}

	planB := makePlan(nil, "default")
	if err := codex.Render(planB, codex.Options{Scope: codex.ScopeProject, ProjectRoot: tmp}); err != nil {
		t.Fatalf("Render B: %v", err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "AGENTS.md")); !os.IsNotExist(err) {
		t.Errorf("stale AGENTS.md was not removed (err=%v)", err)
	}
}

// TestRender_InstructionOrder: the entry manifest's `context:` instruction
// renders first in AGENTS.md, stack-named instructions keep the order
// plan.Definitions already carries, and locally scanned instructions
// render last in filename order — even when their declared `name:` fields
// sort the opposite way.
func TestRender_InstructionOrder(t *testing.T) {
	tmp := t.TempDir()

	plan := makePlan([]resolver.PlannedDefinition{
		pdInstruction("stack-a", "stack a", "STACK-A-BODY", "alpha"),
		pdInstruction("stack-b", "stack b", "STACK-B-BODY", "beta"),
		pdScannedInstruction("zzz-name", "scanned first by filename", "SCANNED-FIRST-BODY", "010-first.md"),
		pdScannedInstruction("aaa-name", "scanned second by filename", "SCANNED-SECOND-BODY", "020-second.md"),
		pdContextInstruction("CONTEXT-BODY"),
	}, "alpha", "beta")

	if err := codex.Render(plan, codex.Options{Scope: codex.ScopeProject, ProjectRoot: tmp}); err != nil {
		t.Fatalf("Render: %v", err)
	}

	got := mustRead(t, filepath.Join(tmp, "AGENTS.md"))
	order := []string{"CONTEXT-BODY", "STACK-A-BODY", "STACK-B-BODY", "SCANNED-FIRST-BODY", "SCANNED-SECOND-BODY"}
	var positions []int
	for _, body := range order {
		pos := strings.Index(got, body)
		if pos < 0 {
			t.Fatalf("missing body %q in %q", body, got)
		}
		positions = append(positions, pos)
	}
	for i := 1; i < len(positions); i++ {
		if positions[i-1] >= positions[i] {
			t.Errorf("expected %q before %q, got order %v in %q", order[i-1], order[i], positions, got)
		}
	}
}

// TestRender_InstructionOrder_StackResolvedKeepsPlanOrder: a stack resolved
// on its own carries no stack name, and that alone does not make its
// instructions scanned. They keep the order plan.Definitions carries instead
// of being re-sorted by the filenames they happen to live under.
func TestRender_InstructionOrder_StackResolvedKeepsPlanOrder(t *testing.T) {
	tmp := t.TempDir()

	plan := makePlan([]resolver.PlannedDefinition{
		pdStackResolvedInstruction("aaa-name", "first in plan order", "FIRST-BODY", "020-second.md"),
		pdStackResolvedInstruction("zzz-name", "second in plan order", "SECOND-BODY", "010-first.md"),
	})

	if err := codex.Render(plan, codex.Options{Scope: codex.ScopeProject, ProjectRoot: tmp}); err != nil {
		t.Fatalf("Render: %v", err)
	}

	got := mustRead(t, filepath.Join(tmp, "AGENTS.md"))
	if first, second := strings.Index(got, "FIRST-BODY"), strings.Index(got, "SECOND-BODY"); first < 0 || second < 0 || first > second {
		t.Errorf("expected plan order, got %q", got)
	}
}

// TestRender_UserScope: user scope writes where Codex reads a user's
// instructions, links rules by absolute path, and prunes an AGENTS.md in the
// home directory that its sidecar records.
func TestRender_UserScope(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	// A sidecar recording ~/AGENTS.md is one that owns that file.
	stale := filepath.Join(home, "AGENTS.md")
	mustWrite(t, stale, "old\n")
	mustWrite(t, filepath.Join(home, ".agents/.agtk-manifest.json"),
		`{"version":1,"files":{"AGENTS.md":"0"}}`)

	plan := makePlan([]resolver.PlannedDefinition{
		pdInstruction("only-instruction", "i", "i body", "default"),
		pdRule("style", "style rule", "style body\n", "default"),
	}, "default")
	if err := codex.Render(plan, codex.Options{Scope: codex.ScopeUser}); err != nil {
		t.Fatalf("Render user: %v", err)
	}
	got := mustRead(t, filepath.Join(home, ".codex/AGENTS.md"))
	want := "i body\n\n## Rules\n\n- [style](" + filepath.ToSlash(home) + "/.agents/rules/style.md): style rule\n"
	if got != want {
		t.Errorf("AGENTS.md = %q, want %q", got, want)
	}
	if _, err := os.Lstat(stale); !os.IsNotExist(err) {
		t.Errorf("%s is still there (err %v)", stale, err)
	}
}

func simpleProjectPlan() *resolver.Plan {
	return makePlan([]resolver.PlannedDefinition{
		pdRule("style", "style rule", "style body\n", "default"),
		pdInstruction("plan-approval", "approve", "approve body", "default"),
	}, "default")
}

func expectFile(t *testing.T, path, wantSubstr string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if !strings.Contains(string(got), wantSubstr) {
		t.Errorf("%s missing %q\n--- got ---\n%s", path, wantSubstr, string(got))
	}
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(raw)
}

func mustReadJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return m
}

func mapKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// TestRender_RuleIndexSummary: a rule's index entry carries its
// description; a rule with none falls back to its body's first `# `
// heading, and a rule with neither renders the bare link with no dangling
// `: ` after it.
func TestRender_RuleIndexSummary(t *testing.T) {
	tmp := t.TempDir()

	plan := makePlan([]resolver.PlannedDefinition{
		pdRule("described", "described rule", "# Heading ignored\n\nbody\n", "default"),
		pdRule("headed", "", "intro line\n\n# Headed rule title\n\nbody\n", "default"),
		pdRule("bare", "", "no heading here\n", "default"),
	}, "default")

	if err := codex.Render(plan, codex.Options{
		Scope:       codex.ScopeProject,
		ProjectRoot: tmp,
	}); err != nil {
		t.Fatalf("Render: %v", err)
	}

	agentsMD := mustRead(t, filepath.Join(tmp, "AGENTS.md"))
	for _, want := range []string{
		"- [described](.agents/rules/described.md): described rule\n",
		"- [headed](.agents/rules/headed.md): Headed rule title\n",
		"- [bare](.agents/rules/bare.md)\n",
	} {
		if !strings.Contains(agentsMD, want) {
			t.Errorf("AGENTS.md missing %q:\n%s", want, agentsMD)
		}
	}
	if strings.Contains(agentsMD, ": \n") {
		t.Errorf("AGENTS.md carries a dangling `: `:\n%s", agentsMD)
	}
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
