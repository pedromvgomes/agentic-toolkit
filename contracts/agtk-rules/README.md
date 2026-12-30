# agtk-rules contract

The rules of `agtk backlog verify`, `labels`, `list` and `state` exist twice: in Go
(`source/toolkit/internal/backlog`, which decides) and in the `agtk-rules` package
(`source/rules`). Both answer the cases in `v1/`.

The Go side is `source/toolkit/internal/rulescontract`. The cases are outside the Go module, where
`go test` does not see them change, so it runs with `-count=1`.

## Cases

Each file in `v1/backlog/` is one case:

```json
{
  "description": "what the case protects",
  "steps": [
    {
      "command": "verify",
      "arguments": { "owner": "octo", "repo": "widgets", "number": 7 },
      "clock": "2026-01-02T00:00:00Z",
      "github": [{ "method": "GET", "path": "/repos/octo/widgets/issues/7", "status": 200, "body": {} }],
      "expect": { "result": {} }
    }
  ]
}
```

The steps run in order. Each carries its own exchanges.

### Arguments

| Command | Arguments | Go command line, always with `--json` |
|---|---|---|
| `verify` | `owner`, `repo`, `number`, optional `trusted_app`, `sha256` | `backlog verify owner/repo#number` |
| `labels` | optional `retired` | `backlog labels` |
| `list` | `owner`, `repo` | `backlog list --repo owner/repo` |
| `state` | `owner`, `repo`, `number`, `to` | `backlog state owner/repo#number --to to` |

An optional string that is present is passed even when empty. One that is absent is not passed.

Two values are outside what a case can hold both sides to. A `number` past 2^53 is refused by the
package as out of range, since JavaScript may already have rounded it, and Go accepts up to 2^63. An
`owner` that starts with `-` is refused by both, but Go reads it as a flag and words that refusal so.

`clock` is the time the step runs at, in RFC 3339. No answer of these four commands depends on it.

### GitHub

`github` lists every request the step makes, in the order it makes them. A request not listed, one
out of order and a listed one never made each fail the case.

- `method` and `path` match the request. The path and the query parameters are compared decoded, so
  the order of parameters and the choice of percent-encoding do not matter.
- `request`, when present, holds members of the request's JSON body, each compared as parsed JSON:
  `variables` for a GraphQL query, `labels` for an added label.
- `status` and `headers` are the answer's.
- `body` is the answer as JSON. `text` is the answer byte for byte, for one that JSON cannot carry
  unchanged, such as a lone surrogate escape.
- `leading_spaces`, when present, is how many spaces come before that answer. It is how a case
  reaches the 1 MiB both sides read of an answer.

### Expected answer

Values are compared as parsed JSON, and strings byte for byte.

- `result` is what the command prints on stdout with `--json`: `verify`'s object, trusted or
  refused; the array of `list` and of `labels`; `state`'s object, printed for a partial failure too.
- `error` is the message of a failed command, and is absent for a successful one. A `verify` refusal
  has only its `result`. An argument the command refuses has only an `error`, and no requests.

A failed `list` starts with `list the backlog of owner/repo with the token in GH_TOKEN: `, which the
package leaves out, since it holds no token.

`setState` of the package takes no repository, so it names an item in a refused number as `"#N"`,
where Go says `"owner/repo#N"`.

`state` writes through the caller's store, so the text of a failed write (`failed[].error`, repeated
in `error`) is the store's own. Go's is `GitHub answered <status> to <METHOD> <path>: <message>`,
where `message` is that of the answer's body, followed by `; ` and the detail of each of its
`errors`. A removal answered 404 is not a failure.

## Coverage

The Go test fails when a `verify` reason has no refusing case, a canonical label is not both printed
by `labels` and carried by an issue in some case, a retired label is not printed, a state label is
reported by no `list`, or a `state --to` target is in no case.

## Random comparison

`source/rules/packages/agtk-rules/compare` generates 4000 cases, takes the package's answer to each,
has Go answer the same ones and compares. It is part of the workspace's tests, and needs Go. It
compares as the cases do, the differences of wording above allowed for.

| Variable | Read by | Meaning |
|---|---|---|
| `AGTK_RULES_SEED` | the comparison | the seed of the generator. Unset, each run takes a new one. Every run prints its seed |
| `AGTK_RULES_CASES` | `TestAnswerGeneratedCases` in `rulescontract` | a directory of cases to answer, into a file `answers` beside them. Unset, the test is skipped. The comparison sets it |

To repeat a run, on the same code:

```bash
AGTK_RULES_SEED=<seed> npm --prefix source/rules test
```

A failing run prints the seed and the first case on which the two differ, as a step that holds Go's
answer. A case whose requests are not the ones `agtk` makes gets no answer from Go. A person adds a
differing case to `v1/backlog/`, which keeps it checked whatever the seed.

A run also fails when no case of it reaches one of the `verify` reasons, a trusted answer or a trusted
answer by hash.
