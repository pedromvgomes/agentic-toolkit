---
name: empty-ref-resolves-only-against-a-unique-pin
kind: gotcha
description: An entry with no ref resolves from the lockfile only when its URL is pinned exactly once; a second pin of the same repo makes it read as "not pinned".
anchors:
  - path: source/toolkit/internal/sourcestore/provider.go
    blob: 151b73423075
  - path: source/toolkit/internal/sourcestore/tests/frozen_provider_test.go
    blob: d590f8c51f87
confidence: verified
---

`FrozenProvider.lookup` (`source/toolkit/internal/sourcestore/provider.go:140-154`) tries the exact
`(URL, Ref)` key first. A non-empty ref that misses stops there. An *empty* ref falls back to
`p.byURL[s.URL]` and accepts the pin **only if there is exactly one** (`:149-151`);
two or more returns `false`, and `Provide` reports `ErrPinNotFound` (`:123-126`) —
the same error as a URL that was never locked at all.

The fallback exists because a user writes no ref while the lockfile records the *resolved*
branch name (filled in from the ls-remote symref,
`source/toolkit/internal/sourcestore/git.go:74-75`), so the literal key never matches. Covered by
`TestFrozenProvider_EmptyConfigRef_FallsBackToUniquePinForURL`
(`source/toolkit/internal/sourcestore/tests/frozen_provider_test.go`).

What breaks: the same repo pinned at two refs is easy to arrive at without meaning to — one
`extends:` writes `@v1`, another entry leaves the ref off and locks `main`. Distinct refs of one URL
are distinct lockfile entries (`source/toolkit/internal/resolver/sources.go:9-10`), so `agtk lock`
writes both rows happily. From then on *every* ref-less entry for that URL is unresolvable under the
frozen provider, and the error says the source is not pinned while the user is looking at two
lockfile rows for exactly that URL. The refusal is deliberate ("Multiple pins would be ambiguous —
refuse rather than guess", `provider.go:147-148`); the message is what misleads.
The fix in a manifest is to write the ref explicitly, not to relock.

`ErrPinNotFound` is misleading for a second, unrelated reason too — see
[[source-urls-are-matched-byte-for-byte]].
