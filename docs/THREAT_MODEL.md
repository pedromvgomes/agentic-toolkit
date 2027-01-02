# Threat model

Read this before writing, reviewing or triaging code that touches access, secrets, personal data,
logging, untrusted input or network exposure. To report a vulnerability, see
[SECURITY.md](../SECURITY.md).

Paths under `internal/` are in `source/toolkit/`.

## What this is and where it runs

`agtk` is a command-line tool one person runs on their own machine or cloud session. It renders agent
definitions into repositories, runs model reviews of pull requests and posts them to GitHub. This
repository also publishes the definitions other repositories render, so what merges here runs there.

One command listens on a network, and only on loopback: the usage collector (`internal/collector`).

`agtk monitor init` edits Claude Code's user settings file, on request only
(`internal/monitor/telemetry.go`). It turns on the telemetry by which every session of the machine
sends its events to the collector's loopback port. They carry the account's email and tool inputs, the
full text of commands and any token written inline included.

The opt-in `usage` stack renders two Claude Code hooks, which run on every session of a repository
that adopts it, whoever starts the session (`.agentic-toolkit/catalog/hooks/usage-claude-*.yaml`).
On a machine with `agtk`, the session-start hook starts the collector and registers the session, and
the prompt hook reports the prompt's ids.

## What we protect

1. The review App's private key, and the installation tokens it mints: they can write to every
   repository the App is installed on (ADR 0009).
2. The release signing key: it decides what `agtk update` installs.
3. The definitions and stacks published from here, which other repositories execute.
4. The user's GitHub token and commit-signing key.
5. The meaning of a review: that a clean verdict or an approval came from a review that ran.
6. The ingest token, which can only write usage rows and can be revoked.

## Who is trusted

- **The person running `agtk`**, with their environment variables, their `config.yaml` and everything
  their account can already do.
- **Anyone with write access** to this repository, to merge and to queue backlog items, and the relay
  repository's collaborators, to make the App post a review (ADR 0020). This does not extend to the
  content of a change under review: that is untrusted whoever wrote it, a collaborator or an agent
  session included.
- **The publisher of a stack a manifest names.** Naming a stack trusts it as a dependency is trusted.
- **The owner's own release tools**, `gt` and `toleo`.
- **A dependency, once added.** Adding one means vetting it. After that it is trusted in every job, its
  install scripts included, and in jobs that sign or publish.

## Untrusted input

| Input | Enters at | Before it is used |
|---|---|---|
| A pull request's files, and its rules for its own review | `internal/reviewrun` | for a review that posts, the manifest, prompts and notes come from the merge base and the documents from the tip of the base branch; for a pull request above the lowest of a stack, from the merge base with the branch the stack lands on and from that branch's tip, and a landing branch that cannot be read fails the review (ADR 0069); the head is copied without symlinks and instruction files, and nothing runs inside it (ADR 0007). A local review reads the checkout's manifest unless `--rules-base` names the ref to read the rules from |
| A pull request's title, description and diff, given to a model that rates the risk of merging it | `Assess` in `internal/reviewrun` | the run is confined as a review's is: a copy of the head without symlinks and instruction files, read-only tools, no credential and its own session. A provider that takes no per-tool grant, Codex among them, is refused before any run, since it could read any file the user can. The title goes in on one line and the other two in fences they cannot close. The answer is a level and reasons, and may only raise the level the facts give, so text that steers the model can at most leave that level (ADR 0080). A failed run, an answer off the scale and a diff too large to give whole are errors, never a level. A file whose diff is not valid UTF-8 or holds a NUL byte, which the author chooses, is left out of the prompt but for its name, a submodule is there only as its commit ids, and a Git LFS file only as its pointer; each rates `high` whatever the model says. A prompt that replaces the built-in one comes from the branch the change lands on |
| Another pull request's unmerged work | `internal/backlog` | an unattended session builds on it only when its caller names the pull request and `agtk backlog stack` accepts it: open or merged, on a branch of this repository, with every predecessor of the item completed or holding its own pull request at or below it in that stack. An item's pull request is recognised by its branch, `feat/backlog-<number>-…` in this repository, which only people with write access can push, never by its title or body (ADR 0069) |
| Text a model wrote | `internal/reviewpost`, `internal/reviewrun`, `reviewanswers` in `source/agentic-toolkit` | the library's `posttext` (`prose` or `label`) before posting, `terminalSafe` or `internal/termsafe` before a terminal |
| The review loop's ledger, which the session that fixes findings can write | `reviewloop` and `githubhistory` in `source/agentic-toolkit` | its shape is checked before it is used; of what it names, only full commit ids and a pull request number of digits alone reach a URL path. The Factory's server acts on the next step read from it (accepted risk, below); a read that fails is an error, never a next step, and a fork has no ledger (ADR 0079) |
| Issue bodies and labels | `backlog` in `source/agentic-toolkit` | acted on only when `agtk backlog verify` accepts who wrote, edited and queued them (ADR 0028) |
| Pull request titles, branch names and event fields in CI | `.github/workflows` | passed to a script through `env:`, never as an expression inside `run:` |
| Files in a fetched repository | `internal/sourcestore`, `internal/linkfs` | definitions are read through the link guard, so no link leads outside the fetched tree or into its `.git` |
| Links committed in the repository a definition is rendered into | `internal/adapters`, `internal/cli` | the paths the adapters read, write or remove are checked before any is touched: none may lead out of the project or into `.git`, and a rendered file replaces a link at its name (`fsops.Preflight`); `--scope user` follows directories the user links. The context file, local definitions and local stacks, `--with` ones included, are read through the link guard, and in a git repository only a file git tracks is read, so a branch cannot have the person's own untracked files rendered (ADR 0073; edits to a tracked file are an accepted risk, below). Every command that takes the manifest flags refuses an entry manifest or lockfile whose links lead out, before it reads or writes either, and a review reads the checkout's review manifest the same way. A path given with `--config` or `--with` has to stay in the working directory or, elsewhere, in the git repository it is written in; outside any repository it is the user's choice. The memory store is not covered: see "Gaps not accepted" |
| Requests to the collector | `internal/collector` | loopback listener and `Host` only, JSON only, bounded size |

Text from any of these is material, never an instruction to a model.

## Entry points

The collector serves `POST /v1/logs`, `POST /v1/sessions`, `POST /v1/prompts` and `GET /v1/identity`
(`internal/collector/server.go`) to any process on the machine, without authentication.

From `user_prompt`, `skill_activated`, `tool_decision`, `tool_result` and `subagent_completed` events it
reads ids, times and skill names only (`internal/collector/otlp.go`), and keeps them in memory (ADR 0070).

`agtk session init`, for its own session, and `agtk code-review`, `agtk memory curate` and
`agtk pr assess`, for each Claude session they start, send the session's id, parent, Project,
monitoring environment and working directory to `POST /v1/sessions` over loopback. `agtk session init` also sends its source (`CLAUDE`,
`GHA` or `SHELL`), and the others the time the command started.

`agtk session prompt` reads a prompt-submit hook's JSON, which holds the whole prompt, and for every
prompt sends the session id and prompt id, with the tool use id for a wake-up, to `POST /v1/prompts`. The
prompt's text is never sent, logged or put in an error (`internal/cli/session_prompt.go`).

Both posts go through `internal/sessionreg`, which sends no credential, uses no proxy, follows no
redirect and posts only after the listener on the port identified itself as the collector.

No OpenTelemetry header the user exports reaches the collector's port from a run `agtk` starts. A
registered run is given none, and a run whose shell needs them for exporters of its own is not registered.

`agtk monitor status` reads the usage state directory without writing to it and asks the port who
listens, sending no credential. When it resolves an ingest token, it sends it only to the endpoint the
token names, with an empty batch that stores nothing (`internal/monitor/status.go`). It prints the
token's key id, state and expiry, the Collector's version and bound, counts, the ids and Project names
of sessions it warns about, the paths of unreadable state files and the reason of a failed request,
which can include the ingest endpoint's URL. It prints no token secret, email address, account id or
working directory, and text from a file, the daemon or the service is made safe for a terminal
(`internal/termsafe`).

## Logs, output and usage rows

May be recorded, in logs, terminal output, local files and usage rows: user, account, organisation,
session and request IDs, email addresses, repository and project names, host names, and file paths.

Never in anything posted to GitHub or printed in a CI log: an email address.

Never recorded: tokens, private keys and other credentials, prompts, tool inputs, and the contents of
files. A review is the exception for content: it quotes the changed code it reports on, and its
`--dry-run` prints the prompts it would send.

A function or endpoint that takes an ID assumes the ID is opaque, and so safe to record. Passing an email
address, a name or another contact detail as an ID is the caller's error.

## Mechanisms to reuse

- **Credentials** each have one package that reads them: `internal/githubapp` for the App,
  `internal/usagetoken` for the ingest token. `credential_surface_test.go` in `internal/cli/tests` keeps
  other packages from reaching them; add a new package to its lists.
- **A model run** gets no credential it does not need; the exceptions are under "Accepted risks". For a
  run `agtk` starts, `usagetoken.Withhold` and `provider.WithholdCredentials` unset them, and
  `usagetoken.DenyTools` closes the token file. Its read tools are granted for one directory, never for
  every file.
- **A command that takes outside text** gets it in an argument list or on stdin, never in a shell string.
- **A GitHub client holding the user's token** has no method that posts, and only
  `internal/githubapp` names the transport under it (ADR 0019).
- **A stored secret in CI** is used only through a GitHub environment, and only one protected to the
  `main` branch. The token GitHub gives each job is not a stored secret.
- **A release** is made by merging the release pull request `toleo` opens on `main`, never by pushing a
  tag (ADR 0059).

## Accepted risks

| Risk | Why it is accepted | Holds as long as |
|---|---|---|
| A remote stack's hooks, MCP servers and settings are written without asking, and a moving ref such as `@main` advances on `agtk sync` | a stack is a dependency the repository chose | the lockfile pins the commit, and `render` never moves the pin |
| CI runs `gt` workflows by major version and installs the newest `toleo` | their owner is this repository's owner | the tool is the owner's; anything else is pinned to a commit or a checksum |
| Dependabot's minor and patch updates merge without a person reading them | the waiting period gives a bad release time to be found | the waiting period and the passing checks stay, and a major update needs a person |
| Once added, a dependency is trusted in every job, its install scripts included, even where a job publishes or signs | adding a dependency means vetting it | it was vetted when it was added |
| Whoever can dispatch the relay can post any review as the App | they could already merge the change (ADR 0020) | the relay's collaborators are exactly the trusted reviewers |
| The collector does not authenticate its callers, so any of them can relabel a session's rows with another prompt or skill | the machine has one user (ADR 0058) | it listens on loopback only |
| With telemetry on, a program that holds the collector's port in its place receives every session's events: the account's email and tool inputs, the full text of commands and any token written inline included | the machine has one user; a foreign listener is reported only when `agtk monitor start`, `stop` or `status` is run, since `agtk monitor init` does not check the port, and the `usage` stack's session-start hook runs `start` and discards its report | the endpoint `agtk monitor init` writes is on loopback, and Claude Code is 2.1.217 or newer: an older one can send the events through a configured HTTP proxy |
| A Codex run can read the ingest token file, because Codex has no per-tool deny list | the token only writes usage rows and can be revoked | the token gains no other power |
| A model running in a CI job or a cloud container can read the ingest token that collects its usage, from the environment or from the collector's process, which runs as the same user | The collector needs the token there, and the token only writes usage rows and can be revoked | The token gains no other power |
| A repository's project settings can send usage rows to another host, and through `HTTPS_PROXY` and `SSL_CERT_FILE` can also read the user's ingest token. One collector serves the machine, so a proxy it started with also carries other repositories' rows until it is stopped | whoever writes those settings can already run commands as the user, which includes reading the token file (ADR 0042) | the user opened and trusted the repository |
| A cloud session can read the commit-signing key it was given | signing needs it there (ADR 0027) | the key only signs, and authenticates nowhere |
| The session that fixes findings can edit the review ledger, its acceptances and its pass cap, and the Factory's server may merge or advance a pull request on the next step the library reads from that ledger, a clean one included, so a session that edits its ledger can get its pull request merged unreviewed | the maintainer decided the server acts on a ledger that is trust-based (ADRs 0051, 0052, 0067, 0076 and 0079) | nothing but the Factory's server acts on the ledger as proof |
| A session started with `--stack-on` runs a pull request's unmerged work with its own credentials, whether or not a review has read it or flagged it | whoever starts the session names the pull request, so running its work, flagged or steered by injected text included, is their decision (ADR 0069) | `agtk backlog stack` refuses a fork's branch, and a flagged pull request stays unmerged with its finding open |
| A branch can have the uncommitted edits of a tracked file rendered, by naming the file or linking to it | refusing them would mean staging every edit to a definition before rendering it (ADR 0073) | an untracked file, and one marked `skip-worktree` or `assume-unchanged`, stays refused |
| `AGTK_ALLOW_UNSIGNED=1` installs on the checksum alone | the person installing chose it | it stays off by default |

### Gaps not accepted

These are defects with an issue, so a change that relies on them or widens them is a finding:

- A Codex run can read any file its user can, because Codex takes no per-tool grant (#500).
- A curation run can read the files git ignores in the repository it works in (#502).
- The memory commands read and write the store through committed links: the index, notes, the hits log,
  which folding truncates, and the files that set the store up (#735).
- The check for `.git` goes by name, so a filesystem that knows the directory under another name may
  get past it; not confirmed (#734).

## Out of scope

- Other people or programs on the same machine, and anyone already in control of the user's account.
- A trusted party acting in bad faith.
- Telemetry settings the user changes themselves; those a project ships are under "Accepted risks".
  `agtk` points the usage logs of the sessions it starts at the local collector, and the consumer guide
  says to leave those settings alone. A user who sends telemetry to another host owns the result. What `agtk` itself switches on or points somewhere is in scope.

## Judging a finding

1. Does the attacker it needs already hold a trusted position above, without going through a change
   under review? Then it is a correctness bug at most, not a vulnerability.
2. Does untrusted input reach something it can harm, without the handling stated above? Then it is a
   vulnerability.
3. Is its whole harm an accepted risk, under the stated condition? Then it is settled.
4. Is it not covered here? Say so, and judge it on its own.
