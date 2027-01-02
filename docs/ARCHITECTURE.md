# Architecture

Read this before moving a module boundary, adding a dependency between modules or adding a component.
Terms in bold are defined in [CONTEXT.md](../CONTEXT.md), and the reasons are in [adr/](adr/).

## Overview

`agtk` turns shared agent definitions into the files a coding agent reads. A repository commits an
**Entry manifest** naming **Stack**s; `agtk` resolves them to pinned commits, merges their
**Definition**s, and an **Adapter** per **Platform** writes the result. The same binary keeps a memory
store in the repository and drives a multi-model code review. This repository holds the binary, a Go
library of the rules it shares with the Factory's server, and the catalog of definitions the binary is
most often used with.

## Code map

There are two Go modules. `source/toolkit/` is `agtk`; packages below are in its `internal/`.
`source/agentic-toolkit/` is the library, `go.pedromvgomes.dev/agentic-toolkit`: the Factory's rules that
`agtk` and the Factory's server share, public because no other module can import an `internal/` package.
The library's `github` package is the access to GitHub (a transport, a client that
reads and one that writes labels). Its other packages hold the rules: backlog items, the review loop's
next step and owner questions, and the wait on a pull request.
`agtk` may depend on the library, never the reverse. The two are versioned and released apart, and build
together through the committed `go.work`. (ADR 0078)

The usage ingest server is `source/worker/`, a TypeScript Cloudflare Worker over a D1 database, with its
own npm scripts, tests and migrations. It shares no code with the Go modules.

```mermaid
flowchart LR
  manifest[Entry manifest] --> resolver
  sourcestore -->|definitions at pinned commits| resolver
  resolver -->|plan| adapters[adapters: claude, codex]
  adapters --> files[rendered files]
```

The table covers the main packages. Smaller commands and helpers, such as `bump`, `selfupdate` and
`termsafe`, are left out, so a package it does not name may still exist.

| Where | Purpose | Depends on |
|---|---|---|
| `cli` | every command; the only package that joins the others | all of them |
| `definitions`, `stack`, `lockfile`, `sourceref` | parse and validate the file formats | little else; `stack` the library `backlog`, for its App slug check |
| `resolver` | merges stacks and local content into one plan | the formats |
| `sourcestore` | fetches and caches remote stacks | `resolver`, `linkfs`, `gitenv`, the formats |
| `adapters/claude`, `adapters/codex` | write a plan in one platform's layout | `adapters/fsops`, `definitions`, `resolver`; `claude` also `memory` |
| `provider` | resolves a runner's name to a model command-line tool and gives a run its session | `sessioninit` (the variable's name, the monitoring environment), `sessionreg`, `usageidentity` |
| `review` | the review manifest, panels and escalation; starts no model | `provider`, `gitremote`, `linkfs` |
| `riskassess` | rates a pull request's risk from the facts and the model's rating `cli` gathers for `pr assess`; reads nothing (ADR 0080) | `review` (globs), `stack`, result types of library `github` and `prwait` |
| `reviewrun` | builds the review root, runs the panel and has a model rate a change's risk | `review`, `provider`, `usagetoken` |
| `reviewpost`, `reviewapprove` | post a review and the loop's owner questions, and approve, as the App; `reviewpost` also applies the owner's answers to the ledger | `githubapp`, library `github` and `reviewanswers`, `reviewrun`; `reviewpost` also library `reviewloop` and `posttext`; `reviewapprove` also `review` |
| `reviewloop`, `triagecheck` | keep the review loop's ledger, and check each triage step before recording it | library `reviewloop` and `ledgerdoc`, `reviewgit`; `reviewloop` also `loopstate`, `termsafe`; `triagecheck` also `reviewloop`, `gitremote` |
| `loopstate` | carries the `pr` phase's ledger to and from the `agtk-state` branch through git | `reviewgit`, library `reviewloop` (where the ledger is kept) |
| `memory`, `curator` | the store, and the one model run that writes to it | `curator` on `memory`, `provider`, `usagetoken` |
| `githubapp` | GitHub as the App | `identity`, library `github` |
| `backlog` | label sync, `Closes` lines and stacking of backlog items | library `backlog`, result types of library `github` |
| library `reviewloop`, `ledgerdoc` | decide what a phase does next from its ledger and a `History` of its branch; the ledger's JSON layer | `reviewloop` on `ledgerdoc`; neither on `github` |
| library `githubhistory` | that `History`, and a pull request's loop state, from GitHub alone, for the Factory's server (ADR 0079) | library `github`, `reviewloop`, `ledgerdoc` |
| library `reviewanswers` | what the loop asks its owner, and whose reply counts | library `github`, `reviewloop`, `ledgerdoc`, `posttext` |
| library `posttext` | makes text somebody else wrote safe to quote | nothing internal |
| library `prwait` | judges a pull request from what GitHub says | result types of library `github`, library `reviewloop` |
| `relay` | asks the relay repository to post for a machine without the App's key | nothing internal |
| `usagetoken`, `usageingest`, `usagestate`, `collector`, `monitor` | collect usage and send it to the ingest server | never `githubapp`; `monitor` also `provider` (the version of Claude Code) |
| `sessioninit` | gives a session its id and resolves what its registration says | `sessionreg` (the registration body), `usageidentity` |
| `sessionreg` | the one client of the collector's loopback port: probe, registration and prompt report, and the wire bodies both ends name | nothing internal |

Outside the Go modules: `.agentic-toolkit/catalog/` is what this repository publishes,
`.agentic-toolkit/definitions/` is what only it uses, and `contracts/usage-ingest/` is the contract with
the ingest server.

## Invariants

Tests named here are in `source/toolkit/internal/cli/tests/`.

- **Invariant:** the library imports nothing of `agtk`'s module, reads no environment variable or file,
  starts no program and prints nothing; its caller gives it its access to GitHub. (ADR 0078,
  `TestTheLibraryReadsStartsAndPrintsNothing`, which judges the library's own files, not its
  dependencies)
- **Invariant:** from the library's `github`, `prwait`, `githubhistory` and `reviewanswers` name only what
  their reads take and return, none of which posts or writes, and `reviewloop`, `ledgerdoc` and `posttext`
  cannot reach it at all. (`TestThePRWaitNamesNothingFromTheClientPackageButReadResults`,
  `TestTheGitHubHistoryNamesNothingFromTheClientPackageButReads`,
  `TestTheReviewAnswersNameNothingFromTheClientPackageButReadResults`)
- **Invariant:** only `curator` and `reviewrun` start a model. Every other command, `pr assess` apart, works with no model
  provider installed. (ADR 0002, `TestADriverIsConstructedOnlyWhereAModelIsInvoked`)
- **Invariant:** a package that starts a model cannot import `githubapp` or the library's `github`. A
  model proposes and `agtk` posts. (ADR 0006, `TestTheModelInvokingPackagesCannotReachTheCredential`)
- **Invariant:** `relay` and the usage packages cannot import `githubapp` or the library's `github`.
  (`TestTheRelayCannotReachTheCredential`, `TestTheIngestTokenPackagesCannotReachTheCredential`)
- **Invariant:** `sessionreg` cannot depend on `githubapp`, the library's `github`, `usagetoken`, `usageingest`, `monitor` or `collector`.
  (`TestTheSessionRegistrationClientCannotReachACredentialHolder`)
- **Invariant:** a client holding the user's token has no method that posts, and the one that writes,
  writes labels only. Only `githubapp` names the library's transport, which posts. (ADRs 0019 and 0034,
  `TestATokenClientReadsAndNothingElse`, `TestALabelClientWritesLabelsAndNothingElse`,
  `TestOnlyTheAppsPackageNamesTheTransport`)
- **Invariant:** nothing in the binary writes contents or refs to a GitHub repository, or merges,
  although the App may. (ADR 0009, `TestNothingInTheBinaryWritesToARepository`)
- **Invariant:** no review path reaches approval. Approving is a separate command.
  (`TestNoReviewPathCanReachTheApproval`)
- **Invariant:** `render`, `plan`, `fetch` and `status` use only the commits the lockfile pins. The one
  exception is a stack named by `--with`. (ADR 0038, `live_resolution_surface_test.go`)
- **Invariant:** a review that posts takes its manifest, prompts, notes and documents from the base,
  never from the branch under review. A local review takes only its notes and documents from there: it
  reads the checkout's manifest, and prompt files at the `--base` it is given. On a stacked change the
  rules come from the branch the stack lands on, never the branch below: a pull request above the lowest
  of a stack finds it itself and fails when it cannot read it, and a local review given `--rules-base`
  reads its manifest and prompts there too. (ADRs 0007, 0045, 0050, 0066 and 0069)
- **Invariant:** only the curator writes a memory note. Everything else stages candidates. (ADR 0003)
- **Invariant:** rendered output is never a source. A change is made in the definition and rendered.

## Boundaries

`agtk` meets the outside at GitHub (the library's `github`, which `githubapp` uses as the App, and `relay`), git remotes (`sourcestore`), the model
command-line tools (`curator`, `reviewrun`), the ingest server (`usageingest`) and one loopback port
(`collector`, whose clients reach it through `sessionreg`). `monitor` and `provider` also run
`claude --version`, which starts no model, and `monitor` edits Claude Code's user settings file.
What crosses each and who is trusted is in the [threat model](THREAT_MODEL.md).

## Cross-cutting concerns

- **Failure**: a command that produced something before it failed prints it, then returns the error. A
  review that could not answer is never reported as a clean one.
- **Exit codes** are part of the interface: 2 is a usage error. (ADR 0036)
- **File formats** are decoded strictly: an unknown key is an error, so a new key or category needs a
  released binary before a shared stack uses it. The exception is `pr assess`, which reads only the
  entry manifest's `merge:` block strictly and ignores unknown keys elsewhere in it.
- **Generated files**: `docs/SCHEMA.md` and `docs/CONFIG-SCHEMA.md` come from the Go structs through
  `make generate`.
- **Testing**: a stack's rendered output and the command surface are pinned by tests in `cli/tests`.

## What this is not

- Not a service: nothing here is deployed. The ingest server is a Worker whose place is `source/worker/`,
  outside the Go modules.
- `agtk` is not an importable Go library: every package of its module is `internal/`. What another
  program imports is in the library module.
- Not a runner of workflow definitions: it validates and prints them. (ADR 0031)
