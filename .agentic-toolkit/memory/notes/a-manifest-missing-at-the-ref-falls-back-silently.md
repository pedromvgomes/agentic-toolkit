---
name: a-manifest-missing-at-the-ref-falls-back-silently
kind: gotcha
description: LoadAtRef reviews under the embedded default when the base ref has no manifest; a gitignored manifest in the working tree is now refused, but a merely untracked one still falls back silently.
anchors:
  - path: source/toolkit/internal/review/builtin.go
    blob: 0217743d2ded
confidence: verified
---

`LoadAtRef` (`source/toolkit/internal/review/builtin.go:186-226`) reads the review
manifest out of git at the base ref, never off disk — that is the untrusted-head
rule (`docs/adr/0007-untrusted-heads-are-closed-structurally.md`): a branch must
not name the reviewers that judge it. Its steps:

1. `rev-parse --verify` the ref first (`:192`), so an unresolvable base is an
   error rather than a silent default.
2. `cat-file -e ref:ManifestRelPath` (`:198`). On failure:
3. `cat-file -e ref:LegacyManifestRelPath` (`:205`); if *that* hits, the old
   path is **read**, not refused.
4. Neither present: `refuseIgnoredManifest(dir)` (`:209`, declared `:120`) errors when a
   manifest sits in the working tree and git ignores it, cannot say whether it does, or the
   file cannot be read.
5. Otherwise fall back to `DefaultManifest()` (`:212`) with `builtin=true` and no error.

What still falls through silently is a manifest on disk that is only untracked, or committed
on the branch but absent from the base. That is deliberate: it is indistinguishable from the
branch adopting a repo's first manifest (`:108-119`). The only outward sign is the `builtin` flag.

Step 3 is where the two loaders part. `LoadAtRef` reads the legacy path; only the
disk-based `Load` (`:236`) refuses it, via `legacyManifestErr` (`:95`, called at
`:244`). A ref is history and `git mv` cannot reach it, so refusing there would name
a remedy that does not exist (`:92-94`), and would make the change that moves the manifest
unreviewable. See [[committed-content-cannot-live-in-a-rendered-tree]].

`Load` is the sibling used outside PR review, and it finds via `os.Stat` (`:238`) a manifest
the ref-based path cannot see, so the two can disagree about whether a repo has one. The
ref-based one is the path a posted review uses.
