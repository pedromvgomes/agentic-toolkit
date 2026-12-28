# The ingest contract is a versioned JSON Schema both sides test against

Amended by `docs/adr/0058-usage-is-collected-from-claude-codes-opentelemetry-export-through-a-local-collector.md`: the contract is changed in place, rows are keyed on `request_id`, and a rejection is not recoverable from a transcript.

The Collector and the Worker are built in separate Features and share one wire format. Neither
may inherit a contract it had no part in, and neither may drift from it without a test failing.
The contract is a JSON Schema with example batches under `contracts/usage-ingest/v1/`, outside
the Go module, so the Worker's tests load the same files the Collector's do. The Go row type does
not generate it and the Worker does not own it.

## Decision

**The schema is the source of truth.** `contracts/usage-ingest/v1/` holds the batch, response and
login schemas, the token format (`token.md`), and `examples/valid/`, `examples/invalid/` and
`examples/tokens.json`. The batch envelope carries `schema_version`. A change that a v1 Worker
would misread adds `v2/` beside `v1/`; both stay testable while a Worker still accepts the older one.
A change a v1 reader ignores is additive and stays in `v1/`, because `additionalProperties` is open.

**Routes sit under the endpoint the ingest token names** (which may carry a path prefix): `POST
/v1/ingest` with `Authorization: Bearer <token>`, and `POST /v1/login/device` and `POST
/v1/login/token`, which follow RFC 8628's device flow (`device_code`, `user_code`,
`verification_uri`, `expires_in`, `interval`, and the errors `authorization_pending`, `slow_down`,
`access_denied`, `expired_token`). The login routes are proposed by the Collector's Feature and
reviewed by the Worker's owner before they are relied on.

**A row on the wire omits the working directory.** The `project` and `repo` the Collector derived
from it are what a drill-down groups by, and an absolute path can carry a username and a
directory layout. The row keeps `git_branch`: several sessions can run on one branch, and a branch
is a grouping a reader navigates by. Nothing else of a session's content is sent: no prompt, no
message text, no file content and no tool input.

**A request is bounded.** A batch carries at most 500 rows and at most 1 MiB of body. The
Collector splits an Outbox batch that exceeds either into several requests and acknowledges the
Outbox batch only after every part is accepted.

**Every 2xx answers with the token's state.** The response is `{schema_version, accepted,
rejected: [{session_id, message_id, reason}], token: {state, expires_at}}`, with `state` one of
`active` or `expiring` and `expires_at` an RFC 3339 time or null. A 401 may carry the same object
with `state: revoked`. A 2xx never reports `revoked`.

**Rows the endpoint rejects are acknowledged and never retried.** A row rejected by the contract is
invalid for that version and re-sending it cannot succeed, so the Outbox batch is dropped, the
rejects are written to a bounded `rejected.log` in the usage state directory, they are counted in
`agtk usage status` and the run exits with its own code. A transport error, a 5xx and a 429 keep the
batch and retry with backoff. A 401 or 403 stops the run with a message that names the token's
source, never its value, and keeps the batch.

**Only a valid response counts as an answer.** A 2xx whose body does not parse as the response
schema, or whose `accepted` plus `rejected` does not equal the rows sent, is a transport failure:
the batch stays and is retried, because a proxy or captive portal can answer 200. A 400 or 422
halves the request and sends each half, to isolate the rows the Worker refuses: a request of one
row refused with 400 or 422 is rejected with that status as the reason, and rows the Worker
accepts in a half are stored. The halving is capped per send (`maxRefusalSplits`, 32), so a
Worker that refuses everything is not bisected down to single rows; the rows of the request that
exhausts the cap are rejected with its status. Rejecting the whole request instead was
considered and refused: one malformed row would discard every valid row posted with it. The
Worker may therefore receive the halves of a request it refused, so refusing a request has no
side effects on its rows: it stores nothing from a refused request. A
413 halves the request and retries down to one row. A 404 or 405 means the endpoint is wrong and
stops the run as misconfigured with the batch kept. A 429 honours `Retry-After`, capped at 30
seconds. Rejects are written to `rejected.log` only when their Outbox batch is acknowledged, so a
retry does not log them twice, and a reason is truncated and has the token's secret removed before
it is written. Rows sent without the Outbox have no batch, so their rejects are logged when they are
answered.

**An empty batch is valid and authenticated.** `agtk usage status` probes the endpoint with a batch
of zero rows, which proves reachability and the token in one request and writes nothing. Each probe
counts against the per-key rate limit of ADR 0027.

**The token travels only over TLS.** A plain `http://` endpoint is refused unless its host is
loopback. The credential, its format and where it is stored are ADR 0042.

## Considered options

**Generate the schema from the Go structs.** Rejected. The Worker could not evolve the contract
without editing Go, and the Go row type would become the wire format by accident, so a rename in
the parser would break ingest.

**Describe the contract in prose only.** Rejected. Each side would write its own checks and the
drift would show up only against a deployed Worker.

**Keep a batch that has a rejected row.** Rejected. One permanently invalid row would block every
row behind it, and the Outbox's size cap would eventually stop new rows from being staged.

## Consequences

- A JSON Schema validator becomes a test dependency of the Go module.
- A contract change is a visible diff under `contracts/`, reviewed by whoever owns the Worker.
- A row the Worker rejects is lost from the Outbox and recoverable only from the `rejected.log`
  entry and the Transcript; a systematic mismatch is visible in `agtk usage status` rather than
  silent.
