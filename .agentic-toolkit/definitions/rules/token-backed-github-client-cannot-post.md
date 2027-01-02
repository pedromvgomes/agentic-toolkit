---
description: A GitHub client built from a bare token (not the App registration) must be structurally unable to post.
---

# A token-backed GitHub client must never gain a method that writes to GitHub

Posting under any identity but the App's is invisible to the `ByViewer`-keyed bookkeeping that
decides which head was reviewed, which thread is a finding's, and what approval may count (see
ADR 0019). Make that impossible by type — no write method, no exported handle to the
`Transport` inside — so a token reaching a post is a compile error rather than a runtime check someone has
to remember to add.

The one token-backed client that writes is `LabelClient`, and it writes labels only (ADR 0034):
creating, updating and deleting a label (`CreateLabel`, `UpdateLabel`, `DeleteLabel`) and
labelling and unlabelling an issue (`AddLabelToIssue`, `RemoveLabelFromIssue`), and nothing else. A label carries no author the
`ByViewer` reads consult. `AddLabelToIssue` refuses `agtk:queued` before sending anything: the
trust check judges who queued an item by who applied that label (ADR 0028), so no code path of
agtk may apply it. Removing it is allowed: withdrawing a queuing vouches for nothing.
`*githubapp.Client` has no label-write method, so a label is written through `LabelClient` or not at
all.

A `github.Transport` posts whatever its token allows, so only `internal/githubapp`, which holds the
App's credential, names it, `NewTransport` or the `…AsViewer` reads.

## Applies to

`ReadClient` and `LabelClient` in `source/agentic-toolkit/github`, and any future client built from
`GH_TOKEN`/`GITHUB_TOKEN` or another ambient credential. `internal/cli`'s `pullRequestReader`
interface, which such a client must keep satisfying without also satisfying anything that posts.

## Example

Good: `ReadClient` holds an unexported `*Transport` and exposes only `Read*` methods.
`LabelClient` holds an unexported `*Transport` and exposes only `CreateLabel`, `UpdateLabel`,
`DeleteLabel`, `AddLabelToIssue` and `RemoveLabelFromIssue`.

Bad: exporting the `Transport`, adding `CreateReview`/`CreateFileComment` to `ReadClient`, giving
`LabelClient` a sixth method, or naming `github.NewTransport` in `internal/cli`.
`TestATokenClientReadsAndNothingElse` and `TestALabelClientWritesLabelsAndNothingElse` in
`credential_surface_test.go`, and `TestNoClientHandsOutItsTransport` and
`TestOnlyTheAppsPackageNamesTheTransport` in `transport_surface_test.go` (both in
`source/toolkit/internal/cli/tests`), fail if any of these happens.
