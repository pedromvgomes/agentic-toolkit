---
name: unreadable-candidates-surface-in-four-places-and-parsing-stays-strict
kind: gotcha
description: A candidate that does not parse (e.g. an unquoted colon in about:) is named by lint, candidates and curate and counted by stats, never curated or cleared; parsing stays strict on purpose.
anchors:
  - path: source/toolkit/internal/memory/candidate.go
    blob: 9392281d59b9
  - path: source/toolkit/internal/memory/lint.go
    blob: 69162c090427
  - path: source/toolkit/internal/memory/stats.go
    blob: e3c5800ed85e
  - path: source/toolkit/internal/cli/memory.go
    blob: d00be14f3de8
  - path: source/toolkit/internal/curator/curator.go
    blob: daf522607029
  - path: .agentic-toolkit/catalog/agents/memory-explorer/AGENT.md
    blob: 7b665923ff0f
  - path: .agentic-toolkit/catalog/skills/open-pr/SKILL.md
    blob: 156a44b4bf3b
confidence: verified
---

An unquoted colon inside `about:` is invalid YAML and the candidate drops out of `LoadCandidates`.
Every load failure is a `*memory.UnreadableCandidateError` carrying the file
(`memory/candidate.go:105-112`, produced in `LoadCandidates`, `:120`). Where it is reported:

- `agtk memory lint`: `Store.LintCandidates` (`memory/lint.go:117`) makes an "unreadable
  candidate: ..." issue and the CLI appends it (`cli/memory.go:525`), so lint exits non-zero
  (test `cli/tests/memory_test.go:389`).
- `agtk memory candidates`: text mode prints `unreadable:` lines (`cli/memory.go:1114`); `--json`
  carries an `unreadable` list beside `candidates`, never null (`cli/memory.go:1079`,
  `cli/jsonout.go:199`). `staged` counts both; a consumer of `.candidates[]` alone sees only
  the readable ones (test `memory_test.go:1239`).
- `agtk memory stats`: `candidates` counts every `*.md` in the directory (`memory/stats.go:93-101`).
- `agtk memory curate`: `Run` re-reads candidates after the child ends (`curator.go:637`), lists
  them in `Result.Unreadable` and returns `unreadableErr` (`:655-656`, `:683`), dry
  runs included; the CLI prints them (`cli/memory.go:1366`). The curator is told not to
  touch them (`prompt.md:13-16`, test `curator/tests/unreadable_test.go:185`), a limited run skips
  and counts them (`curator.go:740`, `:781`), a backlog run does not fail for leaving one
  (`verify.go:215`), and clearing never removes one (`curator.go:642`, test `unreadable_test.go:118`).

Parsing stays strict: `ParseCandidate` (`memory/candidate.go:85`) decodes with `yaml.Strict()`,
because a typo'd key would otherwise be dropped silently and a candidate that lost `targets:` would
read as a new finding instead of a re-check (`candidate.go:79-84`).

Writers are told to quote: `memory-explorer/AGENT.md:183-186`; `open-pr/SKILL.md:98-100`, with the
writer running `agtk memory lint` after staging (`:102-109`).
See also [[lint-excludes-unreadable-candidates-from-verification]].
