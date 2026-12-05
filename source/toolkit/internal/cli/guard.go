package cli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"
	"go.vipengele.org/cli/spec"

	"github.com/pedromvgomes/agentic-toolkit/internal/guard"
)

// errGuardFootersDenied is returned by `guard footers` RunE to flip the
// exit code without a second, generic error line — the deny message on
// stderr, written before this is returned, is the whole report.
var errGuardFootersDenied = errors.New("guard footers: command publishes a banned footer")

// GuardFootersExitCode is the exit code `guard footers` returns when it
// denies a command, distinct from the generic 1 so a Claude Code
// PreToolUse hook can tell "denied" from "the guard itself broke".
const GuardFootersExitCode = 2

const (
	guardSummary        = "Hook-invoked checks that decide whether Claude Code may run a command"
	guardFootersSummary = "Deny a Bash command that would publish an authoring footer"
	guardFootersLong    = "Reads a Claude Code PreToolUse hook payload from stdin and denies a\n" +
		"git commit/tag or gh pr/issue/release/api call whose published text\n" +
		"carries a Co-Authored-By, Claude-Session, claude.ai/code/session, or\n" +
		"\"Generated with\" footer. Everything else is allowed."
)

// newGuardSpec is the guard group. It runs nothing itself.
func newGuardSpec() *spec.Command {
	return &spec.Command{
		Name:     "guard",
		Summary:  guardSummary,
		Commands: []*spec.Command{newGuardFootersSpec()},
	}
}

// newGuardFootersSpec is `guard footers` as a Claude Code hook runs it. The
// hook protocol reads exit 2 as "block this tool call", so every way the
// command can fail blocks: it carries spec.ExitsTwo and wraps everything its
// run returns in code 2, a usage error exits 2 on every command, and it skips
// the configuration and the update check, so a broken user configuration can
// not stop the guard and no tool call waits on the network.
func newGuardFootersSpec() *spec.Command {
	return &spec.Command{
		Name:        "footers",
		Summary:     guardFootersSummary,
		Description: guardFootersLong,
		Annotations: map[string]string{
			spec.ExitsTwo:        "",
			spec.SkipConfig:      "",
			spec.SkipUpdateCheck: "",
		},
		Run: func(_ context.Context, inv *spec.Invocation) error {
			err := runGuardFooters(invocationEnv(inv))
			if errors.Is(err, errGuardFootersDenied) {
				err = spec.Reported(err)
			}
			return spec.Coded(GuardFootersExitCode, err)
		},
	}
}

func newGuardCmd(env *Env) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "guard",
		Short: guardSummary,
	}
	cmd.AddCommand(newGuardFootersCmd(env))
	return cmd
}

func newGuardFootersCmd(env *Env) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "footers",
		Short: guardFootersSummary,
		Long:  guardFootersLong,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runGuardFooters(env)
		},
	}
	return cmd
}

func runGuardFooters(env *Env) error {
	payload, err := io.ReadAll(env.Stdin)
	if err != nil {
		return fmt.Errorf("read hook payload: %w", err)
	}
	decision := guard.DecideFooters(payload)
	if !decision.Deny {
		return nil
	}
	fmt.Fprintf(env.Stderr, "blocked: command publishes %s — remove it and retry\n", decision.Pattern)
	return errGuardFootersDenied
}
