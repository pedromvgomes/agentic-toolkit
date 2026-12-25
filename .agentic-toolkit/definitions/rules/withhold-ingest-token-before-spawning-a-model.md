---
description: A command that spawns a model CLI withholds the ingest token and other credentials before the first spawn, scopes read grants to a directory and applies usagetoken.DenyTools where the provider can.
---

# Withhold the ingest token before spawning a model run

A spawned model CLI inherits the process environment, so `AGTK_USAGE_TOKEN` would be readable by
the model. `Withhold` unsets the variable; `DenyTools` denies file tools the usage state
directory, which holds the 0600 token file.

## Applies to

Every command that hands work to a model (`internal/curator`, `internal/reviewrun`) and any future
one. Such a command never pushes usage itself.

The same commands scope every read grant to a directory, never a bare `Read`, `Grep` or `Glob`, which
grants every file the user can read, and call `provider.WithholdCredentials` beside `Withhold`, which
unsets the GitHub tokens, the signing key and the relay's name for good. They build the provider with
`provider.New`, whose codex runs give the commands they start only basic variables, so a credential
nobody listed stays out of reach. A Claude review is granted no shell command. A curation run is
granted `agtk memory` commands and, when it writes, `rm` inside the store's notes and candidates; the
CLI also runs read-only commands inside the working directory unasked, and refuses a command that
names a variable.

## Known limits

A curation run works in the repository's own directory, so it can read the files git ignores there.

A provider whose dialect cannot deny individual tools, such as codex, gets no `DenyTools` list. It
is confined only by its sandbox mode, which blocks writes and allows reads anywhere, so the token
file is readable to such a run. Reading it takes a model run steered by the text it reviews, and
the Ingest token is write-only and revocable. Do not add a deny list to a provider that cannot apply
one: the driver refuses it and the run never starts.

Such a run also has no scoped read grant: `provider.ReadOnly` confines it by sandbox mode alone, so
every other file the user can read is open to it. This is an
[accepted risk](https://github.com/pedromvgomes/agentic-toolkit/issues/500).

On Linux, codex's `use_legacy_landlock` option also gives its commands the process namespace `agtk`
is in, so the environment `agtk` started with, withheld variables included, is readable through
`/proc`. The default sandbox keeps it out of reach.

## Example

Good: `reviewrun` calls `usagetoken.Withhold()` before invoking the driver and passes
`usagetoken.DenyTools()` into the run's deny list.

Bad: spawning a model CLI with the ingest token still in the environment.
