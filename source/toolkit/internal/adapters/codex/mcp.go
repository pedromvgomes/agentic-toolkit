package codex

import (
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/pedromvgomes/agentic-toolkit/internal/definitions"
)

// Codex expands no variable in an MCP server's table. A value reaches the
// server or the endpoint as written, and the only way to read the
// environment is a key that names the variable.
var (
	variableReference = regexp.MustCompile(`\$\{[A-Za-z_][A-Za-z0-9_]*(:-[^}]*)?\}`)
	wholeVariable     = regexp.MustCompile(`^\$\{([A-Za-z_][A-Za-z0-9_]*)\}$`)
	bearerVariable    = regexp.MustCompile(`^Bearer \$\{([A-Za-z_][A-Za-z0-9_]*)\}$`)
)

// unexpanded says why a server is left out when field holds a reference
// with no key to carry it.
func unexpanded(field string) string {
	return field + " holds a variable reference Codex does not expand"
}

// stdioEntry builds the table of a stdio server, or returns the reason it
// cannot be written. An env entry passing a variable through under its own
// name becomes one of env_vars, the names Codex copies from its own
// environment into the server's. A name the extension lists there replaces
// the env entry of that name, whatever it holds.
func stdioEntry(m *definitions.MCPServer, ext definitions.CodexMCPExt) (map[string]any, string) {
	// A Codex args override replaces the canonical argv rather than
	// extending it: the difference it exists for is one flag's value,
	// and appending would leave both values on the command line.
	args := m.Args
	if len(ext.Args) > 0 {
		args = ext.Args
	}
	if variableReference.MatchString(m.Command) {
		return nil, unexpanded("command")
	}
	if slices.ContainsFunc(args, variableReference.MatchString) {
		return nil, unexpanded("args")
	}
	env := map[string]string{}
	passed := slices.Clone(ext.EnvVars)
	for _, name := range slices.Sorted(maps.Keys(m.Env)) {
		switch value := m.Env[name]; {
		case slices.Contains(ext.EnvVars, name):
		case value == "${"+name+"}":
			passed = append(passed, name)
		case variableReference.MatchString(value):
			return nil, unexpanded("env." + name)
		default:
			env[name] = value
		}
	}
	entry := map[string]any{"command": m.Command}
	if len(args) > 0 {
		entry["args"] = args
	}
	if len(env) > 0 {
		entry["env"] = env
	}
	if len(passed) > 0 {
		slices.Sort(passed)
		entry["env_vars"] = slices.Compact(passed)
	}
	return entry, ""
}

// httpEntry builds the table of a streamable-http server, or returns the
// reason it cannot be written. A header that is exactly a variable, or a
// bearer token taken from one in Authorization, names the variable for
// Codex to read. The extension's bearer_token_env_var replaces an
// Authorization header, whatever it holds.
func httpEntry(m *definitions.MCPServer, ext definitions.CodexMCPExt) (map[string]any, string) {
	url := m.URL
	if ext.URL != "" {
		url = ext.URL
	}
	if variableReference.MatchString(url) {
		return nil, unexpanded("url")
	}
	entry := map[string]any{"url": url}
	static, fromEnv := map[string]string{}, map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(m.Headers)) {
		value := m.Headers[name]
		bearer := bearerVariable.FindStringSubmatch(value)
		whole := wholeVariable.FindStringSubmatch(value)
		switch {
		case ext.BearerTokenEnvVar != "" && strings.EqualFold(name, "Authorization"):
		case bearer != nil && strings.EqualFold(name, "Authorization"):
			entry["bearer_token_env_var"] = bearer[1]
		case whole != nil:
			fromEnv[name] = whole[1]
		case variableReference.MatchString(value):
			return nil, unexpanded("headers." + name)
		default:
			static[name] = value
		}
	}
	if len(static) > 0 {
		entry["http_headers"] = static
	}
	if len(fromEnv) > 0 {
		entry["env_http_headers"] = fromEnv
	}
	// Codex rejects the whole file for this key on a stdio server.
	if ext.BearerTokenEnvVar != "" {
		entry["bearer_token_env_var"] = ext.BearerTokenEnvVar
	}
	return entry, ""
}
