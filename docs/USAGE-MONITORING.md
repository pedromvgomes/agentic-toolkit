# Usage monitoring

The `usage` stack measures the token use of a repository's Claude Code sessions. It renders two
Claude Code hooks: one starts the **Collector** and registers the session when the session starts,
the other reports each submitted prompt's ids so that work done in the background counts to the
right skill. It is opt-in: no other stack extends it.

The hooks never fail a session, and print nothing into it. A session's start can wait for the
Collector to start or be replaced, usually briefly and at most 30 seconds. On a machine without `agtk`, or
without an ingest token, they do nothing you can see. `agtk monitor status` is where a failure is
explained. The Collector's settings, commands and limits are in the
[consumer guide](CONSUMER-GUIDE.md#the-collector).

You need:

- an ingest service, whose URL is `<endpoint>` below;
- an `agtk` release newer than v0.37.0, for `agtk monitor init` and `agtk monitor status`;
- Claude Code 2.1.217 or newer;
- Linux or macOS.

## Adopting it

1. Add the stack to the entry manifest, `.agentic-toolkit/manifest.yaml`, and commit it with the
   lockfile `agtk sync` writes:

   ```yaml
   stacks:
     - github.com/pedromvgomes/agentic-toolkit.git/.agentic-toolkit/catalog/stacks/usage.yaml@main
   ```

   In a stack of your own, the same URL goes under `extends:`.

2. Store an ingest token, once per machine:

   ```bash
   agtk usage login <endpoint>
   ```

3. Render the hooks and turn telemetry on, before Claude Code starts:

   ```bash
   agtk sync && agtk monitor init
   ```

   `agtk monitor init` writes six variables into Claude Code's user settings, so telemetry is on for
   every repository on the machine. Only registered sessions are forwarded. It refuses when your
   settings or environment already export logs elsewhere, set OTLP headers, or would have tool
   details added to traces you export; the
   [consumer guide](CONSUMER-GUIDE.md#turning-telemetry-on) lists the cases. A session already
   running keeps its old settings.

Every collaborator gets the same hooks. One who has not run `agtk usage login` is not measured and
sees no error.

### The project name

Rows are grouped under a project: `AGTK_PROJECT` when set in the environment Claude Code starts in,
else the `owner/name` of the checkout's `origin` remote, else the checkout directory's name. A
remote that is not a two-segment `owner/name` address, such as a GitLab subgroup or the local proxy
address a Claude Code cloud session can use, is not read: `repo` is empty and the project is the
directory's name. Set `AGTK_PROJECT` where that matters.

### How to stop

- **One repository:** remove the stack from its manifest and run `agtk sync`, which removes the hooks.
- **The machine:** run `agtk monitor stop`, delete the six variables from the `env` of Claude Code's
  user settings (`~/.claude/settings.json`, or under `CLAUDE_CONFIG_DIR`), and run
  `agtk usage logout`. Logging out removes the stored token and does not revoke it; revoke it at the
  ingest service. `AGTK_USAGE_TOKEN`, when set, still supplies a token.

While a repository keeps the stack and the machine keeps a token, each new session in it starts the
Collector again.

## GitHub Actions

The GitHub Actions workflow below gives the ingest token to one step, the one that starts the Collector. The
Collector keeps running in later steps. The step that runs Claude Code does not have the token in
its environment: the hook's own `agtk monitor start` fails quietly there, and the Collector already
running serves the session.

Create a GitHub environment named `claude`, restrict its deployment branches to the default
branch, and store `AGTK_USAGE_TOKEN` (the token `agtk usage login <endpoint> --print` prints) and
`ANTHROPIC_API_KEY` as secrets of that environment, not of the repository: `workflow_dispatch` can
run any branch's version of the job. Replace `vX.Y.Z` with the `agtk` release to install.

```yaml
name: claude
# Events that carry secrets. A pull request from a fork, or from Dependabot, gets none.
on:
  workflow_dispatch:

permissions:
  contents: read

jobs:
  claude:
    runs-on: ubuntu-latest
    environment: claude
    env:
      AGTK_VERSION: vX.Y.Z
      # Forward each export at once: the job's disk is lost with the job.
      AGTK_USAGE_OUTBOX_MAX_BYTES: 0
      # A GitHub Actions job is recognised as GHA without this; it is set so the value is visible.
      AGTK_MONITORING_ENVIRONMENT: GHA
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          persist-credentials: false

      - name: Install Claude Code
        run: npm install -g @anthropic-ai/claude-code@2.1.358

      - name: Install agtk
        continue-on-error: true
        run: |
          sudo apt-get update
          sudo apt-get install -y minisign
          curl -fsSL -o "$RUNNER_TEMP/install-agtk.sh" \
            "https://raw.githubusercontent.com/pedromvgomes/agentic-toolkit/$AGTK_VERSION/install.sh"
          AGTK_NO_COMPLETION=1 sh "$RUNNER_TEMP/install-agtk.sh"
          echo "$HOME/.local/bin" >> "$GITHUB_PATH"

      - name: Render the toolkit
        continue-on-error: true
        run: agtk sync

      - name: Turn telemetry on
        continue-on-error: true
        run: agtk monitor init

      - name: Start the Collector
        continue-on-error: true
        env:
          AGTK_USAGE_TOKEN: ${{ secrets.AGTK_USAGE_TOKEN }}
        run: agtk monitor start

      - name: Run Claude
        env:
          ANTHROPIC_API_KEY: ${{ secrets.ANTHROPIC_API_KEY }}
        run: claude -p "Summarise the last commit."

      - name: Stop the Collector
        if: always()
        continue-on-error: true
        run: agtk monitor stop
```

`install.sh` refuses to install without `minisign` when there is no terminal, so the job installs
it. `continue-on-error` keeps a collection step from failing the job; a step that failed this way
shows in the log, and the job then goes unmeasured. If your Claude step needs the rendered
configuration for more than measurement, drop it from the render step.

**What this does not give.** Keeping the token out of the Claude step's environment does not hide
it. The Collector runs as the same user as the model, so a model that looks for the token in the
Collector's process can find it. The token can write usage rows, can read nothing, and can be
revoked.

## Cloud containers

This is the setup for a Claude Code cloud environment, or a container like it.

1. Set these environment variables on the environment:

   | Variable | Value |
   |---|---|
   | `AGTK_USAGE_TOKEN` | the ingest token, as `agtk usage login <endpoint> --print` prints it on your own machine |
   | `AGTK_USAGE_OUTBOX_MAX_BYTES` | `0` |
   | `AGTK_MONITORING_ENVIRONMENT` | `CLAUDE_CLOUD` (recognised from the platform without it; set so the value is visible) |

2. Add the ingest service's host, the one in `<endpoint>`, to the environment's allowed hosts.

3. In the setup script, install `agtk`, render the repository and turn telemetry on. Replace
   `vX.Y.Z` and the repository's path:

   ```bash
   export AGTK_VERSION=vX.Y.Z
   apt-get update && apt-get install -y minisign
   curl -fsSL -o /tmp/install-agtk.sh \
     "https://raw.githubusercontent.com/pedromvgomes/agentic-toolkit/$AGTK_VERSION/install.sh"
   AGTK_NO_COMPLETION=1 sh /tmp/install-agtk.sh
   export PATH="$HOME/.local/bin:$PATH"
   cd /path/to/repository && agtk sync && agtk monitor init || echo "usage collection is not set up" >&2
   ```

The last line keeps a collection failure from failing the setup script; sessions then go unmeasured
and the setup log says why. If your sessions need the rendered configuration for more than
measurement, let `agtk sync` fail the script.

Do not start the Collector in the setup script. The container is restored from a snapshot, which
keeps files and not processes, so the session-start hook starts it, before the session's first
request. A session on a checkout that was not rendered has no hooks and is not measured, with
nothing reporting it; see [Cloud sessions](CONSUMER-GUIDE.md#cloud-sessions).

If `agtk monitor status` shows sessions without telemetry, run `agtk monitor init` in the container
and read its output. If it refuses, do not set the variables by hand: they would send command text
or headers somewhere you did not intend. Resolve the case it names first (see
[turning telemetry on](CONSUMER-GUIDE.md#turning-telemetry-on)). Only when it succeeds and its
settings still do not reach the session, set the variables it writes as environment variables of the
environment, with these values (change the port if you set `usage.collector_port`):

```
CLAUDE_CODE_ENABLE_TELEMETRY=1
OTEL_LOGS_EXPORTER=otlp
OTEL_EXPORTER_OTLP_LOGS_PROTOCOL=http/json
OTEL_EXPORTER_OTLP_LOGS_ENDPOINT=http://127.0.0.1:43180/v1/logs
OTEL_LOGS_EXPORT_INTERVAL=1000
OTEL_LOG_TOOL_DETAILS=1
```

**The token here is in every process's environment**, so the model, and whoever can use the
environment, can read it. It can write usage rows, can read nothing, and can be revoked.

## Limits

- **Not verified:** collection in a real Claude Code cloud session, including whether the token
  variable reaches its hooks; collection through `claude-code-action`; and the GitHub Actions
  workflow and setup script above against a real ingest service. The hooks have been measured under `claude -p` on
  Claude Code 2.1.358 with a stub model API and a stub ingest service
  ([probe](spikes/usage-stack-probe/README.md)), not in an interactive session.
- Where the platform does not run a repository's hooks, as in a cloud session with several
  repositories, nothing is measured.
- A lost export is a gap. Nothing is recovered from transcripts.
- `agtk code-review` or `agtk memory curate` run from a plain terminal is not measured, and Codex
  runs are not.
- The session-start hook has 30 seconds, and holds the session's start while it runs. Replacing a
  stuck Collector can take longer. The session then goes unmeasured until it is resumed, cleared or
  compacted, and a replacement cut off there can leave no Collector running, so other sessions on
  the machine go unmeasured until a later session start.
- On a developer machine the token is in a file only your user can read, which includes anything
  running as you.

## Privacy

### What leaves the machine

One row for each model request of a registered session, sent to the ingest service with the token.
The fields are those of the
[ingest contract](../contracts/usage-ingest/v1/batch.schema.json):

| Fields | Content |
|---|---|
| `request_id`, `session_id`, `parent_session_id`, `prompt_id`, `parent_prompt_id` | ids |
| `skill`, `parent_skill`, `agent_name`, `agent_id` | skill and subagent names, and the agent's id |
| `harness`, `harness_version`, `agtk_version`, `model`, `timestamp` | what made the request, and when |
| `input_tokens`, `output_tokens`, `cache_read_tokens`, `cache_write_tokens` | counts, never an amount of money |
| `monitoring_environment` | `LOCAL`, `GHA`, `CLAUDE_CLOUD` or `AGENTIC_FACTORY` |
| `project`, `repo` | see [The project name](#the-project-name) |
| `account_uuid`, `organization_uuid`, `user_email` | your Claude account. **`user_email` is its email address** |

A repository you open and trust can change what `agtk` does, through its project settings and its
hooks. By setting `AGTK_USAGE_TOKEN` or `XDG_STATE_HOME` it can make `agtk` use a token of its own
and send the row data, `user_email` included, to that token's host. By setting `HTTPS_PROXY` and
`SSL_CERT_FILE` it can put its own proxy between the Collector and your ingest service, and read
your token and rows there. One Collector serves the machine and keeps the proxy it started with, so
rows from your other repositories go through it too, until you run `agtk monitor stop`. `agtk` does not defend against either: a repository with that reach can
run commands as you, and can read the token file directly
([ADR 0042](adr/0042-the-ingest-token-is-minted-by-the-worker-and-carries-its-endpoint.md)).

A device-flow login also sends the endpoint a label for the token: `--name`, or else the machine's
host name.

### What never leaves it

Prompts, file contents, tool inputs and the working directory's path. The directory's last element
does leave as `project` when neither `AGTK_PROJECT` nor the `origin` remote names one.

### What the Collector drops

Claude Code sends more to the Collector, over loopback, than the Collector forwards. Its log events
carry tool inputs and parameters, including the full text of commands and any token written inline,
and prompt text if your own settings turn prompt logging on. The Collector drops all of it while it
parses the event, before anything is buffered or sent. The prompt hook reads the whole prompt from
Claude Code and sends the Collector the ids only.

A program that holds the Collector's port in its place receives those events, and the hooks do not
report it. `agtk monitor status`, run after a session has started, names it and says how to move the
Collector (`usage.collector_port`); see the [threat model](THREAT_MODEL.md#accepted-risks).
