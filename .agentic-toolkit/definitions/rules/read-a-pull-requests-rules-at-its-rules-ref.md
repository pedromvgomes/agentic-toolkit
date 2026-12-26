---
description: Read what judges a pull request at rulesRef() and docsBase(), never at its merge base, which in a stack is on unmerged work.
---

# Read what judges a pull request at `rulesRef()` and `docsBase()`, never at its merge base

Above the lowest of a stack, the merge base is on the branch below, so a rule read there is written by an unmerged change. The read succeeds and the review looks like any other (ADR 0069).

## Applies to

Every read in `source/toolkit/internal/cli` of a manifest, prompt, Review note, entry manifest, stack, lockfile, document or approval threshold for a pull request. The diff, a note's `paths:` and a finding's origin stay on the merge base.

## Example

Good: `governingManifest(root, t.rulesRef(), review.ContextPR)`.

Bad: `governingManifest(root, t.mergeBase, review.ContextPR)`.
