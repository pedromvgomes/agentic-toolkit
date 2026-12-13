// Package execcontent decides whether a Definition carries content a
// platform executes on its own, as opposed to text a model reads.
//
// A Definition is executable when it is a hook, an MCP server or a settings
// fragment; a skill whose foreign frontmatter carries a `hooks:` key; a skill
// or command that grants tools through `allowed_tools` or `allowed-tools`; a
// skill or command whose body carries dynamic context, an exclamation mark
// followed by a backtick-quoted command, which the harness runs before the
// model sees the text; or an agent whose Claude permission mode is anything
// other than default or plan, or whose Codex sandbox mode is anything other
// than read-only. Other body text that tells the model to run
// something is not executable content: the model decides whether to act on
// it.
package execcontent

import (
	"regexp"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
)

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
	// ReasonAllowedTools is a skill or command that grants tools without
	// asking, through `allowed_tools` or `allowed-tools`.
	ReasonAllowedTools Reason = "allowed-tools"
	// ReasonDynamicContext is a skill or command whose body carries a
	// command the harness runs when the text is loaded.
	ReasonDynamicContext Reason = "dynamic-context"
	// ReasonPermissionMode is an agent whose permission mode is neither
	// default nor plan.
	ReasonPermissionMode Reason = "permission-mode"
	// ReasonSandboxMode is an agent whose Codex sandbox mode is set to
	// anything but read-only.
	ReasonSandboxMode Reason = "sandbox-mode"
)

// foreignHooksKey is the foreign frontmatter key that makes a skill
// executable.
const foreignHooksKey = "hooks"

// dynamicContext matches an exclamation mark followed by a backtick-quoted
// command.
var dynamicContext = regexp.MustCompile("!`[^`\\n]+`")

// foreignAllowedToolsKeys are the foreign frontmatter keys that grant tools.
var foreignAllowedToolsKeys = map[string]bool{"allowed-tools": true, "allowed_tools": true}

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
		if d.Extensions.Claude != nil && len(d.Extensions.Claude.AllowedTools) > 0 {
			return ReasonAllowedTools, true
		}
		for _, item := range d.Foreign {
			if key, ok := item.Key.(string); ok && foreignAllowedToolsKeys[key] {
				return ReasonAllowedTools, true
			}
		}
		if dynamicContext.MatchString(d.Body) {
			return ReasonDynamicContext, true
		}
	case *definitions.Command:
		if d == nil {
			return "", false
		}
		if len(d.Tools) > 0 {
			return ReasonAllowedTools, true
		}
		if dynamicContext.MatchString(d.Body) {
			return ReasonDynamicContext, true
		}
	case *definitions.Agent:
		if d == nil {
			return "", false
		}
		if c := d.Extensions.Codex; c != nil {
			switch c.SandboxMode {
			case "", "read-only":
			default:
				return ReasonSandboxMode, true
			}
		}
		if d.Extensions.Claude == nil {
			return "", false
		}
		switch d.Extensions.Claude.PermissionMode {
		case "", "default", "plan":
		default:
			return ReasonPermissionMode, true
		}
	}
	return "", false
}

// IsExecutable reports whether def is executable.
func IsExecutable(def definitions.Definition) bool {
	_, ok := Detect(def)
	return ok
}
