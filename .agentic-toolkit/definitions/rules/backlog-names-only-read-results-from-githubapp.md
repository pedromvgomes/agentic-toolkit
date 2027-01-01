---
description: The two backlog packages may name only read results, read errors and the queued label from the library's github package.
---

# The backlog packages name only read results from the GitHub client

The library's `backlog` decides whether an unattended session may act on an issue, and `agtk` reads
with a caller's token only (ADR 0028). The Factory App's key and the review App's installation token
must never be reachable from it or from `agtk`'s `internal/backlog`, and neither makes a request of
its own. Both import `github` for the types their reads return, so the import graph cannot keep the
`Transport` out; the allow-list of names does.

## Applies to

Every non-test file under `source/agentic-toolkit/backlog` and `source/toolkit/internal/backlog`.
They may name `Issue`, `Permission`, `IssueTrust`, `Actor`, `BodyEdit`, `LabelEvent`, `PullRequest`,
`Stack`, `StackedPullRequest`, `ErrNotFound`, `ErrForbidden`, `ErrGraphQLUnavailable` and
`LabelQueued` from `github`, and import no other package of either module, except that `agtk`'s
package imports the library's `backlog`.

## Example

Bad: calling `github.NewTransport` or `github.NewReadClient` in `backlog` to read something the
`Reader` interface lacks. Add the read to `github.ReadClient` instead.
`TestTheBacklogNamesNothingFromTheClientPackageButReadResults` in
`source/toolkit/internal/cli/tests/credential_surface_test.go` fails if the list is exceeded.
