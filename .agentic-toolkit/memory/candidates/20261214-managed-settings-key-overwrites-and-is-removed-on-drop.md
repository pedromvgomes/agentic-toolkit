---
about: "A settings definition makes its key managed, so render overwrites a hand-written value and deletes the key once no definition lists it"
saw:
  - source/toolkit/internal/adapters/claude/settings.go
  - source/toolkit/internal/cli/tests/lean_stack_render_test.go
  - .agentic-toolkit/catalog/settings/output-style-concise.yaml
---

`renderSettings` in `source/toolkit/internal/adapters/claude/settings.go` reads the existing
`.claude/settings.json`, deletes every key named in `_meta.agtk.managed`, writes the keys the
current definitions own, and rewrites the marker. A key outside both lists is preserved. Two
consequences follow for a key such as `outputStyle` in
`.agentic-toolkit/catalog/settings/output-style-concise.yaml`:

- A value a consumer typed into `settings.json` is overwritten on every render once a
  definition owns the key. Nothing warns.
- Once the key is in the marker, a later render without the definition removes it, and the
  consumer's original value does not come back.

`.claude/settings.local.json` is never read or written by any adapter, so it is the place a
consumer keeps their own value. `source/toolkit/internal/cli/tests/lean_stack_render_test.go`
pins the overwrite, the removal and the untouched local file.
