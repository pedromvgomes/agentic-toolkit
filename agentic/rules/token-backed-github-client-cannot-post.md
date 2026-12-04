---
description: A GitHub client built from a bare token (not the App registration) must be structurally unable to post.
---

# A token-backed GitHub client must never gain a method that writes to GitHub

Posting under any identity but the App's is invisible to the `ByViewer`-keyed bookkeeping that
decides which head was reviewed, which thread is a finding's, and what approval may count (see
ADR 0019). Make that impossible by type — no write method, no exported handle to the wrapped
client — so a token reaching a post is a compile error rather than a runtime check someone has
to remember to add.

The one token-backed client that writes is `LabelClient`, and it writes labels only (ADR 0034):
creating, updating and deleting a label (`CreateLabel`, `UpdateLabel`, `DeleteLabel`) and
labelling and unlabelling an issue (`AddLabelToIssue`, `RemoveLabelFromIssue`), and nothing else. A label carries no author the
`ByViewer` reads consult. `AddLabelToIssue` refuses `agtk:queued` before sending anything: the
trust check judges who queued an item by who applied that label (ADR 0028), so no code path of
agtk may apply it. Removing it is allowed: withdrawing a queuing vouches for nothing. `*Client` itself has no label-write method, so a label is written through
`LabelClient` or not at all.

## Applies to

`internal/githubapp.ReadClient`, `internal/githubapp.LabelClient`, and any future client built
from `GH_TOKEN`/`GITHUB_TOKEN` or another ambient credential. `internal/cli`'s
`pullRequestReader` interface, which such a client must keep satisfying without also satisfying
anything that posts.

## Example

Good: `ReadClient` wraps an unexported `*Client` and exposes only `Read*` methods.
`LabelClient` wraps an unexported `*Client` and exposes only `CreateLabel`, `UpdateLabel`,
`DeleteLabel`, `AddLabelToIssue` and `RemoveLabelFromIssue`.

Bad: exporting the wrapped client, adding `CreateReview`/`CreateFileComment` to `ReadClient`, or
giving `LabelClient` a sixth method — `TestATokenClientReadsAndNothingElse` and
`TestALabelClientWritesLabelsAndNothingElse` in
`source/toolkit/internal/cli/tests/credential_surface_test.go` fail if any of these happens.
