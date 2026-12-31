# Architecture

Read this before moving a module boundary, adding a dependency between modules or adding a component.
Terms in bold are defined in [CONTEXT.md](../CONTEXT.md), and the reasons are in [adr/](adr/).

## Overview

`agtk` turns shared agent definitions into the files a coding agent reads. A repository commits an
**Entry manifest** naming **Stack**s; `agtk` resolves them to pinned commits, merges their
**Definition**s, and an **Adapter** per **Platform** writes the result. The same binary keeps a memory
store in the repository and drives a multi-model code review. This repository holds both the binary and
the catalog of definitions it is most often used with.

## Code map

Everything in Go is under `source/toolkit/`; packages below are in its `internal/`. The usage ingest
server is `source/worker/`, a TypeScript Cloudflare Worker over a D1 database, with its own npm
scripts, tests and migrations. It shares no code with the Go module.

`source/rules/` is an npm workspace holding `agtk-rules`, a TypeScript port of the rules of
`agtk backlog verify`, `labels`, `list` and `state` for Cloudflare Workers. It shares no code with the
Go module either: the shared cases in `contracts/agtk-rules/` and a random comparison hold the two
together. (ADR 0077)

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
| `definitions`, `stack`, `lockfile`, `sourceref` | parse and validate the file formats | little else |
| `resolver` | merges stacks and local content into one plan | the formats |
| `sourcestore` | fetches and caches remote stacks | `resolver`, `linkfs`, `gitenv`, the formats |
| `adapters/claude`, `adapters/codex` | write a plan in one platform's layout | `adapters/fsops`, `definitions`, `resolver`; `claude` also `memory` |
| `provider` | resolves a runner's name to a model command-line tool and gives a run its session | `sessioninit` (the variable's name, the monitoring environment), `sessionreg`, `usageidentity` |
| `review` | the review manifest, panels and escalation; starts no model | `provider`, `gitremote`, `linkfs` |
| `reviewrun` | builds the review root and runs the panel | `review`, `provider`, `usagetoken` |
| `reviewpost`, `reviewapprove` | post a review and approve as the App; `reviewpost` also decides what the review loop asks its owner and reads the answers | `githubapp`, `reviewrun`; `reviewpost` also `reviewloop`, `ledgerdoc`; `reviewapprove` also `review` |
| `reviewloop`, `triagecheck` | the ledger and rules of the review loop | `reviewgit`, `ledgerdoc`; `triagecheck` also `reviewloop` |
| `memory`, `curator` | the store, and the one model run that writes to it | `curator` on `memory`, `provider`, `usagetoken` |
| `githubapp` | GitHub as the App, or read-only with a token | `identity` |
| `backlog`, `prwait` | judge issues and pull requests from what GitHub says | result types of `githubapp` |
| `rulescontract` | tests only: answers the rules contract's cases with the `agtk` commands | `cli`, `backlog` |
| `relay` | asks the relay repository to post for a machine without the App's key | nothing internal |
| `usagetoken`, `usageingest`, `usagestate`, `collector`, `monitor` | collect usage and send it to the ingest server | never `githubapp`; `monitor` also `provider` (the version of Claude Code) |
| `sessioninit` | gives a session its id and resolves what its registration says | `sessionreg` (the registration body), `usageidentity` |
| `sessionreg` | the one client of the collector's loopback port: probe, registration and prompt report, and the wire bodies both ends name | nothing internal |

Outside the Go module: `.agentic-toolkit/catalog/` is what this repository publishes,
`.agentic-toolkit/definitions/` is what only it uses, `contracts/usage-ingest/` is the contract with
the ingest server, and `contracts/agtk-rules/` is the contract between the Go rules and `agtk-rules`.

## Invariants

Tests named here are in `source/toolkit/internal/cli/tests/`.

- **Invariant:** only `curator` and `reviewrun` start a model. Every other command works with no model
  provider installed. (ADR 0002, `TestADriverIsConstructedOnlyWhereAModelIsInvoked`)
- **Invariant:** a package that starts a model cannot import `githubapp`. A model proposes and `agtk`
  posts. (ADR 0006, `TestTheModelInvokingPackagesCannotReachTheCredential`)
- **Invariant:** `relay` and the usage packages cannot import `githubapp`.
  (`TestTheRelayCannotReachTheCredential`, `TestTheIngestTokenPackagesCannotReachTheCredential`)
- **Invariant:** `sessionreg` cannot depend on `githubapp`, `usagetoken`, `usageingest`, `monitor` or `collector`.
  (`TestTheSessionRegistrationClientCannotReachACredentialHolder`)
- **Invariant:** a client holding the user's token has no method that posts, and the one that writes,
  writes labels only. (ADRs 0019 and 0034, `TestATokenClientReadsAndNothingElse`)
- **Invariant:** nothing in the binary writes contents or refs to a GitHub repository, or merges,
  although the App may. (ADR 0009, `TestNothingInTheBinaryWritesToARepository`)
- **Invariant:** Go decides the backlog rules, and `agtk-rules` follows: a rule changes in both in one
  change. CI fails on a difference that a shared case or a generated one reaches. (ADR 0077)
- **Invariant:** the source of `agtk-rules` imports nothing of Node, holds no token and reaches GitHub
  only through what its caller supplies. (ADR 0077)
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

`agtk` meets the outside at GitHub (`githubapp`, `relay`), git remotes (`sourcestore`), the model
command-line tools (`curator`, `reviewrun`), the ingest server (`usageingest`) and one loopback port
(`collector`, whose clients reach it through `sessionreg`). `monitor` and `provider` also run
`claude --version`, which starts no model, and `monitor` edits Claude Code's user settings file. `agtk-rules` meets GitHub through its caller's
`request` and label store. What crosses each and who is trusted is in the [threat model](THREAT_MODEL.md).

## Cross-cutting concerns

- **Failure**: a command that produced something before it failed prints it, then returns the error. A
  review that could not answer is never reported as a clean one.
- **Exit codes** are part of the interface: 2 is a usage error. (ADR 0036)
- **File formats** are decoded strictly: an unknown key is an error, so a new key or category needs a
  released binary before a shared stack uses it.
- **Generated files**: `docs/SCHEMA.md` and `docs/CONFIG-SCHEMA.md` come from the Go structs through
  `make generate`.
- **Testing**: a stack's rendered output and the command surface are pinned by tests in `cli/tests`.

## What this is not

- Not a service: nothing here is deployed. The ingest server is a Worker whose place is `source/worker/`,
  outside the Go module.
- Not an importable Go library: every package is `internal/`.
- Not a runner of workflow definitions: it validates and prints them. (ADR 0031)
