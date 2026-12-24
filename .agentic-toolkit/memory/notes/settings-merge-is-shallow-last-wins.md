---
name: settings-merge-is-shallow-last-wins
kind: gotcha
description: Setting definitions merge shallow last-wins per top-level key, silently, and overwrite a consumer's hand-written settings.json value; only `permissions` is unioned, so narrowing must be spelled deny.
anchors:
  - path: source/toolkit/internal/adapters/claude/settings.go
    blob: c5a0bf32cef5
  - path: source/toolkit/internal/resolver/resolver.go
    blob: d9e6b778a2cb
  - path: source/toolkit/internal/cli/tests/lean_stack_render_test.go
    blob: b97627251507
confidence: verified
---

`collectSettingFragments` (`source/toolkit/internal/adapters/claude/settings.go:431`) merges every
`setting` definition's `Value` into one map. For every top-level key except `permissions` it is
a plain whole-value overwrite (`out[k] = v`, `:475`), not a deep merge: two definitions writing
`model:` resolve by the sort at `:458-463` (`plan.StackOrder` index first, then definition name
alphabetically), so within one stack the later *name* wins, not the more specific one.

`permissions` is the exception. `:467-473` calls `composePermissions` (`:498`), which unions
`allow`, `deny` and `ask` (`permissionListKeys`, `:547`) member by member, deduplicated on the
exact rule string and ordered by the same sort, so a render stays reproducible. Any other
member of `permissions` is still last-wins (`:516-518`). A non-list member, or a non-mapping
`permissions`, is an error naming the definition (`permissionList`, `:558`), which propagates out
of `renderSettings` (`:61-64`) rather than dropping grants.

Consequence: because `allow` only grows, a definition cannot take `permissions` back from a
stack it is layered with. The only way to restrict something another stack allowed is to add
it to `deny`, which Claude Code resolves ahead of `allow` (doc comment at `:481-497`). Also,
`addMemoryGrants` (`:299`) appends the store-path `Read`/`Edit` grants only at project scope, for a
consumer that uses the store, and only when some definition already contributed `permissions.allow`.

`hooks` is claimed by the hook renderer first, and a setting contribution to an already-claimed
key is dropped (`:91-96`), the one first-wins case.

**A definition's key is managed in the consumer's file.** `renderSettings` deletes the keys the
previous render recorded in `_meta.agtk.managed` (`:79-84`), then writes the current ones. So a
value a consumer typed for that key (`outputStyle`, say) is overwritten with no warning, and once
the definition is dropped the key is removed and their original value does not come back. Keys
outside both lists are kept. A consumer keeps their own value in `.claude/settings.local.json`,
which a render leaves alone, or in a settings definition of their own. All pinned in
`source/toolkit/internal/cli/tests/lean_stack_render_test.go:69-138`.

The merge between definitions is silent too: the (category, name) override path emits a
`DiagOverride` (`source/toolkit/internal/resolver/resolver.go:558-568`), but nothing in settings
collection notices two definitions touching the same key.
