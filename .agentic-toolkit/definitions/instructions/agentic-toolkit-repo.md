---
description: What this repository is, how to build and test it, and the boundaries an agent works inside. Scoped to agentic-toolkit itself — no consumer stack should list it.
---

# agentic-toolkit

A toolkit that distributes agent definitions (skills, agents, rules, hooks, MCP servers,
settings) from source repos into consumer repos, and drives a repo-resident memory store and a
multi-model code-review flow. Two things in one repo: a catalog of definitions under
`.agentic-toolkit/catalog/` plus shareable stacks in `.agentic-toolkit/catalog/stacks/` bundling them, and the `agtk` CLI that consumer repos run
to render a chosen stack into their platform's native layout (`.claude/`, `CLAUDE.md`,
`.agents/`, `AGENTS.md`, `.codex/`). Beside them, `source/agentic-toolkit/` is a Go library of the
rules `agtk` and the Factory's server share, and `source/worker/` holds the usage ingest server, a
TypeScript Cloudflare Worker.

Full documentation: [README.md](README.md), [docs/CONSUMER-GUIDE.md](docs/CONSUMER-GUIDE.md).

For the project's domain vocabulary — **Definition**, **Stack**, **Note**, **Reviewer**,
**Panel**, **Task**, **Platform**, **Adapter**, and more — read [CONTEXT.md](CONTEXT.md)
before writing about any of those concepts. Terms there are precise and words listed under
`_Avoid_` are deliberately banned; using a wrong synonym (e.g. "preset" for **Stack**, "gate" for
**Predecessor**) reads as a misunderstanding, not a style choice.

## Commands

- **Build**: `make build` (writes `./bin/agtk`, stamped with `git describe`)
- **Install**: `make install`
- **Test**: `make test` (`go -C source/toolkit test -count=1 ./...`, then the same in
  `source/agentic-toolkit`)
- **Single test / package**: `go -C source/toolkit test -count=1 ./internal/cli/tests -run TestName`
- **Format**: `make fmt` (`gofmt -s -w source/toolkit source/agentic-toolkit`)
- **Regenerate the schema docs**: `make generate` — `docs/SCHEMA.md` and
  `docs/CONFIG-SCHEMA.md` are generated from the structs and committed
- **Vet**: `make vet`
- **Full check** (fmt + vet + test + gofmt cleanliness): `make check`

Requires Go 1.26+. There are two Go modules, `source/toolkit` (`agtk`) and `source/agentic-toolkit`
(the library), and neither is at the repo root — use the Makefile, or `go -C <module dir>`.
`go.work` joins them, so `agtk` builds against the library in the tree. This repository commits it,
which is an exception to toleo's default of never committing it; `go.work.sum` stays ignored. A new
Go module, or a newer `go` version in either `go.mod`, is added to `go.work` by hand, since
`toleo init` leaves a tracked one alone. A release pull request adds versioned `replace` lines to it.

lydite (`.lydite/components.yml`) has three components: the two Go modules and the Worker.

The Makefile covers the Go modules only. The Worker has its own npm scripts and needs Node 26 or
later (`source/worker/.node-version` pins one) and npm 11.10.0 or later; with an older Node or npm,
the install fails:

- **Install**: `npm --prefix source/worker ci`
- **Test**: `npm --prefix source/worker test`
- **Full check** (lint + typecheck + test + build): `npm --prefix source/worker run check`

## Project structure

- `source/toolkit/` — `agtk`, all of it, and its `go.mod`/`go.sum`: the module root. The
  module path stays `github.com/pedromvgomes/agentic-toolkit`, so imports read
  `…/agentic-toolkit/internal/…` and do not repeat the directory. The toolchain therefore
  cannot fetch this module — `go install` is not an install path, and release tags stay plain
  semver rather than carrying a `source/toolkit/` prefix.
- `source/agentic-toolkit/` — the library module, `go.pedromvgomes.dev/agentic-toolkit`: the Factory's
  rules, public so that another module can import them: `github` (the transport, the `ReadClient` and the `LabelClient`, which
  writes labels only and refuses `agtk:queued`; only `internal/githubapp` names the transport), `backlog` (listing,
  ADR-0028 trust, state labels and the canonical label set, read and written through what the caller passes in),
  `reviewloop` (reads the review loop's ledger from bytes and decides from it and a `History` of the branch what a phase
  does next; opens no repository, saves nothing), `ledgerdoc` (the untyped JSON layer ledger documents are read and
  written through), `githubhistory` (that `History`, and a pull request's loop state, read from GitHub alone, for a
  caller with no clone; an error is never an answer; ADR 0079), `reviewanswers` (what the loop asks its owner, the
  question marker and whose reply counts), `posttext` (makes text somebody else wrote safe to quote: `Prose`, `Label`,
  `Clip`, `OneLine`) and `prwait` (`agtk pr wait`'s rules: one pull request's checks, statuses and threads until one
  verdict, with an exit code per verdict; judges a failure or waiting thread only once no check is still running
  unless failing fast; writes nothing; ADR-0029). It imports nothing of `agtk`'s module, reads
  no environment variable or file, starts no program and prints nothing (ADR 0078)
- `source/toolkit/cmd/agtk/` — CLI entrypoint
- `source/toolkit/internal/cli/` — every command is a `go.vipengele.org/cli` library command, not cobra.
  A usage error exits 2 (only `guard footers` opts in to a different code on purpose); `pr wait`
  reports action needed with exit 8, and `monitor status` exits 8 when it lists a problem. `agtk config`, `update` and `version` run on the
  `go.vipengele.org/config` and `go.vipengele.org/update` libraries
- `source/toolkit/internal/` — CLI implementation (private packages): `resolver`, `lockfile`,
  `stack`, `definitions`, `sourceref`/`sourcestore` (fetch/cache), `gitenv` (the variables that name a repository to git; `sourcestore` runs git without them, and every test package that runs git unsets them in `TestMain`), `review`/`reviewrun`/`reviewpost`/
  `reviewapprove` (code-review flow; a review reads the review notes of the stacks the base manifest
  names, remote stack content from the source cache through a provider that never fetches and
  refuses symlinks, ADR 0050; a pull request's Markdown documents, at the tip of the branch it lands on, are written beside the copy under review, ADR 0066; a stacked change's rules are read where it left the branch its stack lands on, ADR 0069), `curator`, `memory`, `githubapp` (the App's credential, and what it reads and posts as the App), `backlog` (`agtk backlog
  list|verify|labels|state|closes|stack`: reads, except `labels sync`, which writes the repository's `agtk:*` labels, and
  `labels sync --full` also deletes retired labels (ADR-0034), and `state`, which moves an item's
  `agtk:*` state label; `closes` prints an item's `Closes` lines; `stack` decides whether an item may build on another item's pull request, and on which branch (ADR 0069); decides under ADR-0028 whether an issue may be acted on, with a token only; `list`, `verify`, `state` and the label set are the library's `backlog`, and this package holds `labels sync`, `closes` and `stack`), `riskassess` (rates a pull request `low`, `medium` or `high` from facts already gathered and a model's rating of the change, which only raises it, under the `merge:` block `stack` parses; reads nothing; ADR 0080), `agtk pr wait`, `agtk pr threads` and `agtk pr assess` (`cli` commands that read with a token only and write nothing; `pr assess` also reads the changed files, the diff and the landing branch's `merge:` block with git in a checkout of the repository, has `reviewrun` run a model over the change, and prints `riskassess`'s rating as JSON; `pr wait` runs the library's `prwait`, the review loop's open questions on `agtk-state` included, so it needs no checkout; `pr threads` lists the threads with each comment's author and never its text), `loopstate` (the `pr` phase's ledger as `loops/<branch>/pr.json` on the branch
  `agtk-state` of `origin`: reads and pushes it through git with the user's own credential, never
  touching the worktree, index or branches; a stale write is refused; carries bytes and knows no ledger
  field; ADR 0067), `reviewloop` (behind `agtk code-review loop begin|status|path|raise|run|report`: keeps the review loop's ledger per branch and phase, from which the library's `reviewloop` decides the next step (`local` a file in the git directory, `pr` through `loopstate`), with its pass cap (five by default, ten at most, ADR 0052; a phase that would end capped or stalled first runs the Dismissal check, ADR 0061; the ledger records GREEN remarks, and read-only `loop report --phase <local|pr> [--json]` prints the account the skills post as one PR comment); every writer of the `local` ledger holds a flock on `local.json.lock` from read to save, apart from `loop run`'s `<phase>.review.lock` held across a panel; `loop run` gates a review on the ledger and records the reviewed head; `loop raise` lifts a phase's cap, run by a person or by an agent on their word, ADR 0076), `triagecheck` (the triage contract's checker behind `agtk code-review triage`: the checks a triage step must pass before it is recorded in the ledger, and the owner acceptance `agtk code-review accept` records in it (trust-based, ADR 0051); shells out to git and gh), `reviewgit` (reads git for the loop and the checker), `relay` (dispatches a registered repository's own GitHub Actions workflow to
  post or approve on behalf of a machine holding no App registration; never imports `githubapp`),
  `cloudinit` (`agtk cloud init`: git identity and the user's own SSH signing key from `AGTK_*`
  environment variables), `usagerow` (the ingest row, one model request keyed by `request_id`), `usageidentity` (resolves
  a working directory to its Project and repo), `usagestate` (the Collector's per-machine Outbox under
  the XDG state directory, keyed by `request_id` and bounded in bytes by `usage.outbox_max_bytes`,
  dropping its oldest batches when full, behind a flock lock (`ReadReport` reads the state without the lock and writes nothing), plus the flush stamps, the
  rejected-row logs, the persisted counters and the registered-session table; unix only), `usagetoken` (the ingest token: format, file and
  `AGTK_USAGE_TOKEN`; `Withhold` and `DenyTools` keep it out of spawned model runs), `usageingest`
  (the Sender: wire format, retries, acknowledgement and classification of
  responses under the contract in `contracts/usage-ingest/`; also the device-flow client behind
  `agtk usage login`, whose token reaches `usagetoken`'s file and never stderr or a report), `collector` (the Collector's loopback receiver on `usage.collector_port`: OTLP logs, session registration, prompt reports and identity; tracks each session's prompts and skills in memory, so a row leaves under the prompt and skill its work belongs to and a child session's rows carry its parent's (ADR 0070); never reads the ingest token or imports `githubapp`), `sessioninit` (`agtk session init`: the id, environment and parent of a session, from `CLAUDE`, `GHA` or `SHELL`, and the `AGTK_SESSION_ID` line it writes; `cli` registers the session through `sessionreg`), `sessionreg` (the one client of the Collector's loopback port: probe, registration and prompt report, and the wire bodies both ends name; imports none of `githubapp`, `monitor` or `collector`), `monitor` (`agtk monitor init|start|stop|status` and the hidden `run`: `init` sets the telemetry variables in Claude Code's user settings file and refuses when it would redirect the person's own logs, send their OTLP headers to the Collector's port or add tool details to an export without their opt-in, and when `claude --version` is older than the minimum it shares with `provider` (`docs/CONSUMER-GUIDE.md`); `status` reads the state, asks the port and the ingest service and judges what it finds without writing anything; the rest starts the Collector detached, stops it and serves it in the foreground, under a lock and a pid file in the usage state directory; resolves the ingest token through `usagetoken` only and never prints it), `gitremote`
  (stdlib-only strict `owner/repo` parser for a checkout's remote URL, shared by `review` and
  `cli`), `config` (the user's `config.yaml`: `auto_update.*` and `usage.*`, among them `usage.outbox_max_bytes` and `usage.collector_port`), `selfupdate` (`agtk update`, with the embedded minisign key), `bump` (`agtk bump check`: read-only; resolves each locked remote Pin live, compares
  referenced content at the candidate version, applies semver/branch/prefix/cooldown policy, and
  exits 0, 1 or 11; scans the stacks under the catalog's `stacks/`, falling back to a root `stacks/` and reporting, rather than failing on, files there that are not stacks; only the files named in `live_resolution_surface_test.go` may import it or
  name the live provider and prober), `adapters` (per-platform render targets, over the shared
  `adapters/fsops`)
- `.agentic-toolkit/` — the repo's Toolkit namespace (see CONTEXT.md): the entry manifest and lockfile,
  `code-review/` (review manifest and notes), `definitions/` (what only this repo uses),
  `catalog/` (what it publishes, below), `memory/` (the memory store) and `repo.md` (absent here;
  this file is the repo's description)
- `contracts/usage-ingest/` — the usage ingest contract between the Collector and the Worker:
  versioned JSON Schemas, the token format (`v1/token.md`) and valid/invalid example bodies that
  both sides test against; `usageingest/contract_test.go` is the Collector's test
- `.agentic-toolkit/catalog/` — the catalog, one directory per category: `agents/`, `commands/`, `hooks/`,
  `instructions/`, `mcp/`, `review-notes/`, `settings/`, `skills/`. `rules/` and `workflows/` are valid
  categories the schema defines and this repo currently ships none of; a workflow definition
  is validated through the hatua SDK and rendered by no adapter (ADR 0031). See
  [`docs/SCHEMA.md`](docs/SCHEMA.md) for the shape each category's files must take.
- `.agentic-toolkit/catalog/stacks/` — shareable manifests consumer repos `extends:`: `feature-flow.yaml` (the feature flow,
  extending `memory.yaml`, with the `cloud-push-branches` instruction that permits a cloud session to push to the branches
  the flow writes, and the sonnet default model; adoptable on its own), `default.yaml` (extending `feature-flow.yaml`,
  workflow-agnostic skills, the plan-approval instruction, the `caller-named-tools` instruction
  (questions, plans and the final report go through the tools `AGTK_ASK_TOOL` and
  `AGTK_FINISH_TOOL` name) and a session-start hook that runs
  `agtk cloud init` (one line and nothing else unless one of `AGTK_GH_USER`,
  `AGTK_GH_EMAIL` or `AGTK_SIGNING_KEY_B64` is set), extending `memory.yaml` and
  `no-attribution.yaml` and `lean.yaml`, and listing the `git` and `comments` review notes plus one note, one skill and a shared instruction for the documents a repo states its own rules in (`docs/THREAT_MODEL.md`, `docs/ARCHITECTURE.md`, `DESIGN.md`; ADR 0066)), `memory.yaml` (the store, its commands and the memory-first
  instruction, adoptable on its own), `no-attribution.yaml` (switches off Claude Code's
  commit, PR and session-link attribution; Claude-only, adoptable on its own), `lean.yaml` (the
  write-less-code and proportionate-defenses instructions, the proportionate-defenses review note and Claude Code's Concise output style, adoptable on its own), `maintenance.yaml`
  (`merge-dependabot` and the upstream `skill-creator`, for repos that want them), `repo-review.yaml`
  (the `repo-code-review` skill: a whole-repository review whose state lives on a git branch, written by
  its `scripts/review.py`), `usage.yaml` (a Claude `SessionStart` and a `UserPromptSubmit` hook that start the
  Collector, register the session and report prompts; opt-in, extended by no other stack), plus one stack
  per integration (`context7.yaml`, `serena.yaml`, `rtk.yaml`,
  `penpot.yaml`, `playwright.yaml`, `chrome-devtools.yaml`), and `web-development.yaml`, which extends the Penpot, Playwright and Chrome DevTools stacks and adds the hallmark and impeccable design skills
- `.github/actions/changes/` — the composite action the `changes` job of `ci-build.yml` and
  `ci-test.yml` runs: on a pull request, `affected.sh` turns off the Go or Worker jobs the paths
  changed against the default branch cannot affect
- `docs/THREAT_MODEL.md` and `docs/ARCHITECTURE.md` — this repo's own trust rules and module
  invariants; there is no `DESIGN.md`, since nothing here has a user interface
- `docs/adr/` — architecture decision records; consult before changing something an ADR already
  settled
- `docs/USAGE-MONITORING.md` — adopting the `usage` stack and what leaves the machine
- `docs/FEATURE-FLOW.md` — the feature flow (`/plan-initiative` puts an approved plan on the
  GitHub-issue backlog as an Initiative, its Features written in full and their items as stubs;
  `/detail-feature` details a Feature's items; `implement-backlog-item` implements an item
  verified by `agtk backlog verify` → review → open PR)
- `docs/releases/` — the notes of the releases made before toleo; history, not a trigger. A release
  is the merge of the release pull request `toleo release` opens from the Conventional Commit
  history. It covers both Go modules, each on its own version. For `agtk` a build stage runs
  GoReleaser, toleo tags and drafts the GitHub Release, and a ship stage signs `checksums.txt` with
  minisign in the `release` environment. The library is tagged `source/agentic-toolkit/vX.Y.Z`, ships
  no files and is never marked "Latest", the mark `agtk update` and `install.sh` read. Nobody pushes
  a tag, and a pull request title is release-note text (ADR 0059)
- `install.sh` and `source/toolkit/.goreleaser.yaml` — rendered from `selfupdate.Config` through
  the `go.vipengele.org/update` library, so the installer, the updater and the release build agree
  on the signing key and asset names. Tests compare the committed files with the render;
  `go -C source/toolkit test ./internal/cli/tests -run InstallScript -update-install-script`
  rewrites `install.sh`. Shell completion is installed through the library's `completioninstall`;
  agtk removes no completion file an earlier installer wrote, so a file at another location stays
  until the user deletes it
- `source/toolkit/internal/cli/tests/` — stack-render tests (e.g. `default_stack_render_test.go`,
  `feature_flow_stack_render_test.go`) that assert what `agtk render` writes for a given stack
- `source/worker/` — the usage ingest server, a Cloudflare Worker over a D1 database, outside the
  Go modules: `src/` (the router and its routes), `test/` (Vitest, run inside the Workers runtime),
  `migrations/` (the D1 schema) and `wrangler.jsonc`

## Definitions catalog

Adding or changing a definition means editing a file under `.agentic-toolkit/catalog/<category>/...` and, if
it should ship by default, wiring it into `.agentic-toolkit/catalog/stacks/default.yaml` (or another stack). Read
[`docs/SCHEMA.md`](docs/SCHEMA.md) first — each category has a fixed shape, and
`source/toolkit/internal/definitions` validates against it at render time. A definition no
stack lists is never opened and never reported: adding the file is not adding the definition.

## Boundaries

### Always do
- Run `make check` before considering a change to Go code done
- Run `npm --prefix source/worker run check` before considering a change to the Worker done
- Look up unfamiliar domain terms in [CONTEXT.md](CONTEXT.md) rather than guessing a synonym
- Check `docs/adr/` before revisiting a decision that already has one
- Keep a skill's `SKILL.md` under the size budget in `source/toolkit/internal/cli/tests/skill_size_budget_test.go`;
  text only a conditional branch needs goes in the skill's `references/`, read where it applies
- Add a stack-render test under `source/toolkit/internal/cli/tests/` when a stack's rendered output changes
- Update `docs/CONSUMER-GUIDE.md` and `.agentic-toolkit/catalog/skills/using-agentic-toolkit/REFERENCE.md`
  together when changing entry-manifest/stack semantics — the two describe the same
  entry-manifest-vs-Stack model from different angles (the guide is the fuller reference,
  `REFERENCE.md` is scoped to what an agent inside a consumer repo needs), and updating one
  without the other lets it silently go wrong

### Ask first
- Renumbering or superseding an existing ADR
- Changing what a released stack (`.agentic-toolkit/catalog/stacks/*.yaml`) bundles by default for existing consumers

### Never do
- Duplicate CONTEXT.md's glossary definitions elsewhere — link to it instead
- Commit secrets, API keys, or GitHub App credentials
- Hand-edit `AGENTS.md`, `CLAUDE.md`'s managed region, or anything under `.claude/`, `.agents/`
  and `.codex/` — every one of them is rendered from this catalog, and an edit there is
  overwritten by the next `agtk render`
