package codex

import (
	"fmt"

	"github.com/pelletier/go-toml/v2"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
)

// agentTOML is the shape Codex reads a subagent definition in. name,
// description, and developer_instructions are the required fields;
// everything else is an optional CodexAgentExt override.
type agentTOML struct {
	Name                  string         `toml:"name"`
	Description           string         `toml:"description"`
	DeveloperInstructions string         `toml:"developer_instructions"`
	Model                 string         `toml:"model,omitempty"`
	ModelReasoningEffort  string         `toml:"model_reasoning_effort,omitempty"`
	SandboxMode           string         `toml:"sandbox_mode,omitempty"`
	MCPServers            map[string]any `toml:"mcp_servers,omitempty"`
	Skills                *agentSkills   `toml:"skills,omitempty"`
}

// agentSkills is the `skills` table of a subagent, whose `config` key Codex
// reads as an array of tables.
type agentSkills struct {
	Config []map[string]any `toml:"config"`
}

// modelNote reports a canonical model the subagent's TOML leaves out. The
// canonical field names Claude's models, which Codex's provider does not
// offer, and a role's model cannot be changed by whoever spawns it, so only
// extensions.codex.model is rendered. It returns "" when nothing is lost.
func modelNote(a *definitions.Agent) string {
	if a.Model == "" || a.Model == "inherit" {
		return ""
	}
	if ext := a.Extensions.Codex; ext != nil && ext.Model != "" {
		return ""
	}
	return fmt.Sprintf("codex: agent %q: model %q not rendered: the subagent inherits the session's model (extensions.codex.model names a Codex one)", a.Name, a.Model)
}

// grantedServers returns the tables of the MCP servers a subagent names,
// taken from rendered, and a note for each one that is not there. The plan
// holds no definition narrowed to another platform, so a server kept off Codex
// on purpose looks like a name nothing has, and neither fails the render.
func grantedServers(a *definitions.Agent, rendered map[string]any) (map[string]any, []string) {
	if a.Extensions.Codex == nil {
		return nil, nil
	}
	servers := map[string]any{}
	var notes []string
	for _, name := range a.Extensions.Codex.MCPServers {
		entry, ok := rendered[name]
		if !ok {
			notes = append(notes, fmt.Sprintf("codex: agent %q: mcp %q left out: no mcp definition of that name is rendered for Codex", a.Name, name))
			continue
		}
		servers[name] = entry
	}
	return servers, notes
}

// renderAgent renders a subagent's whole-owned TOML file under
// .codex/agents/, with servers as its `mcp_servers` table. Body is the
// canonical field every platform's agent carries; Codex's own vocabulary for
// it is developer_instructions.
func renderAgent(a *definitions.Agent, servers map[string]any) ([]byte, error) {
	out := agentTOML{
		Name:                  a.Name,
		Description:           a.Description,
		DeveloperInstructions: a.Body,
		MCPServers:            servers,
	}
	if a.Extensions.Codex != nil {
		ext := a.Extensions.Codex
		out.Model = ext.Model
		out.ModelReasoningEffort = ext.ModelReasoningEffort
		out.SandboxMode = ext.SandboxMode
		if len(ext.SkillsConfig) > 0 {
			out.Skills = &agentSkills{Config: ext.SkillsConfig}
		}
	}
	raw, err := toml.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("codex: marshal agent toml: %w", err)
	}
	return raw, nil
}
