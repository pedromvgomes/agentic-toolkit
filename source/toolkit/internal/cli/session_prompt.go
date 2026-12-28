package cli

import (
	"context"
	"encoding/json"
	"io"
	"regexp"
	"time"

	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/sessionreg"
)

const (
	sessionPromptSummary = "Report a submitted prompt's ids to the collector"
	sessionPromptLong    = "Run it as Claude Code's UserPromptSubmit hook, whose JSON it reads on stdin.\n" +
		"The session_id and prompt_id of every prompt are sent to the collector on\n" +
		"usage.collector_port, waiting at most one second. A prompt that starts with\n" +
		"<task-notification> and names a <tool-use-id> is one Claude Code wrote\n" +
		"because work left in the background finished, and that tool use id is sent\n" +
		"with them. The prompt's text is not sent. Input without both ids sends\n" +
		"nothing, and neither does a terminal on stdin, which is not read.\n" +
		"\n" +
		"It prints nothing, since a hook's output enters the session: a configuration\n" +
		"that does not load, a collector that is not running and a failed send are\n" +
		"all silent.\n" +
		"\n" +
		"Exit codes:\n" +
		"  0  always, whether or not anything was sent\n" +
		"  2  unknown flag or an argument"

	// promptTimeout bounds the report, the probe of the port included: the
	// session's prompt waits for its hook.
	promptTimeout = time.Second
	// maxPromptInput bounds what is read of the hook input. It holds the whole
	// prompt, and a notification carries the finished work's result; input cut
	// short does not parse.
	maxPromptInput = 16 << 20
)

// wakeUp is the start of a task notification that names the tool use behind it.
// Claude Code writes the element right after the task id and leaves it out of
// some, a Monitor event among them. What follows quotes the work's own output,
// which can hold the same tags around any text.
var wakeUp = regexp.MustCompile(`^<task-notification>\s*<task-id>[^<]*</task-id>\s*<tool-use-id>([A-Za-z0-9_-]{1,200})</tool-use-id>`)

// newSessionPromptSpec is `session prompt` as a prompt-submit hook runs it. It
// skips the update check and the configuration for the reasons `session init`
// does.
func newSessionPromptSpec() *spec.Command {
	return &spec.Command{
		Name:        "prompt",
		Summary:     sessionPromptSummary,
		Description: synopsis("agtk session prompt", sessionPromptLong),
		Args:        spec.NoArgs(),
		Annotations: map[string]string{
			spec.SkipConfig:      "",
			spec.SkipUpdateCheck: "",
		},
		Run: runSessionPrompt,
	}
}

// runSessionPrompt never fails and never prints: whatever a hook writes enters
// the session.
func runSessionPrompt(ctx context.Context, inv *spec.Invocation) error {
	if inv.Env.IsTerminal(spec.Stdin) {
		return nil
	}
	body, ok := promptReportOf(inv.Env.Stdin)
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, promptTimeout)
	defer cancel()
	if port, err := collectorPort(ctx, inv); err == nil {
		_ = sessionreg.ReportPrompt(ctx, port, body)
	}
	return nil
}

// promptReportOf reads a UserPromptSubmit hook's input. It reports false unless
// the input parses and holds a session id and a prompt id.
func promptReportOf(stdin io.Reader) (sessionreg.PromptBody, bool) {
	var input struct {
		SessionID string `json:"session_id"`
		PromptID  string `json:"prompt_id"`
		Prompt    string `json:"prompt"`
	}
	data, err := io.ReadAll(io.LimitReader(stdin, maxPromptInput))
	if err != nil || json.Unmarshal(data, &input) != nil {
		return sessionreg.PromptBody{}, false
	}
	body := sessionreg.PromptBody{SessionID: input.SessionID, PromptID: input.PromptID, ToolUseID: wakingToolUse(input.Prompt)}
	return body, body.SessionID != "" && body.PromptID != ""
}

// wakingToolUse is the tool use a task notification names, and empty for any
// other prompt. A notification quoted later in a prompt is the user's text.
func wakingToolUse(prompt string) string {
	if m := wakeUp.FindStringSubmatch(prompt); m != nil {
		return m[1]
	}
	return ""
}
