# Usage ingest contract

The wire format between the Collector, which sends usage rows, and the Worker, which stores them.
Both sides test against these files; neither generates them (ADR 0040). The ingest token is ADR
0042.

Each version is a directory. A change a v1 reader would misread adds `v2/` beside `v1/`. A
change a v1 reader ignores is additive and stays in `v1/`: every object's `additionalProperties`
is open, so a reader ignores a field it does not know.

## v1

| File | Holds |
|---|---|
| `v1/batch.schema.json` | The `POST /v1/ingest` request body and its row |
| `v1/response.schema.json` | The 2xx response body, and `$defs/unauthorized`, the body a 401 may carry |
| `v1/login.schema.json` | The device-flow bodies, one `$def` each |
| `v1/token.md` | The ingest token's format and the endpoint it carries |
| `v1/examples/valid/`, `v1/examples/invalid/` | Bodies the schemas must accept and must reject |
| `v1/examples/tokens.json` | Token vectors: valid, invalid with a reason, endpoint comparisons |

The schemas are JSON Schema 2020-12. An example's file name says which schema it is a body of:

| Prefix | Schema |
|---|---|
| `batch-` | `batch.schema.json` |
| `response-` | `response.schema.json` |
| `unauthorized-` | `response.schema.json#/$defs/unauthorized` |
| `device-request-` | `login.schema.json#/$defs/device_request` |
| `device-response-` | `login.schema.json#/$defs/device_response` |
| `token-request-` | `login.schema.json#/$defs/token_request` |
| `token-response-` | `login.schema.json#/$defs/token_response` |
| `token-error-` | `login.schema.json#/$defs/token_error` |

The contract asserts `format`, which a 2020-12 validator treats as an annotation unless told
otherwise, so a test validating against these files turns format assertion on:
`examples/invalid/` holds a timestamp that matches its `pattern` and is not a date.
`source/toolkit/internal/usageingest/contract_test.go` is the Collector's test.

## Routes

Every route is `POST`, under the endpoint the token names, which may carry a path prefix: the
token for `https://example.com/agtk` sends to `https://example.com/agtk/v1/ingest`.

| Route | Request | Answer |
|---|---|---|
| `/v1/ingest` | a batch, with `Authorization: Bearer <token>` | a response |
| `/v1/login/device` | `{client_name, label}` | 200 `{device_code, user_code, verification_uri, verification_uri_complete?, expires_in, interval}`: `device_code` 1 to 1024 visible ASCII characters or spaces; each URI printable ASCII, `https://` with no userinfo or `http://` to `localhost`, `[::1]` or `127.a.b.c`, `http://` only when the endpoint is, and the complete one on the other's origin, never null; an `https://` authority holds no `%`, and `[` `]` only around an IPv6 address; `expires_in` 1 to 86400, `interval` 1 to 3600 and below `expires_in` |
| `/v1/login/token` | `{device_code}` | 200 `{token}`, or 400 `{error}` |

The login routes are RFC 8628's device authorization and token requests, sent as JSON. A 400
`error` is `authorization_pending` (poll again after `interval` seconds), `slow_down` (add 5
seconds to the interval, then poll again), `access_denied` or `expired_token` (the flow is
over).

## Ingest

A batch is `{schema_version: 1, rows: [...]}` with 0 to 500 rows and at most 1 MiB (1,048,576
bytes) of body. The byte bound is not expressible in the schema; a sender splits a batch that
exceeds either bound. A batch of zero rows is valid and authenticated: it proves reachability and
the token, and stores nothing.

A row is one API request, keyed by `request_id`, a non-empty string. `request_id`, `session_id`,
`harness`, `harness_version`, `agtk_version`, `timestamp`, `model`, the four token counts
(`input_tokens`, `output_tokens`, `cache_read_tokens`, `cache_write_tokens`) and
`monitoring_environment` (`LOCAL`, `GHA`, `CLAUDE_CLOUD` or `AGENTIC_FACTORY`) are never null.
`parent_session_id`, `prompt_id`, `parent_prompt_id`, `skill`, `parent_skill`, `agent_name`,
`agent_id`, `project`, `repo`, `account_uuid`, `organization_uuid` and `user_email` are present
and null when unknown. A row never carries `cwd`, and the schema rejects a row that does.
`timestamp` is RFC 3339 in UTC, ending in `Z`.

`prompt_id` is the prompt the request's work belongs to, which can differ from the one in the
harness's own records, and `skill` is the skill of that work
([ADR 0070](../../docs/adr/0070-the-collector-relabels-rows-the-harness-left-without-their-skill.md)).
`parent_prompt_id` and `parent_skill` say what the parent session was doing when this session was
registered. Both are null when there is no parent, the sender was not asked to wait for it, or its
prompt is unknown. A `parent_prompt_id` with a null `parent_skill` means no skill, or none with a
known name, was active in that prompt.

Every 2xx body is `{schema_version, accepted, rejected: [{request_id, reason}],
token: {state, expires_at}}`, with `state` `active` or `expiring` and `expires_at` an RFC 3339
time or null. A 2xx body that does not validate, or whose `accepted` plus the number of
`rejected` differs from the rows sent, is not an answer: a proxy or captive portal can answer
200.

| Status | Meaning | The sender |
|---|---|---|
| 2xx | an answer | acknowledges the batch; `rejected` rows are logged and never re-sent |
| 400, 422 | the request is refused | halves the request and sends each half, to isolate the refused rows, at most 32 halvings per send; a request of one row is rejected with the status as the reason, and rows accepted in a half are stored |
| 401, 403 | the token is unknown, revoked or not allowed | stops and keeps the batch; a 401 body may be the response object with `state: revoked` |
| 404, 405 | the endpoint is wrong | stops as misconfigured and keeps the batch |
| 413 | the body is too large | halves the request and retries, down to one row |
| 429 | rate limited | keeps the batch and retries after `Retry-After`, capped at 30 seconds |
| 5xx | the Worker failed | keeps the batch and retries with backoff |

A transport error is handled as a 5xx.

The sender may send the halves of a request the Worker refused, so a refused request must have no
side effects on its rows: the Worker stores nothing from a request it answers with 400 or 422.
