---
name: stack-schema-is-strict-and-legacy-keys-are-intercepted
kind: gotcha
description: A stack field or category key must exist in the running binary before any manifest may use it, so a binary release has to precede a shared stack that adopts it; four names are stolen by the v1 migration check.
anchors:
  - path: source/toolkit/internal/stack/parser.go
    blob: b149c88e71d1
  - path: source/toolkit/internal/stack/types.go
    blob: e64343808ed4
  - path: source/toolkit/internal/stack/entrymanifest.go
    blob: 43da08caa362
  - path: source/toolkit/internal/stack/tests/parser_test.go
    blob: 1952b5680ab7
confidence: verified
---

Manifests decode with `yaml.Strict()` (`source/toolkit/internal/stack/parser.go:50`), so an unknown
top-level key is a hard parse error, not an ignored field.

**The same refusal orders a release.** A category list the running binary lacks (a `workflows:`
list on a binary that predates the category) fails as `unknown_field`, not as a skipped
category; `TestParseBytes_UnknownCategoryKeyIsAnUnknownField`
(`source/toolkit/internal/stack/tests/parser_test.go:377`) pins it. The entry manifest is refused the
same way (`stack/tests/entrymanifest_test.go:135-162`). So a shared stack that adopts a new category
breaks every consumer still on an older agtk: the binary release carrying the category has to ship
before any shared stack lists it.

The trap is the pre-decode check: `detectLegacyConfig` (`source/toolkit/internal/stack/parser.go:513`)
runs first and rejects `source`, `presets`, `externals` and `definitions` (the list is at
`:523`) with "is a v1 schema field". Those four names are unavailable for new fields no matter what
the struct says — a future top-level `definitions:` key would fail with a migration hint that has
nothing to do with the actual problem. The guard is a pure regex match on raw bytes
(`topLevelKeyRE`, `parser.go:547`) with no link to the struct.

`platforms:` and `memory:` in a stack are rejected by a separate pre-decode check,
`detectRepoOnlyFields` (`parser.go:531`; see [[memory-config-is-entry-manifest-only]]).

Struct tags are load-bearing beyond decoding: `agtkdoc` feeds the generated schema docs, and a test
fails until they are regenerated. See [[schemagen-documents-only-hand-named-types]].
