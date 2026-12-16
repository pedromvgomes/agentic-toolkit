# A Collector daemon complements the hooks, and the account comes from the transcript's root

Superseded by `docs/adr/0058-usage-is-collected-from-claude-codes-opentelemetry-export-through-a-local-collector.md`.

A hook fires only while a session runs tools or ends cleanly, and a reclaimed cloud container or a
killed terminal ends neither way. A usage figure the collector cannot rely on to arrive makes the
whole feature untrustworthy, so collection does not rest on hooks alone. A long-lived Collector
daemon runs a Flush on an interval over the Transcripts under its configured roots. The hooks
remain, because they flush at the moments that matter most to a short session, and the daemon
remains, because it flushes when no hook fired.

## Decision

**Hooks and the daemon both flush, and overlap is harmless.** The Ledger skips ids it has handed
off, the Store's lock serialises two flushes, and Ingest upserts on `(session_id, message_id)`.
Nothing coordinates a hook with the daemon beyond that.

**The daemon polls.** It stats Transcripts under each root at an interval (default 30 seconds)
and flushes those whose size or modification time changed. There is no filesystem watcher: a
watcher adds a dependency, meets inotify limits on a large tree and does not fire reliably on
every container filesystem, and every event would still need a debounce.

**One daemon runs per machine or container.** It is built on the `go.vipengele.org/daemon`
library: its supervisor runs the polling loop and its instance lock keeps a second copy from
running. A developer machine installs it as a launchd agent or a systemd user unit through the
library's service commands. The library's service manager refuses a container, so a cloud
container's `SessionStart` hook runs `daemon run` in the background, only when
`CLAUDE_CODE_REMOTE` is set, and the instance lock turns a repeated start into a no-op. The unit
carries no secret: the daemon re-reads the ingest token (ADR 0042) on every pass. The daemon has no
listener; its status is the instance lock's holder record and a last-pass stamp.

**A process's environment account applies to that process's own harness root only; every other
root, and the own root when the environment has none, takes its account from the Account map.** A hook, or a daemon started from a hook, inherits
one session's `CLAUDE_CODE_*` variables, and that session's account is true of the Transcripts under
the session's own root (`CLAUDE_CONFIG_DIR`, else `~/.claude`) and of nothing else. Any other
Transcript is attributed from `usage.accounts` in the user config, keyed by root folder. A root the
map does not name leaves the account null. When the config cannot be read, a flusher stages only
the own root, and only when the environment supplies the account, rather than staging a null
account the Ledger would keep.

**The first flush of a row fixes its account.** The Ledger records a row when it is handed to the
Outbox and every later flush skips it, so a later flush never corrects the account a row was
staged with. An account is therefore resolved before a row is staged, never repaired afterwards,
and the Account map has to exist before any flusher that is not a session's own hook does.

## Considered options

**Hooks only.** Rejected. A missed Stop or SessionEnd, a reclaimed container or a killed terminal
loses data in the cloud and delays it on a machine, and the periodic hook can fire only while a
tool runs.

**A daemon that ignores the process environment and always reads the map.** Rejected. A cloud
container has no config file and no way to know its account, so every cloud row would carry a null
account.

**A filesystem watcher.** Rejected for the reasons above.

**Run `push --all` from a launchd or systemd timer.** Rejected. A cloud container has no service
manager, so cloud would still need a loop and there would be two mechanisms to keep correct.

## Consequences

- A row's account is fixed by whichever flusher stages it first. A wrongly configured map stamps a
  wrong account on rows until the Ledger entry is removed by hand.
- A flusher running outside a session on a root the map does not name stages rows with a null
  account. `agtk usage status` reports each root with no account so this is visible.
- The whole `agtk` binary is unix-only from the first command that imports `usagestate`, not only
  the daemon.
- The Collector's credential stays the ingest token alone (ADR 0042); the daemon holds no additional
  secret and never writes the token into a service unit.
