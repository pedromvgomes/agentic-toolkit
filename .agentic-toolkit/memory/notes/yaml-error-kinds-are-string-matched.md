---
name: yaml-error-kinds-are-string-matched
kind: gotcha
description: ErrUnknownField and a ParseError's line/column are recovered by string-matching goccy's message text, so a dependency bump can silently degrade them.
anchors:
  - path: source/toolkit/internal/definitions/parser.go
    blob: dbbbb95c2c8e
  - path: source/toolkit/internal/definitions/errors.go
    blob: 23edec6d1bdf
  - path: source/toolkit/internal/stack/parser.go
    blob: b149c88e71d1
  - path: source/toolkit/internal/lockfile/parser.go
    blob: 1dcfcc5250b6
  - path: source/toolkit/internal/review/parse.go
    blob: bd9a34bd8c7c
  - path: source/toolkit/go.mod
    blob: 939bbbdcb064
confidence: verified
---

`ErrorKind` exists so callers and tests can branch without string-matching messages
(`source/toolkit/internal/definitions/errors.go:21`). Two of the paths that produce it do exactly that
against `github.com/goccy/go-yaml` (v1.19.2, `source/toolkit/go.mod:13`):

- `classifyYAMLError` (`source/toolkit/internal/definitions/parser.go:401`) returns `ErrUnknownField` only
  when the decoder's message contains the literal substring `"unknown field"`
  (`:403`); everything else falls through to `ErrYAMLSyntax`.
- `extractYAMLPos` (`parser.go:414`) reads the token position off a `*yaml.SyntaxError` when
  the error is that concrete type, and otherwise scrapes `[line:column]` out of the message
  with `yamlPosRE` (`:412`).

The same `"unknown field"` check is copied in `source/toolkit/internal/stack/parser.go:555`,
`source/toolkit/internal/lockfile/parser.go:76` and `source/toolkit/internal/review/parse.go:594`.

What breaks: a goccy upgrade that rewords its strict-mode message — or wraps it in a new error
type that is no longer a `*yaml.SyntaxError` — makes every unknown-field failure report as
`ErrYAMLSyntax` and every position collapse to `0:0`. Nothing fails to compile. Tests in
`definitions`, `stack` and `lockfile` pin the unknown-field kind (e.g.
`source/toolkit/internal/definitions/tests/parser_test.go:251`); none was found in `definitions` pinning
the position. After bumping goccy, eyeball a deliberately broken definition's error for a
`path:line:col` prefix.
