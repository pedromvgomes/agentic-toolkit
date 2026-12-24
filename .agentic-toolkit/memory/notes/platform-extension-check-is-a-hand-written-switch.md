---
name: platform-extension-check-is-a-hand-written-switch
kind: invariant
description: Every extension pointer field in definitions/types.go must have a line in presentExtensions; omitting one silently disables the platform check for it.
anchors:
  - path: source/toolkit/internal/definitions/parser.go
    blob: dbbbb95c2c8e
  - path: source/toolkit/internal/definitions/types.go
    blob: b9ae47818350
confidence: verified
---

`validateExtensionsAgainstPlatforms` (`source/toolkit/internal/definitions/parser.go:546`) enforces that a
populated `extensions.<platform>` block names a platform the definition's `platforms:` list
allows. It gets the set of populated blocks from `presentExtensions` (`parser.go:564`), a type
switch that names each pointer field by hand.

The invariant: **every `*<Platform><Category>Ext` pointer field declared on an extensions
struct in `source/toolkit/internal/definitions/types.go` must have a line in `presentExtensions`.** As of
this reading all do — Skill/Claude (`types.go:159`), Rule/Cursor (`:182`),
Agent/{Claude,Cursor,OpenCode,Codex} (`:233-236`), Command/{OpenCode,Copilot} (`:289-290`),
Hook/{Claude,Cursor,Codex} (`:335-337`), MCPServer/{Claude,OpenCode,Codex} (`:414-416`).

What breaks: adding, say, a Copilot block to `AgentExtensions` and forgetting the
`presentExtensions` line compiles, decodes, and validates clean. There is no compile error
(the map is built from literals, not from the struct) and no default case. The block is simply never
checked, so `platforms: [claude]` plus a populated `extensions.copilot` parses successfully and the
adapter downstream is handed an extension for a platform the definition says it does not target.

Second half of the gate: the check runs **only** when `platforms:` is non-empty
(`parser.go:535`). That is deliberate, since `platforms:` is a narrowing allowlist, but it means the
omission above is invisible on the definitions that leave `platforms:` unset.

The comment at `parser.go:561-563` says the switch avoids reflection to keep the struct shape "the
only source of truth" — in practice the switch *is* a second source of truth.
