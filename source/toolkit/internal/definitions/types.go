// Package definitions models the agentic-toolkit definition catalog.
// Every asset in a catalog (.agentic-toolkit/catalog/) deserializes into one of the typed structs
// declared here. The structs are the canonical schema; SCHEMA.md is
// generated from them via source/toolkit/tools/schemagen.
package definitions

//go:generate go run ../../tools/schemagen

import (
	"github.com/goccy/go-yaml"
	hatua "hatua.dev/go"
)

// Category names a definition kind. The category is encoded both by the
// directory it lives in (<catalog>/<category>/...) and by the type field
// in the file's frontmatter. Parser cross-checks the two.
type Category string

const (
	CategorySkill       Category = "skill"
	CategoryAgent       Category = "agent"
	CategoryCommand     Category = "command"
	CategoryRule        Category = "rule"
	CategoryInstruction Category = "instruction"
	CategoryHook        Category = "hook"
	CategoryMCP         Category = "mcp"
	CategorySetting     Category = "setting"
	CategoryWorkflow    Category = "workflow"
	CategoryReviewNote  Category = "review-note"
)

// AllCategories lists the ten category kinds in their canonical order.
var AllCategories = []Category{
	CategorySkill,
	CategoryAgent,
	CategoryCommand,
	CategoryRule,
	CategoryInstruction,
	CategoryHook,
	CategoryMCP,
	CategorySetting,
	CategoryWorkflow,
	CategoryReviewNote,
}

// CategoryDir returns the directory name (under a catalog or a convention
// root) for a category.
func (c Category) CategoryDir() string {
	switch c {
	case CategorySkill:
		return "skills"
	case CategoryAgent:
		return "agents"
	case CategoryCommand:
		return "commands"
	case CategoryRule:
		return "rules"
	case CategoryInstruction:
		return "instructions"
	case CategoryHook:
		return "hooks"
	case CategoryMCP:
		return "mcp"
	case CategorySetting:
		return "settings"
	case CategoryWorkflow:
		return "workflows"
	case CategoryReviewNote:
		return "review-notes"
	}
	return ""
}

// CategoryFromDir returns the Category for a directory name. Empty Category
// when the dir is unknown.
func CategoryFromDir(dir string) Category {
	for _, c := range AllCategories {
		if c.CategoryDir() == dir {
			return c
		}
	}
	return ""
}

// Platform names a target agentic-coding platform. Adapters render the
// canonical schema into each platform's native format.
type Platform string

const (
	PlatformClaude   Platform = "claude"
	PlatformCursor   Platform = "cursor"
	PlatformCopilot  Platform = "copilot"
	PlatformOpenCode Platform = "opencode"
	PlatformAgents   Platform = "agents"
	PlatformCodex    Platform = "codex"
)

// AllPlatforms is the canonical list of supported platforms.
var AllPlatforms = []Platform{
	PlatformClaude,
	PlatformCursor,
	PlatformCopilot,
	PlatformOpenCode,
	PlatformAgents,
	PlatformCodex,
}

// IsKnownPlatform reports whether p is in AllPlatforms.
func IsKnownPlatform(p Platform) bool {
	for _, k := range AllPlatforms {
		if k == p {
			return true
		}
	}
	return false
}

// Common is embedded by every category struct. It carries the metadata
// needed to identify, describe, and route a definition across platforms.
//
// Category is determined by file location (<catalog>/<category>/...),
// not by a frontmatter field — there is no `type:` field in YAML. The
// parser sets the in-memory category via Definition.Category().
type Common struct {
	Name        string     `yaml:"name,omitempty"      agtkdoc:"Optional. If present, must equal the path-derived name. If absent, derived from the file path."`
	Description string     `yaml:"description"         agtkdoc:"required;One-line summary used by adapters and discovery surfaces."`
	Platforms   []Platform `yaml:"platforms,omitempty" agtkdoc:"Target platform allowlist. Omit when the definition works on every platform; only set this to *narrow* (e.g. a Claude-only skill that depends on Claude features)."`
	Tags        []string   `yaml:"tags,omitempty"      agtkdoc:"Free-form tags for grouping and filtering."`
	Requires    []string   `yaml:"requires,omitempty"  agtkdoc:"Definitions this one does not work without, in 'category/name' form (e.g. agents/wrap-session-reviewer). The resolver pulls in anything listed here that no stack names, transitively, and reports each one as a diagnostic \u2014 so a stack listing a skill gets the subagent it dispatches to rather than rendering something that fails the moment it delegates."`
}

// Definition is implemented by every category struct.
type Definition interface {
	GetCommon() *Common
	Category() Category
	// validate runs cross-field checks not expressible in YAML decode.
	// Path is the source file path, used in error messages.
	validate(path string) error
}

// ===== Skill =====

type Skill struct {
	Common     `yaml:",inline"`
	Extensions SkillExtensions `yaml:"extensions,omitempty" agtkdoc:"Per-platform extension blocks."`
	Body       string          `yaml:"-"`

	// Foreign holds the top-level frontmatter keys of a skill imported from
	// a third party's repository that agtk does not model, in source order
	// with their values intact. Only ParseForeignSkill sets it; a skill
	// authored in a stack's own repo is parsed strictly and has none. The
	// Claude adapter writes them back after the modelled keys; the Codex
	// adapter documents only name and description and reports each one it
	// drops.
	Foreign yaml.MapSlice `yaml:"-"`
}

type SkillExtensions struct {
	Claude *ClaudeSkillExt `yaml:"claude,omitempty"`
}

type ClaudeSkillExt struct {
	AllowedTools           []string `yaml:"allowed_tools,omitempty"            agtkdoc:"Tool allowlist for the skill (Claude-specific)."`
	ArgumentHint           string   `yaml:"argument_hint,omitempty"            agtkdoc:"Free-form hint shown when the skill is invoked as a slash command (e.g. \"<goal>\")."`
	DisableModelInvocation bool     `yaml:"disable_model_invocation,omitempty" agtkdoc:"If true, the model cannot auto-invoke this skill; only the user can run it explicitly."`
}

func (s *Skill) GetCommon() *Common { return &s.Common }
func (*Skill) Category() Category   { return CategorySkill }

// ===== Rule =====

type Rule struct {
	Common     `yaml:",inline"`
	Paths      []string       `yaml:"paths,omitempty"      agtkdoc:"Doublestar globs scoping when this rule auto-attaches. Empty + always=false means manual-only."`
	Always     bool           `yaml:"always,omitempty"     agtkdoc:"If true, the rule always applies regardless of paths."`
	Extensions RuleExtensions `yaml:"extensions,omitempty" agtkdoc:"Per-platform extension blocks."`
	Body       string         `yaml:"-"`
}

type RuleExtensions struct {
	Cursor *CursorRuleExt `yaml:"cursor,omitempty"`
}

type CursorRuleExt struct {
	Description string `yaml:"description,omitempty" agtkdoc:"Cursor-specific description override emitted into .mdc frontmatter."`
}

func (r *Rule) GetCommon() *Common { return &r.Common }
func (*Rule) Category() Category   { return CategoryRule }

// ===== Instruction =====

type Instruction struct {
	Common `yaml:",inline"`
	Body   string `yaml:"-"`
}

func (i *Instruction) GetCommon() *Common { return &i.Common }
func (*Instruction) Category() Category   { return CategoryInstruction }

// ===== Agent =====

type Agent struct {
	Common     `yaml:",inline"`
	Model      string          `yaml:"model,omitempty"      agtkdoc:"Model shorthand: inherit, sonnet, opus, haiku, fable, or a full model id. Not validated: an unknown value is rendered as written. These are Claude's names, so the Codex adapter does not render this field; see extensions.codex.model."`
	Tools      []string        `yaml:"tools,omitempty"      agtkdoc:"Tool allowlist (Claude tool-name vocabulary). Empty = inherit."`
	Color      AgentColor      `yaml:"color,omitempty"      agtkdoc:"UI color hint. One of: red, blue, green, yellow, purple, orange, pink, cyan."`
	Extensions AgentExtensions `yaml:"extensions,omitempty" agtkdoc:"Per-platform extension blocks."`
	Body       string          `yaml:"-"`
}

type AgentColor string

const (
	AgentColorRed    AgentColor = "red"
	AgentColorBlue   AgentColor = "blue"
	AgentColorGreen  AgentColor = "green"
	AgentColorYellow AgentColor = "yellow"
	AgentColorPurple AgentColor = "purple"
	AgentColorOrange AgentColor = "orange"
	AgentColorPink   AgentColor = "pink"
	AgentColorCyan   AgentColor = "cyan"
)

// AllAgentColors enumerates accepted color values.
var AllAgentColors = []AgentColor{
	AgentColorRed, AgentColorBlue, AgentColorGreen, AgentColorYellow,
	AgentColorPurple, AgentColorOrange, AgentColorPink, AgentColorCyan,
}

type AgentExtensions struct {
	Claude   *ClaudeAgentExt   `yaml:"claude,omitempty"`
	Cursor   *CursorAgentExt   `yaml:"cursor,omitempty"`
	OpenCode *OpenCodeAgentExt `yaml:"opencode,omitempty"`
	Codex    *CodexAgentExt    `yaml:"codex,omitempty"`
}

type ClaudeAgentExt struct {
	DisallowedTools []string `yaml:"disallowed_tools,omitempty" agtkdoc:"Denylist applied before the canonical Tools allowlist."`
	PermissionMode  string   `yaml:"permission_mode,omitempty"  agtkdoc:"Claude permission mode override (default, acceptEdits, plan, ...)."`
	MaxTurns        int      `yaml:"max_turns,omitempty"        agtkdoc:"Hard cap on agentic turns."`
	Memory          string   `yaml:"memory,omitempty"           agtkdoc:"Persistent memory scope: user, project, or local."`
	Background      bool     `yaml:"background,omitempty"       agtkdoc:"Run as a background task."`
	Effort          string   `yaml:"effort,omitempty"           agtkdoc:"Effort level: low, medium, high, xhigh, max."`
	Isolation       string   `yaml:"isolation,omitempty"        agtkdoc:"Set to 'worktree' to isolate the agent in a git worktree."`
	InitialPrompt   string   `yaml:"initial_prompt,omitempty"   agtkdoc:"Auto-submitted first turn when run as the main agent."`
}

type CursorAgentExt struct {
	ReadOnly     bool `yaml:"readonly,omitempty"      agtkdoc:"Restrict the agent to read-only tools."`
	IsBackground bool `yaml:"is_background,omitempty" agtkdoc:"Run as a non-blocking parallel agent."`
}

type OpenCodeAgentExt struct {
	Mode        string  `yaml:"mode,omitempty"        agtkdoc:"OpenCode agent mode: primary, subagent, or all."`
	Temperature float64 `yaml:"temperature,omitempty" agtkdoc:"Sampling temperature."`
	TopP        float64 `yaml:"top_p,omitempty"       agtkdoc:"Top-p nucleus sampling."`
	Hidden      bool    `yaml:"hidden,omitempty"      agtkdoc:"Hide the agent from the picker (subagents only)."`
	Steps       int     `yaml:"steps,omitempty"       agtkdoc:"Maximum iterations."`
}

// CodexAgentExt carries the Codex-specific subagent config that has no
// canonical equivalent. Canonical Name/Description/Body map directly onto
// Codex's required name/description/developer_instructions keys; everything
// Codex-only lives here, the model included, since canonical Model names
// Claude's models.
type CodexAgentExt struct {
	Model                string           `yaml:"model,omitempty"                  agtkdoc:"Codex model id for this subagent. Omit to inherit the session's model."`
	ModelReasoningEffort string           `yaml:"model_reasoning_effort,omitempty" agtkdoc:"Codex reasoning-effort override for this subagent."`
	SandboxMode          string           `yaml:"sandbox_mode,omitempty"           agtkdoc:"Codex sandbox mode override for this subagent."`
	MCPServers           []string         `yaml:"mcp_servers,omitempty"            agtkdoc:"Names of mcp definitions this subagent is granted, by (category, name). A name with no server rendered for Codex is left out and reported."`
	SkillsConfig         []map[string]any `yaml:"skills_config,omitempty"          agtkdoc:"Codex skills.config entries scoped to this subagent, each naming a skill by name or path and setting enabled."`
}

func (a *Agent) GetCommon() *Common { return &a.Common }
func (*Agent) Category() Category   { return CategoryAgent }

// ===== Command =====

type Command struct {
	Common       `yaml:",inline"`
	Model        string            `yaml:"model,omitempty"         agtkdoc:"Model shorthand or full model id."`
	Tools        []string          `yaml:"tools,omitempty"         agtkdoc:"Tool allowlist. Empty = inherit."`
	ArgumentHint string            `yaml:"argument_hint,omitempty" agtkdoc:"Free-form hint shown in the command picker (e.g. \"<branch-name>\")."`
	Extensions   CommandExtensions `yaml:"extensions,omitempty"    agtkdoc:"Per-platform extension blocks."`
	Body         string            `yaml:"-"`
}

type CommandExtensions struct {
	OpenCode *OpenCodeCmdExt `yaml:"opencode,omitempty"`
	Copilot  *CopilotCmdExt  `yaml:"copilot,omitempty"`
}

type OpenCodeCmdExt struct {
	Agent   string `yaml:"agent,omitempty"   agtkdoc:"OpenCode agent that runs this command."`
	Subtask bool   `yaml:"subtask,omitempty" agtkdoc:"If true, force execution as a subagent."`
}

type CopilotCmdExt struct {
	Mode string `yaml:"mode,omitempty" agtkdoc:"Copilot chat mode: ask, edit, or agent."`
}

func (c *Command) GetCommon() *Common { return &c.Common }
func (*Command) Category() Category   { return CategoryCommand }

// ===== Hook =====

type Hook struct {
	Common     `yaml:",inline"`
	Event      string         `yaml:"event"                agtkdoc:"required;Lifecycle event the hook attaches to. See SCHEMA.md for portable vs platform-specific events."`
	Matcher    string         `yaml:"matcher,omitempty"    agtkdoc:"Regex (or pipe-separated list) matching the event payload. Empty = match all."`
	Handler    HookHandler    `yaml:"handler"              agtkdoc:"required;What to run when the hook fires."`
	FailClosed bool           `yaml:"fail_closed,omitempty" agtkdoc:"If true, a non-zero exit blocks the action; default is fail-open."`
	Timeout    int            `yaml:"timeout,omitempty"    agtkdoc:"Timeout in seconds; 0 = platform default. Written through to the platform unconverted."`
	Extensions HookExtensions `yaml:"extensions,omitempty" agtkdoc:"Per-platform extension blocks."`
}

type HookHandler struct {
	Type    HandlerType `yaml:"type"              agtkdoc:"required;Handler kind: command or prompt. Codex runs command handlers only \u2014 it parses a prompt handler but never executes it, so one is reported and skipped when rendering for that platform."`
	Command string      `yaml:"command,omitempty" agtkdoc:"Shell command (handler type=command)."`
	Prompt  string      `yaml:"prompt,omitempty"  agtkdoc:"Prompt template (handler type=prompt)."`
	Model   string      `yaml:"model,omitempty"   agtkdoc:"Model override for prompt-type handlers."`
}

type HandlerType string

const (
	HandlerCommand HandlerType = "command"
	HandlerPrompt  HandlerType = "prompt"
)

// AllHandlerTypes enumerates accepted canonical handler type values.
var AllHandlerTypes = []HandlerType{HandlerCommand, HandlerPrompt}

type HookExtensions struct {
	Claude *ClaudeHookExt `yaml:"claude,omitempty"`
	Cursor *CursorHookExt `yaml:"cursor,omitempty"`
	Codex  *CodexHookExt  `yaml:"codex,omitempty"`
}

type ClaudeHookExt struct {
	HTTPHandler    *ClaudeHTTPHandler    `yaml:"http,omitempty"           agtkdoc:"Claude-only http handler config."`
	MCPToolHandler *ClaudeMCPToolHandler `yaml:"mcp_tool,omitempty"  agtkdoc:"Claude-only mcp_tool handler config."`
	AgentHandler   *ClaudeAgentHandler   `yaml:"agent,omitempty"        agtkdoc:"Claude-only agent handler config."`
	StatusMessage  string                `yaml:"status_message,omitempty" agtkdoc:"UI message shown while the hook runs."`
	Once           bool                  `yaml:"once,omitempty"           agtkdoc:"Fire only once per session."`
}

type ClaudeHTTPHandler struct {
	URL            string            `yaml:"url"`
	Headers        map[string]string `yaml:"headers,omitempty"`
	AllowedEnvVars []string          `yaml:"allowed_env_vars,omitempty"`
}

type ClaudeMCPToolHandler struct {
	Server string                 `yaml:"server"`
	Tool   string                 `yaml:"tool"`
	Input  map[string]interface{} `yaml:"input,omitempty"`
}

type ClaudeAgentHandler struct {
	Prompt string `yaml:"prompt"`
	Model  string `yaml:"model,omitempty"`
}

type CursorHookExt struct {
	LoopLimit int `yaml:"loop_limit,omitempty" agtkdoc:"Cursor-specific loop guard for hooks that re-trigger themselves."`
}

// CodexHookExt carries the one Codex-specific hook option with no
// canonical equivalent. Canonical Event/Matcher/Handler/Timeout/FailClosed
// already match Codex's own hook shape closely enough to reuse directly;
// only command and mcp_tool Handler.Type values run on Codex today —
// prompt and agent are parsed but never execute.
type CodexHookExt struct {
	Async bool `yaml:"async,omitempty" agtkdoc:"Run this command hook asynchronously while Codex continues (Codex-specific)."`
}

func (h *Hook) GetCommon() *Common { return &h.Common }
func (*Hook) Category() Category   { return CategoryHook }

// ===== MCPServer =====

type MCPServer struct {
	Common     `yaml:",inline"`
	Transport  Transport         `yaml:"transport"            agtkdoc:"required;One of stdio, http, sse. Codex has no sse client, so an sse server is reported and skipped when rendering for that platform."`
	Command    string            `yaml:"command,omitempty"    agtkdoc:"Executable for stdio transport. Supports ${VAR} expansion on Claude; see Variable expansion for Codex."`
	Args       []string          `yaml:"args,omitempty"       agtkdoc:"Arguments for stdio transport."`
	Env        map[string]string `yaml:"env,omitempty"        agtkdoc:"Environment variables for stdio transport."`
	URL        string            `yaml:"url,omitempty"        agtkdoc:"Endpoint URL for http/sse transport."`
	Headers    map[string]string `yaml:"headers,omitempty"    agtkdoc:"Static request headers for http/sse transport."`
	OAuth      *OAuthConfig      `yaml:"oauth,omitempty"      agtkdoc:"OAuth configuration for http/sse transport."`
	Extensions MCPExtensions     `yaml:"extensions,omitempty" agtkdoc:"Per-platform extension blocks."`
}

type Transport string

const (
	TransportStdio Transport = "stdio"
	TransportHTTP  Transport = "http"
	TransportSSE   Transport = "sse"
)

// AllTransports enumerates the canonical transport values.
var AllTransports = []Transport{TransportStdio, TransportHTTP, TransportSSE}

type OAuthConfig struct {
	ClientID              string   `yaml:"client_id,omitempty"                agtkdoc:"Pre-configured OAuth client id."`
	CallbackPort          int      `yaml:"callback_port,omitempty"            agtkdoc:"Fixed local port for the OAuth callback."`
	AuthServerMetadataURL string   `yaml:"auth_server_metadata_url,omitempty" agtkdoc:"OAuth metadata discovery URL override."`
	Scopes                []string `yaml:"scopes,omitempty"                   agtkdoc:"Requested OAuth scopes (canonical: array; Claude adapter joins to a space-separated string)."`
}

type MCPExtensions struct {
	Claude   *ClaudeMCPExt   `yaml:"claude,omitempty"`
	OpenCode *OpenCodeMCPExt `yaml:"opencode,omitempty"`
	Codex    *CodexMCPExt    `yaml:"codex,omitempty"`
}

type ClaudeMCPExt struct {
	HeadersHelper string `yaml:"headers_helper,omitempty" agtkdoc:"Path or command emitting JSON headers at connection time (Claude-only)."`
	WSURL         string `yaml:"ws_url,omitempty"         agtkdoc:"WebSocket URL for Claude's ws transport (out of canonical)."`
}

type OpenCodeMCPExt struct {
	Enabled *bool `yaml:"enabled,omitempty" agtkdoc:"OpenCode-specific enable toggle."`
	Timeout int   `yaml:"timeout,omitempty" agtkdoc:"OpenCode-specific connect timeout in ms."`
}

// CodexMCPExt carries Codex's mcp_servers table options that have no
// canonical equivalent (canonical Transport/Command/Env/URL/Headers/
// OAuth already cover the connection shape itself), plus the one
// canonical fields a server may need to differ on per platform: a server
// that is told which client it serves takes a different argv under
// Codex than under Claude, and Codex expands no variable in an argv or a
// url. Splitting it into two definitions would rename it — the
// definition's name is the name the server is addressed by.
type CodexMCPExt struct {
	Args              []string `yaml:"args,omitempty"                 agtkdoc:"Replaces the canonical args when Codex needs different ones — a server told which client it is talking to, say. Stdio transport only; omit to inherit the canonical args."`
	URL               string   `yaml:"url,omitempty"                  agtkdoc:"Replaces the canonical url, say when that one holds a variable Codex does not expand. Http transport only; omit to inherit the canonical url."`
	EnvVars           []string `yaml:"env_vars,omitempty"             agtkdoc:"Names of variables Codex copies from its environment into the server's, added to those the canonical env passes through. A name listed here replaces the canonical env entry of that name. Stdio transport only."`
	EnabledTools      []string `yaml:"enabled_tools,omitempty"        agtkdoc:"Tool allowlist for this server (Codex-specific)."`
	DisabledTools     []string `yaml:"disabled_tools,omitempty"       agtkdoc:"Tool denylist for this server (Codex-specific)."`
	ApprovalMode      string   `yaml:"approval_mode,omitempty"        agtkdoc:"Default tool-approval behaviour for this server, rendered as Codex's default_tools_approval_mode (Codex-specific)."`
	StartupTimeoutSec int      `yaml:"startup_timeout_sec,omitempty"  agtkdoc:"Seconds to wait for the server to start (Codex-specific)."`
	Required          bool     `yaml:"required,omitempty"             agtkdoc:"If true, Codex refuses to start without this server (Codex-specific)."`
	BearerTokenEnvVar string   `yaml:"bearer_token_env_var,omitempty" agtkdoc:"Env var holding a bearer token for this server (Codex-specific). Streamable http only. Replaces a canonical Authorization header."`
}

func (m *MCPServer) GetCommon() *Common { return &m.Common }
func (*MCPServer) Category() Category   { return CategoryMCP }

// ===== Setting =====

// Setting carries an arbitrary fragment that adapters merge into the
// platform's settings file (Claude's settings.json, etc.). The fragment is
// intentionally untyped: agtk does not validate the platform's settings
// vocabulary — adapters do, at render time. Top-level keys in Value map
// 1:1 to top-level keys in the rendered settings file; agtk's
// last-stack-wins dedupe applies to the whole Setting definition (not to
// individual keys inside Value).
type Setting struct {
	Common `yaml:",inline"`
	Value  map[string]any `yaml:"value" agtkdoc:"required;Settings fragment merged into the platform's settings file. Top-level keys map 1:1 to settings keys (e.g. permissions, env, model). Adapters validate the platform-specific vocabulary at render time."`
}

func (s *Setting) GetCommon() *Common { return &s.Common }
func (*Setting) Category() Category   { return CategorySetting }

// ===== Workflow =====

// Workflow is a Workflow Definition: a document in hatua's Workflow
// Definition format, kept byte for byte as Source. Hatua rejects unknown
// top-level fields, so the file carries none of Common's keys; Common is
// filled from the document instead. The document's `id` is the canonical
// name and its `name` — a display title in hatua's format — is the
// description. Only those two fields are decoded here; every other field
// is hatua's to read and validate, and Document is the whole file as hatua
// decoded it once it has passed that validation.
type Workflow struct {
	Common   `yaml:"-"`
	ID       string            `yaml:"id"   agtkdoc:"required;The Workflow Definition's identifier and its canonical name. Must equal the path-derived name under workflows/."`
	Title    string            `yaml:"name" agtkdoc:"required;The workflow's display title, required by hatua. Surfaced as the definition's description."`
	Source   []byte            `yaml:"-"`
	Document *hatua.Definition `yaml:"-"`
}

func (w *Workflow) GetCommon() *Common { return &w.Common }
func (*Workflow) Category() Category   { return CategoryWorkflow }

// ===== ReviewNote =====

// ReviewNote is a Review note a Stack carries: rules a Review holds a change
// to, rendered by no adapter. Its front matter is a repo note's, `paths:` and
// `include:` and nothing else, so it carries none of Common's keys and its
// name is its file's stem.
//
// Include is what the file names. Includes, StackURL, StackPath and StackSHA
// are filled at resolution, from the stack that lists the note: the parser
// cannot know which stack that is, and an include means nothing without it.
type ReviewNote struct {
	Common  `yaml:"-"`
	Paths   []string `yaml:"paths,omitempty"   agtkdoc:"Doublestar globs naming the paths the note applies to. A note reaches a review only when the change touches a matching path; omitted, it applies to every review."`
	Include []string `yaml:"include,omitempty" agtkdoc:"Definitions of the stack that lists the note whose bodies are injected beneath it, without their front matter, each as instructions/<name> or rules/<name>. Resolved among the definitions that stack lists itself; the repo's own definitions are never consulted."`
	Body    string   `yaml:"-"`

	// Includes are the resolved Include entries, in the order the note names
	// them.
	Includes []ReviewNoteInclude `yaml:"-"`

	// StackURL is the repository the listing stack was fetched from, empty
	// for a stack in the consumer's own checkout. StackPath is the stack
	// file's path inside that repository or checkout, and StackSHA the commit
	// the repository is pinned at, empty when StackURL is.
	StackURL  string `yaml:"-"`
	StackPath string `yaml:"-"`
	StackSHA  string `yaml:"-"`
}

// ReviewNoteInclude is one definition a review note includes.
type ReviewNoteInclude struct {
	// Ref is the include as the note names it, e.g. "instructions/git".
	Ref string
	// Category and Name identify the included definition.
	Category Category
	Name     string
	// Body is the included definition's body, without its front matter.
	Body string
}

func (n *ReviewNote) GetCommon() *Common { return &n.Common }
func (*ReviewNote) Category() Category   { return CategoryReviewNote }
