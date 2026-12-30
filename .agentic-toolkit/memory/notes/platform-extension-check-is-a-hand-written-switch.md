---
name: platform-extension-check-is-a-hand-written-switch
kind: invariant
description: Every extension pointer field in definitions/types.go must have a line in presentExtensions; omitting one silently disables the platform check for it.
anchors:
  - path: source/toolkit/internal/definitions/parser.go
    blob: 98cef1b4248b
  - path: source/toolkit/internal/definitions/types.go
    blob: 648f893ea045
confidence: verified
---

`validateExtensionsAgainstPlatforms` (`source/toolkit/internal/definitions/parser.go:547`) enforces that a
populated `extensions.<platform>` block names a platform the definition's `platforms:` list
allows. It gets the set of populated blocks from `presentExtensions` (`parser.go:565`), a type
switch that names each pointer field by hand.

The invariant: **every `*<Platform><Category>Ext` pointer field declared on an extensions
struct in `source/toolkit/internal/definitions/types.go` must have a line in `presentExtensions`.** As of
this reading all do — Skill/Claude (`types.go:159`), Rule/Cursor (`:182`),
Agent/{Claude,Cursor,OpenCode,Codex} (`:233-236`), Command/{OpenCode,Copilot} (`:291-292`),
Hook/{Claude,Cursor,Codex} (`:337-339`), MCPServer/{Claude,OpenCode,Codex} (`:416-418`).

What breaks: adding, say, a Copilot block to `AgentExtensions` and forgetting the
`presentExtensions` line compiles, decodes, and validates clean. There is no compile error
(the map is built from literals, not from the struct) and no default case. The block is simply never
checked, so `platforms: [claude]` plus a populated `extensions.copilot` parses successfully and the
adapter downstream is handed an extension for a platform the definition says it does not target.

Second half of the gate: the check runs **only** when `platforms:` is non-empty
(`parser.go:536`). That is deliberate, since `platforms:` is a narrowing allowlist, but it means the
omission above is invisible on the definitions that leave `platforms:` unset.

The comment at `parser.go:562-564` says the switch avoids reflection to keep the struct shape "the
only source of truth" — in practice the switch *is* a second source of truth.
