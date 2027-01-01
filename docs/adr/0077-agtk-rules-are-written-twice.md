# The agtk-rules are written twice

Superseded by `docs/adr/0078-the-factorys-rules-are-a-go-module-of-their-own.md`.

Amends `docs/adr/0028-a-backlog-item-is-trusted-by-who-wrote-it.md` and
`docs/adr/0064-the-factory-queues-and-a-hash-stands-in-for-the-edit-history.md`: `agtk` is not the
only thing that decides what they decide.

A Cloudflare Worker has to give the answers of `agtk backlog verify`, `labels`, `list` and `state`,
with 10 ms of CPU for each request. The Go code compiled to WebAssembly costs about 55 ms of CPU to
load, so it cannot run there.

## Decision

**The rules of those four commands exist twice.** `agtk-rules`, a TypeScript package in
`source/rules/packages/agtk-rules`, gives the same answers, refusals, reasons and messages included.
`labels sync`, its `--retired` carry-over, `stack` and `closes` are Go only.

**Go decides.** `internal/backlog`, and the parts of `internal/githubapp` it relies on, are the
definition of the rules. Where the two differ, the package is wrong, unless the difference is one the
[contract](../../contracts/agtk-rules/README.md) documents.

**CI holds the package to Go.** Both sides answer the shared cases in `contracts/agtk-rules`, and a
random comparison generates cases with a new seed on each run and compares the answers. A rule
changes in Go and in the package in the same pull request.

**The package reads through the caller's `request`, and holds no token.** The caller adds the
authentication and supplies the answers. The package picks the calls and keeps the guarantees of the
Go client: a whole list or an error, and no judgement on a partial read. `setState` reads and writes
labels through the caller's store, and orders the moves.

**A package version is tied to no `agtk` version.** It holds the rules of the commit it was released
from.

## What this amends

- **ADR 0028.** Its four conditions and its "could not determine" answers hold for the package's
  `verify` too. Which credential reads GitHub is the caller's choice there: "with a token, and only
  with a token" describes `agtk`, and the package cannot enforce it. A caller's `request` can answer
  anything, so an answer of the package is worth what the caller's `request` is.
- **ADR 0064.** The hash path and the refusals around it hold for the package too, opened by the
  same refusal of GraphQL. No code path of the package applies `agtk:queued`.

## Considered options

**The Go code as WebAssembly.** One set of rules, and no way for two to differ. Rejected: loading it
costs more CPU than a request has.

**A service that runs `agtk` for the Worker.** One set of rules. Rejected: it adds something to
deploy and to trust with a token, between the caller and GitHub.

## Consequences

- **A port bug can accept what Go refuses**, and start unattended work nobody trusted queued. The
  comparison finds a difference only in the cases it has and generates, so a difference it never
  reaches passes CI. A person adds a differing case to the contract.
- A change to the rules in Go costs the same change in TypeScript.
- A caller on an older package version applies older rules than a current `agtk` does.
