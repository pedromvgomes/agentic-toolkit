# Usage stack probe

Does the first model request of a Claude Code session become a row when the machine is set up with
`agtk monitor init` and the rendered `usage` stack? `probe.py` runs a real `claude -p` in a
temporary home, against a stub model API and a stub ingest service, and compares the request ids
the model stub issued with the rows the ingest stub received. The collector is started by the
stack's session-start hook only; the script never runs `monitor start`.

## Run

Needs `claude`, Go and git on `PATH`. No real credential or endpoint is used: the API key and the
ingest token are made up, and every proxy variable names a dead port.

```bash
python3 -I docs/spikes/usage-stack-probe/probe.py
```

It exits 0 when the first request became a row, and stops the collector it started.

## Findings

Measured in a cloud session, Linux x86_64, Claude Code 2.1.358, under `claude -p`. Six runs gave
the same result.

| Question | Finding |
|---|---|
| Does the session's first request become a row? | Yes. The model stub issued one request id, `req_stub_1`, and the ingest received a row with it. |
| What the row carries | `input_tokens` 11 and `output_tokens` 2, the stub's figures; `model` `claude-opus-5-6`; `repo` and `project` `acme/widget`, from the checkout's origin; `monitoring_environment` `LOCAL`; `harness_version` `2.1.358`. |
| `monitor status` after the session | One registered session, 0 batches pending, no failed forward, no row dropped, lost or rejected, `verdict: collection works`. |

## Not established

- An interactive session. Every measurement ran under `claude -p`.
- A session whose first turn makes several model requests, or starts subagents: the stub answers
  one short text turn, so each run made one request.
- The real model API and a real ingest service.
- A machine with managed settings.
