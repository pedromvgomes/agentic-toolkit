---
name: stack-schema-is-strict-and-legacy-keys-are-intercepted
kind: gotcha
description: A stack field or category key must exist in the running binary before any manifest may use it, so a binary release has to precede a shared stack that adopts it; four names are stolen by the v1 migration check.
anchors:
  - path: source/toolkit/internal/stack/parser.go
    blob: 7b59439093e9
  - path: source/toolkit/internal/stack/types.go
    blob: e0bb2366db63
  - path: source/toolkit/internal/stack/entrymanifest.go
    blob: 7d07c11d4b26
  - path: source/toolkit/internal/stack/tests/parser_test.go
    blob: 8e1d49d3f2e8
confidence: verified
---

Manifests decode with `yaml.Strict()` (`source/toolkit/internal/stack/parser.go:50`), so an unknown
top-level key is a hard parse error, not an ignored field. A consumer therefore cannot
write a new setting before `stack.Stack` has the field — which is why adding `memory:`
was a schema change rather than a read.

**The same refusal orders a release.** A category list the running binary lacks (a `workflows:`
list on a binary that predates the category) fails as `unknown_field`, not as a skipped
category; `TestParseBytes_UnknownCategoryKeyIsAnUnknownField`
(`source/toolkit/internal/stack/tests/parser_test.go:377`) pins it. The entry manifest decodes
strictly too (`source/toolkit/internal/stack/entrymanifest.go:95`). So a shared stack that
adopts a new category breaks every consumer still on an older agtk: the binary release carrying
the category has to ship before any shared stack lists it.

The trap is the pre-decode check: `detectLegacyConfig` (`source/toolkit/internal/stack/parser.go:386`)
runs first and rejects `source`, `presets`, `externals` and `definitions` (the list is at
`:396`) with "is a v1 schema field" (`:390`). Those four names are unavailable for new
fields no matter what the struct says — a future top-level `definitions:` key would fail with
a migration hint that has nothing to do with the actual problem.

The list was once five. `platforms` was removed from `legacyTopLevelKeys` (now at `parser.go:396`,
four names) when it became a v2 field; the guard is a pure regex match on raw bytes
(`topLevelKeyRE`, `parser.go:420`) with no link to the struct. Since then `platforms:` and
`memory:` moved to the entry manifest and are rejected in a stack by a separate pre-decode check,
`detectRepoOnlyFields` (`parser.go:404`; see [[memory-config-is-entry-manifest-only]]). A
`platforms:` key in a stack is therefore an `ErrRepoOnlyField` error, not a legacy-migration one.
The earlier `platforms_test.go` pin no longer exists; nothing pins the four remaining legacy names.

Struct tags are load-bearing beyond decoding: `agtkdoc` feeds the generated schema docs.
See [[generated-schema-docs-have-no-ci-guard]].
