---
name: empty-ref-resolves-only-against-a-unique-pin
kind: gotcha
description: A ref-less entry resolves from the lockfile by its url's only row, else by the row marked default; several rows with none marked is ErrSeveralRefs, so relock.
anchors:
  - path: source/toolkit/internal/lockfile/lookup.go
    blob: b1c4745e9615
  - path: source/toolkit/internal/sourcestore/provider.go
    blob: fda208ad567c
  - path: source/toolkit/internal/sourcestore/tests/frozen_provider_test.go
    blob: edfd8dd2afbb
  - path: source/toolkit/internal/resolver/sources.go
    blob: 8b25efdbc25e
confidence: verified
---

`Lockfile.Lookup` (`source/toolkit/internal/lockfile/lookup.go:17-42`) answers every frozen lookup, and `bump` uses it
too. The exact `(url, ref)` row wins, and a non-empty ref that misses is `ErrNotPinned`. An *empty* ref takes the url's
only row (`:33-35`), else the row marked `Default` (`:36-40`), else fails with `ErrSeveralRefs`, whose message says to
run `agtk lock` (`:8-10`).

`Default` is set on the row a ref-less reference resolved to (`source/toolkit/internal/resolver/sources.go:35-42`) and is
written only when a url has more than one row (`lockfile/types.go:59`). So a lockfile with two refs of one repository
and no `default:` row, such as one written before the field existed, fails every ref-less entry for that url until
relocked.

`FrozenProvider.Provide` passes Lookup's error through (`source/toolkit/internal/sourcestore/provider.go:115-119`);
`ErrPinNotFound` is `lockfile.ErrNotPinned`. The empty ref is needed at all because the lockfile records the resolved
branch name, taken from the ls-remote symref (`sourcestore/git.go`, `gitResolveRef`). The unique-row case is covered by
`TestFrozenProvider_EmptyConfigRef_FallsBackToUniquePinForURL`
(`source/toolkit/internal/sourcestore/tests/frozen_provider_test.go:36`).

`ErrPinNotFound` can also mislead for a second reason: see [[source-urls-are-matched-byte-for-byte]].
