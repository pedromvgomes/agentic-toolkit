---
description: A command that spawns a model CLI calls usagetoken.Withhold before the first spawn and applies usagetoken.DenyTools where the provider can.
---

# Withhold the ingest token before spawning a model run

A spawned model CLI inherits the process environment, so `AGTK_USAGE_TOKEN` would be readable by
the model. `Withhold` unsets the variable; `DenyTools` denies file tools the usage state
directory, which holds the 0600 token file.

## Applies to

Every command that hands work to a model (`internal/curator`, `internal/reviewrun`) and any future
one. Such a command never pushes usage itself.

## Known limit

A provider that cannot deny individual tools, codex today, gets no `DenyTools` list: its read-only
sandbox blocks writes and allows reads anywhere, and the pinned driver cannot restrict a path for
it. The token file therefore stays readable to a codex run. This is accepted because a review or
curation runs against a repository the operator controls. Do not add a deny list to a provider
that cannot apply one: the driver refuses it and the run never starts.

## Example

Good: `reviewrun` calls `usagetoken.Withhold()` before invoking the driver and passes
`usagetoken.DenyTools()` into the run's deny list.

Bad: spawning a model CLI with the ingest token still in the environment.
