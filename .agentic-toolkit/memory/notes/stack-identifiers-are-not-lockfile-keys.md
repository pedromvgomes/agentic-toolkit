---
name: stack-identifiers-are-not-lockfile-keys
kind: gotcha
description: A stack's identifier is built from the raw URL and the ref as written, while its lockfile row uses the split repo URL and the resolved ref — the two never join.
anchors:
  - path: source/toolkit/internal/resolver/resolver.go
    blob: 98676a67b5c1
  - path: source/toolkit/internal/resolver/types.go
    blob: b3d3d5d527f0
confidence: verified
---

`loadExtends` derives two different keys from one `extends:` entry
(`source/toolkit/internal/resolver/resolver.go:668-706`):

- the **source** row: `s.sources.add(repoURL, ext.Ref, rr, SourceStack)` (`:679`) — the repo half of the URL,
  in-repo path stripped by `splitGitURL` (`:671`), and the provider's *resolved* ref.
- the **stack identifier**: `parent.IDPrefix + ext.URL + "@" + ext.Ref` (`:688`) — the full URL
  *including* the in-repo path, the ref exactly as the user typed it, and a `with[i]:` prefix inside
  an ephemeral closure ([[ephemeral-stack-wins-by-order-prefix-and-fresh-visited]]).

That identifier is what lands in `Plan.StackOrder` and in every `PlannedDefinition.StackName`
(`resolver.go:890`). So `StackName` cannot be joined to `Plan.Sources` by string: the two differ in the
path segment and, whenever the manifest left the ref off, in the ref (`""` vs the resolved branch
name). Anything wanting the commit a definition came from must read
`PlannedDefinition.SourceURL`/`SourceRef`/`SourceSHA`, which are set from `repoURL` and `rr`
(`resolver.go:393-411`, `:693-702`).

The same split has a second effect. Visit dedupe is on the identifier (`resolver.go:423-432`), so one
stack reached twice — once written `…@main`, once with the ref omitted — is two identifiers, hence
visited and applied **twice**, appending its id twice to `StackOrder`, while the source table
collapses both to a single row because `rr.Ref` resolved to the same branch. An adapter doing
last-wins tiebreaking over `StackOrder` sees a duplicate with no counterpart in the lockfile.

Note the contrast with local-path extends (`resolver.go:710-725`), whose identifier is built from the
*parent's* already-resolved `SourceURL@SourceRef` plus the child path, and so does not carry the
raw-vs-resolved discrepancy.
