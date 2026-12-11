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

A provider whose dialect cannot deny individual tools, such as codex, gets no `DenyTools` list. It
is confined only by its sandbox mode, which blocks writes and allows reads anywhere, so the token
file is readable to such a run. Reading it takes a model run steered by the text it reviews, and
the Ingest token is write-only and revocable. Do not add a deny list to a provider that cannot apply
one: the driver refuses it and the run never starts.

## Example

Good: `reviewrun` calls `usagetoken.Withhold()` before invoking the driver and passes
`usagetoken.DenyTools()` into the run's deny list.

Bad: spawning a model CLI with the ingest token still in the environment.
