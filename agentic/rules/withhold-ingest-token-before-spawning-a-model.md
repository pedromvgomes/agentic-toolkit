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

## Example

Good: `reviewrun` calls `usagetoken.Withhold()` before invoking the driver and passes
`usagetoken.DenyTools()` into the run's deny list.

Bad: spawning a model CLI with the ingest token still in the environment.
