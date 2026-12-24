---
name: memory-config-is-entry-manifest-only
kind: gotcha
description: "A stack (via extends: or stacks:) that sets top-level memory: or platforms: fails to parse with ErrRepoOnlyField; only the entry manifest may set them."
anchors:
  - path: source/toolkit/internal/stack/parser.go
    blob: b149c88e71d1
  - path: source/toolkit/internal/stack/entrymanifest.go
    blob: 43da08caa362
  - path: source/toolkit/internal/stack/tests/parser_test.go
    blob: 1952b5680ab7
confidence: verified
---

`stack.ParseBytes` calls `detectRepoOnlyFields` (`source/toolkit/internal/stack/parser.go:45`)
before decoding. It walks `repoOnlyTopLevelKeys = {"platforms", "memory"}` (`parser.go:541`) and
returns `ErrRepoOnlyField` (`parser.go:531-539`) the moment either appears at column zero,
naming the field and pointing at the entry manifest. It is a hard error, not a warning or a
silent drop; pinned by `TestParseBytes_PlatformsField_Rejected` and
`TestParseBytes_MemoryField_Rejected` (`stack/tests/parser_test.go:102`, `:116`).

The entry manifest is its own type: `ParseEntryManifestBytes` (`stack/entrymanifest.go`) runs only
the legacy check and decodes `Memory` and `Platforms` into `EntryManifest`.

`MemoryRootFromBytes` (`parser.go:601`) reads `memory.root` from raw bytes without that check,
but it serves the entry manifest, not a stack. `agtk memory stats --json` (`root`) is the safe way to
locate the store.

The key match is a line-anchored regex (`topLevelKeyRE`, `parser.go:547`), so a column-zero
`memory:` inside a block scalar would also trip it. See
[[stack-schema-is-strict-and-legacy-keys-are-intercepted]].
