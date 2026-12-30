---
name: a-manifest-missing-at-the-ref-falls-back-silently
kind: gotcha
description: LoadAtRef reviews under the embedded default when the base ref has no manifest; a gitignored manifest in the working tree is now refused, but a merely untracked one still falls back silently.
anchors:
  - path: source/toolkit/internal/review/builtin.go
    blob: a77b11ec7d38
confidence: verified
---

`LoadAtRef` (`source/toolkit/internal/review/builtin.go:190-230`) reads the review
manifest out of git at the base ref, never off disk — that is the untrusted-head
rule (`docs/adr/0007-untrusted-heads-are-closed-structurally.md`): a branch must
not name the reviewers that judge it. Its steps:

1. `rev-parse --verify` the ref first (`:196`), so an unresolvable base is an
   error rather than a silent default.
2. `cat-file -e ref:ManifestRelPath` (`:202`). On failure:
3. `cat-file -e ref:LegacyManifestRelPath` (`:209`); if *that* hits, the old
   path is **read**, not refused.
4. Neither present: `refuseIgnoredManifest(dir)` (`:213`, declared `:124`) errors when a
   manifest sits in the working tree and git ignores it, cannot say whether it does, or the
   file cannot be read.
5. Otherwise fall back to `DefaultManifest()` (`:216`) with `builtin=true` and no error.

What still falls through silently is a manifest on disk that is only untracked, or committed
on the branch but absent from the base. That is deliberate: it is indistinguishable from the
branch adopting a repo's first manifest (`:112-123`). The only outward sign is the `builtin` flag.

Step 3 is where the two loaders part. `LoadAtRef` reads the legacy path; only the
disk-based `Load` (`:243`) refuses it, via `legacyManifestErr` (`:99`, called at
`:251`). A ref is history and `git mv` cannot reach it, so refusing there would name
a remedy that does not exist (`:96-98`), and would make the change that moves the manifest
unreviewable. See [[committed-content-cannot-live-in-a-rendered-tree]].

`Load` is the sibling used outside PR review, and it finds via `linkfs.Resolve` (`:245`, which
refuses a link out of the project) a manifest the ref-based path cannot see, so the two can disagree about whether a repo has one. The
ref-based one is the path a posted review uses.
