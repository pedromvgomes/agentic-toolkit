---
name: source-urls-are-matched-byte-for-byte
kind: invariant
description: Nothing canonicalizes a source URL's scheme or .git suffix, so two spellings of one repo are two sources with two cache trees and two lockfile rows.
anchors:
  - path: source/toolkit/internal/sourcestore/*.go
    matches:
      - path: source/toolkit/internal/sourcestore/cache.go
        blob: be75f18a49d5
      - path: source/toolkit/internal/sourcestore/cacheonly.go
        blob: c1293fc6670b
      - path: source/toolkit/internal/sourcestore/failure_returns_internal_test.go
        blob: 824cdec4928b
      - path: source/toolkit/internal/sourcestore/fetch_internal_test.go
        blob: 1a3a3ce573fe
      - path: source/toolkit/internal/sourcestore/frozenlive.go
        blob: fc8bc163ad55
      - path: source/toolkit/internal/sourcestore/git.go
        blob: b184b426a205
      - path: source/toolkit/internal/sourcestore/internal_surface_test.go
        blob: d895030eedd3
      - path: source/toolkit/internal/sourcestore/linkguard.go
        blob: 8f302a1fda3d
      - path: source/toolkit/internal/sourcestore/main_test.go
        blob: 5e2036747b51
      - path: source/toolkit/internal/sourcestore/probe.go
        blob: d9c3c94db511
      - path: source/toolkit/internal/sourcestore/provider.go
        blob: fda208ad567c
      - path: source/toolkit/internal/sourcestore/tracked.go
        blob: d62a34037a39
      - path: source/toolkit/internal/sourcestore/transport_test.go
        blob: 3104125a1655
      - path: source/toolkit/internal/sourcestore/url.go
        blob: 31cac94af64f
  - path: source/toolkit/internal/resolver/*.go
    matches:
      - path: source/toolkit/internal/resolver/entryscan.go
        blob: 65787c8450aa
      - path: source/toolkit/internal/resolver/localstacks.go
        blob: fee4702ec599
      - path: source/toolkit/internal/resolver/notes.go
        blob: f0ac2030f07e
      - path: source/toolkit/internal/resolver/provider.go
        blob: c9e7b0058579
      - path: source/toolkit/internal/resolver/requires.go
        blob: 4697fbe8480b
      - path: source/toolkit/internal/resolver/resolver.go
        blob: 98676a67b5c1
      - path: source/toolkit/internal/resolver/samefs_internal_test.go
        blob: 0d6e0e8108f8
      - path: source/toolkit/internal/resolver/sources.go
        blob: 8b25efdbc25e
      - path: source/toolkit/internal/resolver/sources_internal_test.go
        blob: 90f60df06cef
      - path: source/toolkit/internal/resolver/types.go
        blob: b3d3d5d527f0
  - path: source/toolkit/internal/lockfile/*.go
    matches:
      - path: source/toolkit/internal/lockfile/errors.go
        blob: ea2104866f81
      - path: source/toolkit/internal/lockfile/lookup.go
        blob: b1c4745e9615
      - path: source/toolkit/internal/lockfile/parser.go
        blob: d2b10b526961
      - path: source/toolkit/internal/lockfile/types.go
        blob: d2dd1ff8ab88
confidence: verified
---

Quantified claim: **no file in `source/toolkit/internal/sourcestore/`, `source/toolkit/internal/resolver/` or
`source/toolkit/internal/lockfile/` canonicalizes a source URL it stores or compares.** They split on
the `.git/` substring, in two duplicated functions — `splitURL`
(`source/toolkit/internal/sourcestore/url.go:33`) and `splitGitURL` (`source/toolkit/internal/resolver/resolver.go:1015`).
`gitTransportURL` (`source/toolkit/internal/sourcestore/git.go:382`) rewrites the URL for the git
subprocess, and `bump` uses it to compare origins, but it is *not* applied to anything stored: the
form as written reaches the cache key and the lockfile. The globs are deliberate — a new file that
normalizes URLs is what falsifies this (docs/adr/0005).

Everything downstream is an exact-string match:

- cache directory = `sha256(repoURL)` of the string as written
  (`source/toolkit/internal/sourcestore/cache.go:61-62`)
- `Lockfile.Lookup`, which every frozen lookup uses, compares the URL string exactly
  (`source/toolkit/internal/lockfile/lookup.go:17-29`)
- the resolver's `sourceTable` keys on the URL verbatim (`source/toolkit/internal/resolver/sources.go:15`)

So `github.com/o/r`, `github.com/o/r.git` and `https://github.com/o/r` are three distinct
sources: three cache trees, three lockfile rows, three fetches of identical content. Worse, a
lockfile written when the manifest said one spelling does not satisfy the manifest after
someone "tidies up" the spelling — `Lookup` misses and `Provide` returns `ErrPinNotFound`,
which reads as *never locked* rather than *spelled differently*. Editing a URL's repo part in a
manifest is therefore always a relock, never a no-op.

This is a decision, not an oversight: `cache.go:12-20` states that divergent spellings are kept apart
on purpose, to preserve provenance and avoid canonicalization.

The one shorthand that does collapse is upstream of all this, in the stack parser: for `github.com`,
`bitbucket.org` and `codeberg.org` it inserts the `.git/` boundary after owner/repo
(`inferProviderURL`, `source/toolkit/internal/stack/parser.go:458`), and `<repo>.git#<name>` expands to the
long form (`catalogRefURL`, `:369`). It never touches the scheme, and no other host gets it.

See also [[empty-ref-resolves-only-against-a-unique-pin]] for the other way `ErrPinNotFound`
misdescribes what happened.
