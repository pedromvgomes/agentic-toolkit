# agentic-toolkit

A toolkit for initializing repositories with shared agent assets — skills, agents, rules, instructions, commands, hooks, MCP configs — across multiple agentic platforms. Claude Code and Codex render today; a stack opts into the ones it wants with `platforms:`.

This repository is two things in one:

- **A catalog of definitions** under `.agentic-toolkit/catalog/` plus a set of shareable **stacks** under `.agentic-toolkit/catalog/stacks/` that bundle them — the reusable assets that consumer repos extend.
- **A CLI (`agtk`)** that consumer repos run to render the chosen stacks into their target platform's native layout.

A consumer repo opts in by committing an entry manifest at **`.agentic-toolkit/manifest.yaml`**: it composes one or more shareable stacks (URLs to other repos' `.agentic-toolkit/catalog/stacks/*.yaml`) and optionally adds project-local definitions on top, and its lockfile `.agentic-toolkit/lock.yaml` pins what they resolved to. See [docs/CONSUMER-GUIDE.md](docs/CONSUMER-GUIDE.md) for the full walkthrough.

## Install

The installer downloads the latest release archive for your platform, verifies its sha256 against the release's `checksums.txt`, checks that file's minisign signature, and drops `agtk` on `$PATH`. No Go toolchain required. The signature check needs `minisign` on the machine; without it the install stops unless you set `AGTK_ALLOW_UNSIGNED=1`, which installs on the checksum alone.

```bash
curl -fsSL https://raw.githubusercontent.com/pedromvgomes/agentic-toolkit/main/install.sh | sh
```

The script also installs shell completion for the shell named by `$SHELL` (`zsh`, `bash`, `fish` or `powershell`) by running `agtk completion <shell>` and writing the result where that shell loads completions from: for zsh, brew's `share/zsh/site-functions/` when it is writable, otherwise `~/.zsh/completions/` (with a hint to add it to `fpath`); for bash, `${XDG_DATA_HOME:-~/.local/share}/bash-completion/completions/`; for fish, `${XDG_CONFIG_HOME:-~/.config}/fish/completions/`. A failure to install completion is a warning and does not fail the install. Opt out with `AGTK_NO_COMPLETION=1`.

Environment overrides:

- `AGTK_VERSION=v0.1.0` — pin a specific tag instead of the latest release. Releases older than v0.22.1 carry no signature, which this installer requires, so it cannot install them; download the archive from the release page and check it against `checksums.txt` by hand.
- `AGTK_INSTALL_DIR=$HOME/bin` — pick the install dir. Default: `~/.local/bin`.
- `AGTK_BASE_URL=https://github.example.com` — the server releases are downloaded from. Default: `https://github.com`.
- `AGTK_ALLOW_UNSIGNED=1` — install on the checksum alone when `minisign` is not installed. It does not skip a missing signature file.
- `AGTK_NO_COMPLETION=1` — skip the shell-completion install.

After install, `agtk update` upgrades in place from the same release archives — no `curl | sh` needed for follow-ups.

These two are the whole of it: the installer and `agtk update`. `go install` is not a supported
path and cannot work — `go.mod` lives at `source/toolkit/go.mod` while declaring the module path
`github.com/pedromvgomes/agentic-toolkit`, and the Go toolchain fetches a module in a
subdirectory only when the declared path is the repo root plus that subdirectory. Keeping the
declared path short is what stops every import repeating `source/toolkit`, and `agtk` is a
binary rather than a library, so nothing is given up: every package of its module is `internal/`, and
its release tags stay plain semver instead of needing a `source/toolkit/` prefix. The Go code other
programs import is a second module, `go.pedromvgomes.dev/agentic-toolkit`, in `source/agentic-toolkit/`.

### Importing the library

```sh
go get go.pedromvgomes.dev/agentic-toolkit
```

Its `github` package reads pull requests and issues and writes labels with a token you supply, and its
`backlog` package lists, verifies and moves backlog items. It reads no environment variable or file of
its own.

## What you get

- **Definition catalog** under `.agentic-toolkit/catalog/` covering nine typed categories: `skill`, `agent`, `command`, `rule`, `instruction`, `hook`, `mcp`, `setting`, `workflow`. See [`docs/SCHEMA.md`](docs/SCHEMA.md) for shapes.
- **Shareable stacks** under `.agentic-toolkit/catalog/stacks/` that bundle catalog definitions for consumers to extend: `default.yaml` (the feature flow, the workflow-agnostic skills, the plan-approval instruction, the `caller-named-tools` instruction, which sends questions, plans and the final report through the tools `AGTK_ASK_TOOL` and `AGTK_FINISH_TOOL` name, the skills that write a repo's `docs/THREAT_MODEL.md`, `docs/ARCHITECTURE.md` and `DESIGN.md` with the instruction and review notes that read them, and a Claude `SessionStart` hook that runs `agtk cloud init`; the hook prints one line and does nothing unless one of `AGTK_GH_USER`, `AGTK_GH_EMAIL` or `AGTK_SIGNING_KEY_B64` is set), `memory.yaml` (the memory store, its commands and the memory-first instruction — extended by `default.yaml`, and adoptable on its own), `no-attribution.yaml` (switches off the commit trailer, PR line and session link Claude Code adds to published text; Claude-only, and extended by `default.yaml`), `lean.yaml` (an instruction to write the least code that fully solves the task, one to keep defensive code proportionate to what an attacker could gain, and Claude Code's Concise output style; the style is Claude-only, and the stack is extended by `default.yaml`), `maintenance.yaml` (skills only some repositories want: `merge-dependabot` and the upstream `skill-creator`; not extended by `default.yaml`, adopt it alongside), `repo-review.yaml` (the `repo-code-review` skill, which reviews a whole repository in a resumable Claude Code Workflow and files what it confirms as issues; Claude Code only, not extended by `default.yaml`), `usage.yaml` (two Claude Code hooks that measure a repo's sessions' token use, see [docs/USAGE-MONITORING.md](docs/USAGE-MONITORING.md); Claude-only, opt-in, extended by no other stack), and one stack per integration — `context7.yaml`, `serena.yaml`, `rtk.yaml`, `penpot.yaml`, `playwright.yaml`, `chrome-devtools.yaml` — and `web-development.yaml`, which extends the Penpot, Playwright and Chrome DevTools stacks and adds the hallmark and impeccable design skills.
- **`agtk` CLI** with `init`, `lock`, `fetch`, `plan`, `render`, `sync`, `status`, `memory`, `config`, `update`, `version`. Run any subcommand with `--help` for flags; `--config`, `--source` and `--stack` go after the subcommand.
- **Lockfile-driven workflow.** `agtk lock` resolves the entry-point stack's `extends:` graph to commit SHAs; `agtk fetch` hydrates the cache deterministically; `agtk render` writes Claude Code's expected layout under `.claude/`. `agtk sync` collapses all three into one command for the common case.
- **Feature flow.** `/plan-initiative` plans a request on opus without reading the codebase, has its draft reviewed by a second model, and puts the approved plan on the backlog as an Initiative whose Features are written in full, with a mockup of every screen, and whose items are stubs. `/detail-feature owner/repo#N` details every item of a Feature on opus; `detail-backlog-item` details one item, or saves mid-work progress as an issue. `/implement-backlog-item owner/repo#N` — or the Factory, on an item it or a person queued — verifies the item with `agtk backlog verify`, marks it `agtk:in-progress`, lands one task per subagent on sonnet, reviews in a capped loop, opens the PR with its `Closes` lines and flags the later items its work made stale. The flow ships in the `default.yaml` stack, which also sets the session's default model to sonnet. See [docs/FEATURE-FLOW.md](docs/FEATURE-FLOW.md).
- **Workflow definitions.** `workflows/` is a ninth definition category holding hatua-format workflow documents. They render nothing; `agtk workflow show <id> --json` prints the one a repository resolves to and `agtk workflow schema` prints the JSON Schema of that output.
- **Repo-resident memory.** `agtk memory` manages a committed store of durable notes about the consumer's own codebase — invariants, rationale, gotchas, dead ends — each anchored to the content it was derived from, so a note that has gone stale says so. Deterministic and model-free, hence safe in hooks and CI. See the memory section of [docs/CONSUMER-GUIDE.md](docs/CONSUMER-GUIDE.md).
- **Auto-update** that checks GitHub releases in the background (a release build, outside CI, at most once per `auto_update.check_interval`; switch it off with `auto_update.enabled: false` or `AGTK_NO_UPDATE_CHECK`) and self-replaces from the signature-verified archive when you run `agtk update`. `agtk config show` lists the user configuration.

## Repository layout

```
agentic-toolkit/
  source/toolkit/       # the agtk Go module
    go.mod, go.sum      # the module root: agtk's `go` commands run here
    .goreleaser.yaml    # release-time build matrix (darwin/linux × amd64/arm64)
    cmd/agtk/           # CLI entrypoint
    internal/           # CLI implementation (private packages)
    tools/              # code generators run via `go generate`
  source/agentic-toolkit/ # the library Go module: rules agtk and the Factory's server share
  source/worker/        # the usage ingest server, a TypeScript Cloudflare Worker
    src/                # the router and its routes
    test/               # tests, run inside the Workers runtime
    migrations/         # D1 database migrations
  docs/                 # guides, ADRs, release notes, SCHEMA.md and CONFIG-SCHEMA.md
  .agentic-toolkit/     # the Toolkit namespace
    manifest.yaml       # this repo's entry manifest, and lock.yaml beside it
    code-review/        # review manifest and review notes
    definitions/        # definitions only this repo uses
    memory/             # the memory store
    catalog/            # what the repo publishes
      skills/           # skill definitions
      instructions/     # CLAUDE.md / AGENTS.md sections
      ...
      stacks/           # shareable stack manifests for consumers to extend
        default.yaml
        memory.yaml
        context7.yaml
        serena.yaml
        ...
  install.sh            # generated by installscript (curl | sh entry point); rewrite with -update-install-script
```

## Building from source

Requires Go 1.26+. Neither Go module is at the root, and the `go.work` that builds them together is
never committed: `make build` runs `toleo init` to generate it when it is missing, so it needs
[toleo](https://github.com/pedromvgomes/toleo). `make install` uses `go.work` when it is there, and
otherwise builds from `go.mod` alone. That works only when the library version `go.mod` requires
holds all the library code `agtk` uses; between releases it may not, and then `toleo init` has to run
first. Use the Makefile so the binary is stamped with `git describe`:

```bash
make build      # writes ./bin/agtk
make install    # go install with the same ldflags
```

The Worker in `source/worker` is a separate npm project that the Makefile does not cover. It needs
Node 26 or later (`.node-version` pins one) and npm 11.10.0 or later, and `npm ci` fails on an
older Node or npm. From
`source/worker`:

```bash
npm ci              # install the locked dependencies
npm test            # run the tests in a local Workers runtime
npm run check       # lint, typecheck, test and build
npx wrangler dev    # serve it locally, with GET /health reporting on its database
```

None of these needs a Cloudflare account.

## Releases

The two Go modules are released on their own versions. `agtk`'s are git tags in semver form: `v0.1.0`, `v1.2.3`. The library's are `source/agentic-toolkit/vX.Y.Z`, its releases carry no files, and none is ever marked "Latest", the mark `agtk update` and `install.sh` read. [toleo](https://github.com/pedromvgomes/toleo) makes them (ADR 0059): it opens a release pull request from the Conventional Commit history, and merging it runs the build stage, which for `agtk` runs GoReleaser at the release commit; toleo then tags it and creates a draft GitHub Release, and the ship stage signs `checksums.txt` with minisign in the `release` environment (`checksums.txt.minisig`) before the Release goes public. Nobody pushes a tag, and a tag pushed by hand releases nothing. A pull request title is release-note text, because squash merge makes it the commit subject. `docs/releases/` is the history of earlier releases.

Consumer repos pin to a tag, branch, or commit SHA — same convention GitHub Actions uses (e.g. `extends: github.com/pedromvgomes/agentic-toolkit.git/.agentic-toolkit/catalog/stacks/default.yaml@v0.30.0`).
