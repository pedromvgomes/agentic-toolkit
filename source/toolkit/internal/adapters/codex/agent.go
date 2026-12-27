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
	MCPServers            []string       `toml:"mcp_servers,omitempty"`
	SkillsConfig          map[string]any `toml:"skills_config,omitempty"`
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

// renderAgent renders a subagent's whole-owned TOML file under
// .codex/agents/. Body is the canonical field every platform's agent
// carries; Codex's own vocabulary for it is developer_instructions.
func renderAgent(def definitions.Definition) ([]byte, error) {
	a := def.(*definitions.Agent)
	out := agentTOML{
		Name:                  a.Name,
		Description:           a.Description,
		DeveloperInstructions: a.Body,
	}
	if a.Extensions.Codex != nil {
		ext := a.Extensions.Codex
		out.Model = ext.Model
		out.ModelReasoningEffort = ext.ModelReasoningEffort
		out.SandboxMode = ext.SandboxMode
		out.MCPServers = ext.MCPServers
		out.SkillsConfig = ext.SkillsConfig
	}
	raw, err := toml.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("codex: marshal agent toml: %w", err)
	}
	return raw, nil
}
