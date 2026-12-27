---
description: Give every model run agtk launches its own session, from `Monitor.Session`, and a provider built for that run alone.
---

# Give every model run its own session

A run started with the zero `provider.Session` works but is not registered with the collector, so
its usage goes unmeasured and nothing reports it. Claude Code refuses a session id that is already
in use, so a provider built with a session serves one run.

## Applies to

Every launch of a model in `source/toolkit/internal` (`curator`, `reviewrun` and any command that
hands work to a model). The command in `internal/cli` passes `sessionMonitor(ctx, env)` into the
run's options. The zero `Session` is for a provider that launches nothing, such as a capability or
configuration check.

## Example

Good: `provider.New(r.Provider, d.monitor.Session(ctx, r.Provider, req.WorkDir))` inside the call that runs it.

Bad: `provider.New(r.Provider, provider.Session{})` for a provider that runs, or one session kept
for a whole panel.
