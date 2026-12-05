// Package execcontent decides whether a Definition carries content a
// platform executes on its own, as opposed to text a model reads.
//
// A Definition is executable when it is a hook, an MCP server or a settings
// fragment, or when it is a skill whose foreign frontmatter carries a
// `hooks:` key. Text in a body that tells the model to run something is not
// executable content: the model decides whether to act on it, so it is
// never detected here.
package execcontent

import "github.com/pedromvgomes/agentic-toolkit/internal/definitions"

// Reason names why a Definition is executable.
type Reason string

const (
	// ReasonHook is a hook: the platform runs its handler when its event
	// fires.
	ReasonHook Reason = "hook"
	// ReasonMCPServer is an MCP server: the platform starts or connects to
	// it.
	ReasonMCPServer Reason = "mcp-server"
	// ReasonSetting is a settings fragment, which can grant permissions,
	// set environment variables or register hooks of its own.
	ReasonSetting Reason = "setting"
	// ReasonSkillHooks is a skill whose foreign frontmatter declares
	// `hooks:`, which the Claude adapter writes back into the rendered
	// skill.
	ReasonSkillHooks Reason = "skill-hooks"
)

// foreignHooksKey is the foreign frontmatter key that makes a skill
// executable.
const foreignHooksKey = "hooks"

// Detect reports whether def is executable and why. A nil Definition is
// not executable.
func Detect(def definitions.Definition) (Reason, bool) {
	switch d := def.(type) {
	case *definitions.Hook:
		if d != nil {
			return ReasonHook, true
		}
	case *definitions.MCPServer:
		if d != nil {
			return ReasonMCPServer, true
		}
	case *definitions.Setting:
		if d != nil {
			return ReasonSetting, true
		}
	case *definitions.Skill:
		if d == nil {
			return "", false
		}
		for _, item := range d.Foreign {
			if key, ok := item.Key.(string); ok && key == foreignHooksKey {
				return ReasonSkillHooks, true
			}
		}
	}
	return "", false
}

// IsExecutable reports whether def is executable.
func IsExecutable(def definitions.Definition) bool {
	_, ok := Detect(def)
	return ok
}
