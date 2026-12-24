---
name: source-urls-are-matched-byte-for-byte
kind: invariant
description: Nothing canonicalizes a source URL's scheme or .git suffix, so two spellings of one repo are two sources with two cache trees and two lockfile rows.
anchors:
  - path: source/toolkit/internal/sourcestore/*.go
    matches:
      - path: source/toolkit/internal/sourcestore/cache.go
        blob: 0aea077f0c55
      - path: source/toolkit/internal/sourcestore/cacheonly.go
        blob: 07ed38d65280
      - path: source/toolkit/internal/sourcestore/failure_returns_internal_test.go
        blob: eecb2923204a
      - path: source/toolkit/internal/sourcestore/frozenlive.go
        blob: c77e8eaa37a5
      - path: source/toolkit/internal/sourcestore/git.go
        blob: 5f1680e207bc
      - path: source/toolkit/internal/sourcestore/internal_surface_test.go
        blob: ecacd7654661
      - path: source/toolkit/internal/sourcestore/linkguard.go
        blob: 18df324c157e
      - path: source/toolkit/internal/sourcestore/probe.go
        blob: b3e3d410b524
      - path: source/toolkit/internal/sourcestore/provider.go
        blob: 151b73423075
      - path: source/toolkit/internal/sourcestore/transport_test.go
        blob: 3104125a1655
      - path: source/toolkit/internal/sourcestore/url.go
        blob: 31cac94af64f
  - path: source/toolkit/internal/resolver/*.go
    matches:
      - path: source/toolkit/internal/resolver/entryscan.go
        blob: 620242969e22
      - path: source/toolkit/internal/resolver/notes.go
        blob: f0ac2030f07e
      - path: source/toolkit/internal/resolver/provider.go
        blob: c9e7b0058579
      - path: source/toolkit/internal/resolver/requires.go
        blob: 4697fbe8480b
      - path: source/toolkit/internal/resolver/resolver.go
        blob: d9e6b778a2cb
      - path: source/toolkit/internal/resolver/samefs_internal_test.go
        blob: 9c020c5874fe
      - path: source/toolkit/internal/resolver/sources.go
        blob: b0e7108b3096
      - path: source/toolkit/internal/resolver/sources_internal_test.go
        blob: 092191205a03
      - path: source/toolkit/internal/resolver/types.go
        blob: 4c7777061eff
  - path: source/toolkit/internal/lockfile/*.go
    matches:
      - path: source/toolkit/internal/lockfile/errors.go
        blob: ea2104866f81
      - path: source/toolkit/internal/lockfile/parser.go
        blob: 1dcfcc5250b6
      - path: source/toolkit/internal/lockfile/types.go
        blob: b4e30d7fdb7b
confidence: verified
---

Quantified claim: **no file in `source/toolkit/internal/sourcestore/`, `source/toolkit/internal/resolver/` or
`source/toolkit/internal/lockfile/` canonicalizes a source URL it stores or compares.** They split on
the `.git/` substring, in two duplicated functions — `splitURL`
(`source/toolkit/internal/sourcestore/url.go:33`) and `splitGitURL` (`source/toolkit/internal/resolver/resolver.go:1025`).
`gitTransportURL` (`source/toolkit/internal/sourcestore/git.go:307`) rewrites the URL for the git
subprocess, and `bump` uses it to compare origins, but it is *not* applied to anything stored: the
form as written reaches the cache key and the lockfile. The globs are deliberate — a new file that
normalizes URLs is what falsifies this (docs/adr/0005).

Everything downstream is an exact-string match:

- cache directory = `sha256(repoURL)` of the string as written
  (`source/toolkit/internal/sourcestore/cache.go:48-51`)
- `FrozenProvider.byKey` / `byURL` are plain maps keyed on the string
  (`source/toolkit/internal/sourcestore/provider.go:108`, `lookup` at `:140`)
- the resolver's `sourceTable` keys on the URL verbatim (`source/toolkit/internal/resolver/sources.go:15`)

So `github.com/o/r`, `github.com/o/r.git` and `https://github.com/o/r` are three distinct
sources: three cache trees, three lockfile rows, three fetches of identical content. Worse, a
lockfile written when the manifest said one spelling does not satisfy the manifest after
someone "tidies up" the spelling — `lookup` misses and `Provide` returns `ErrPinNotFound`,
which reads as *never locked* rather than *spelled differently*. Editing a URL's repo part in a
manifest is therefore always a relock, never a no-op.

This is a decision, not an oversight: `cache.go:12-20` states that divergent spellings are kept apart
on purpose, to preserve provenance and avoid canonicalization.

The one shorthand that does collapse is upstream of all this, in the stack parser: for `github.com`,
`bitbucket.org` and `codeberg.org` it inserts the `.git/` boundary after owner/repo
(`inferProviderURL`, `source/toolkit/internal/stack/parser.go:452`), and `<repo>.git#<name>` expands to the
long form (`catalogRefURL`, `:368`). It never touches the scheme, and no other host gets it.

See also [[empty-ref-resolves-only-against-a-unique-pin]] for the other way `ErrPinNotFound`
misdescribes what happened.
