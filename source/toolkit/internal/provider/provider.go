// Package provider resolves a configured provider name to an agentic-driver
// provider, and answers what that provider can be told about a scripted run.
//
// It exists so the names `memory.agent` accepts and the names a reviewer's
// `provider:` accepts are one list. Two copies of the switch drift, and the
// drift is silent in both directions: a name one subsystem knows and the other
// does not reads as a typo in the manifest rather than as a gap in the
// toolkit, and a driver upgrade that changes a constructor is applied to
// whichever copy the change happened to be looking at.
//
// What it deliberately does not own is policy. How tightly a run must be
// bounded is a fact about that run — a reviewer only ever reads, while a
// curation run that writes notes cannot be expressed by a sandbox at all — so
// the primitives here answer what a provider can express and each caller
// decides what it needs.
//
// Resolving a name constructs nothing and touches no PATH. Building a driver
// is the caller's job, and only a caller that is about to spend money does it.
package provider

import (
	"errors"
	"fmt"
	"os"
	"strings"

	agentic "go.pedromvgomes.dev/agentic-driver"
	"go.pedromvgomes.dev/agentic-driver/claudecode"
	"go.pedromvgomes.dev/agentic-driver/codex"
)

// Names are the provider names agtk accepts, in the order help lists them.
var Names = []string{"claudecode", "codex"}

// ErrUnnamed means no provider was configured. There is deliberately no
// default: every operation that resolves a provider is one that spends money
// and reaches outside the machine, so an unconfigured caller gets a refusal
// rather than a guess about which CLI it meant.
var ErrUnnamed = errors.New("no provider configured")

// Session is the session a run is given. The zero value is no session.
//
// Claude Code refuses an id that is already in use, so a provider built with a
// session serves one run.
type Session struct {
	// ID is the child's session id, a UUID, or "" for no session.
	ID string
	// Registered says the collector has the session, which is what turns the
	// run's telemetry on.
	Registered bool
	// CollectorPort is the loopback port the telemetry of a registered session
	// is exported to.
	CollectorPort int
}

// New resolves a name to a provider.
//
// A claudecode run is given session. A codex run is the same with or without
// one.
//
// Both are taken from PATH rather than vendored: agtk runs on a developer's
// machine against the CLI they are already authenticated with, not against a
// build this repo would have to pin.
//
// A name the driver has no provider for is a gap to fill in the driver, where
// the dialect knowledge is tested, rather than an escape hatch here.
func New(name string, session Session) (agentic.Provider, error) {
	switch name {
	case "":
		return nil, ErrUnnamed
	case "claudecode":
		p, err := claudecode.NewOnPath()
		if err != nil || session.ID == "" {
			return p, err
		}
		return claudeProvider{p, session}, nil
	case "codex":
		p, err := codex.NewOnPath()
		return codexProvider{p}, err
	default:
		return nil, fmt.Errorf("%q is not a provider; use one of %s", name, strings.Join(Names, ", "))
	}
}

// codexCommandArgs limit what the commands of a codex run find in their
// environment to the basics, such as PATH and HOME. A codex run starts commands
// at the word of text somebody else wrote, and codex hands them its whole
// environment unless told otherwise. Naming what to hold back instead would miss
// the next credential.
//
// The first setting is undone without the other two: a shell snapshot restores
// the full environment, and a login shell reads what a profile exports.
var codexCommandArgs = []string{
	"-c", `shell_environment_policy.inherit="core"`,
	"-c", "features.shell_snapshot=false",
	"-c", "allow_login_shell=false",
}

// codexProvider embeds the concrete provider, not the interface: the driver
// finds what a provider can do by type assertion, and an embedded interface
// would hide it.
type codexProvider struct{ *codex.PathProvider }

func (p codexProvider) StreamCommand(req agentic.Request) (agentic.Invocation, error) {
	inv, err := p.PathProvider.StreamCommand(req)
	inv.Args = append(inv.Args, codexCommandArgs...)
	return inv, err
}

// claudeProvider embeds the concrete provider for the reason codexProvider
// does.
type claudeProvider struct {
	*claudecode.PathProvider
	session Session
}

// StreamCommand names the session in the flag and variables of one run. The
// driver adds them to the environment it gives the child, where they override
// an inherited value, and leaves this process's environment as it is.
func (p claudeProvider) StreamCommand(req agentic.Request) (agentic.Invocation, error) {
	inv, err := p.PathProvider.StreamCommand(req)
	if err != nil {
		return inv, err
	}
	inv.Args = append(inv.Args, "--session-id", p.session.ID)
	inv.Env["AGTK_SESSION_ID"] = p.session.ID
	if p.session.Registered {
		inv.Env["CLAUDE_CODE_ENABLE_TELEMETRY"] = "1"
		inv.Env["OTEL_LOGS_EXPORTER"] = "otlp"
		inv.Env["OTEL_METRICS_EXPORTER"] = "none"
		inv.Env["OTEL_EXPORTER_OTLP_PROTOCOL"] = "http/json"
		inv.Env["OTEL_EXPORTER_OTLP_ENDPOINT"] = fmt.Sprintf("http://127.0.0.1:%d", p.session.CollectorPort)
		// The logs variables win over the generic ones, so an inherited pair
		// would send the run's events elsewhere. An endpoint named for one
		// signal is used as given, path included.
		inv.Env["OTEL_EXPORTER_OTLP_LOGS_PROTOCOL"] = "http/json"
		inv.Env["OTEL_EXPORTER_OTLP_LOGS_ENDPOINT"] = fmt.Sprintf("http://127.0.0.1:%d/v1/logs", p.session.CollectorPort)
		inv.Env["OTEL_LOGS_EXPORT_INTERVAL"] = "1000"
		// Inherited headers can hold the token of the user's own backend, which
		// the collector has no use for. An empty value sends none.
		inv.Env["OTEL_EXPORTER_OTLP_HEADERS"] = ""
		inv.Env["OTEL_EXPORTER_OTLP_LOGS_HEADERS"] = ""
		// The user's traces backend falls back to the generic variables set
		// above, so the inherited values are named for traces alone. Without a
		// traces endpoint the traces go to the collector, which gets no header.
		if os.Getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT") != "" {
			for _, name := range []string{"HEADERS", "PROTOCOL"} {
				traces, generic := "OTEL_EXPORTER_OTLP_TRACES_"+name, os.Getenv("OTEL_EXPORTER_OTLP_"+name)
				if os.Getenv(traces) == "" && generic != "" {
					inv.Env[traces] = generic
				}
			}
		}
	}
	return inv, nil
}

// Bound is how one run is confined, in the vocabulary its provider has. The
// two fields are alternatives rather than layers: a provider that takes a
// per-tool allowlist is bounded by the list, and one that does not is bounded
// by a sandbox mode.
type Bound struct {
	// Mode is a sandbox mode, or "" for the CLI's own default.
	Mode string
	// AllowedTools is a per-tool grant, or nil when the provider has no
	// vocabulary for one.
	AllowedTools []string
}

// SandboxReadOnly is the mode a provider without a per-tool allowlist is
// confined with.
//
// The spelling is one CLI's vocabulary, which is exactly what this package
// should not know. It is asked for rather than assumed — AcceptsSandbox puts
// it through the provider's own PermissionArgs — so a provider that spells
// confinement differently produces an error naming what it does accept rather
// than a run that was never bounded.
const SandboxReadOnly = "read-only"

// GrantsTools reports whether p can be told, tool by tool, what a run may do.
//
// It discovers the vocabulary by asking, never by switching on the provider's
// ID: a provider with no such vocabulary refuses the request with
// ErrInvalidRequest, which is the signal to fall back to a sandbox mode. Any
// other error is a failure to answer and is returned as one.
func GrantsTools(p agentic.Provider, mode string, tools []string) (bool, error) {
	perm, ok := p.(agentic.Permitter)
	if !ok {
		return false, fmt.Errorf("%s cannot be told what a scripted run may do", p.Descriptor().ID)
	}
	if _, err := perm.PermissionArgs(mode, tools); err == nil {
		return true, nil
	} else if !errors.Is(err, agentic.ErrInvalidRequest) {
		return false, err
	}
	return false, nil
}

// AcceptsSandbox reports whether p accepts mode as a sandbox, by asking it.
func AcceptsSandbox(p agentic.Provider, mode string) error {
	perm, ok := p.(agentic.Permitter)
	if !ok {
		return fmt.Errorf("%s cannot be told what a scripted run may do", p.Descriptor().ID)
	}
	if _, err := perm.PermissionArgs(mode, nil); err != nil {
		return fmt.Errorf("%s does not accept the %q sandbox mode: %w", p.Descriptor().ID, mode, err)
	}
	return nil
}

// ReadOnly returns how to confine a run that only reads.
//
// The narrower grant — the per-tool allowlist — is preferred, and a provider
// without one is bounded by a read-only sandbox. That sandbox blocks writes and
// nothing else: a path scope in tools is lost there, and the run can read every
// file the user can.
//
// A run that writes cannot use this: see the curator, which refuses a sandbox
// fallback outright because the widest sandbox that would let it write covers
// the whole workspace.
func ReadOnly(p agentic.Provider, tools []string) (Bound, error) {
	granted, err := GrantsTools(p, "", tools)
	if err != nil {
		return Bound{}, err
	}
	if granted {
		return Bound{AllowedTools: tools}, nil
	}
	if err := AcceptsSandbox(p, SandboxReadOnly); err != nil {
		return Bound{}, fmt.Errorf("%s has no per-tool allowlist and %w", p.Descriptor().ID, err)
	}
	return Bound{Mode: SandboxReadOnly}, nil
}
