---
name: new-memory-subcommand-touchpoints
kind: gotcha
description: Adding an agent-facing `agtk memory` subcommand or a lint check touches registration, the permission yaml, three literal-grant tests, docs, the explorer prompt and the INDEX header; a grant left out of the test lists is unprotected.
anchors:
  - path: .agentic-toolkit/catalog/settings/memory-permissions.yaml
    blob: 0a687f250bde
  - path: .agentic-toolkit/catalog/agents/memory-explorer/AGENT.md
    blob: 7b665923ff0f
  - path: source/toolkit/internal/cli/memory.go
    blob: 3f9810d193c3
  - path: source/toolkit/internal/memory/index.go
    blob: 44e4ee0ed4cd
  - path: source/toolkit/internal/memory/lint.go
    blob: 69162c090427
  - path: source/toolkit/internal/memory/search.go
    blob: 364ef0dd41c4
  - path: docs/CONSUMER-GUIDE.md
    blob: 87e7b7d1d3a5
  - path: docs/adr/0002-no-model-calls-in-agtk.md
    blob: 82d213ee7ac8
confidence: verified
---

`agtk memory search` went through every touchpoint:

1. Registration: a spec command in the `Commands:` list of `newMemorySpec` (`cli/memory.go:35-52`, e.g.
   `newMemorySearchSpec(manifest)`). A skill or hook that calls a new command must tolerate an older
   binary (see [[help-probe-cannot-detect-a-missing-subcommand]], [[hook-must-tolerate-an-older-agtk]]).
   The explorer has no probe: `AGENT.md` Step 2 requires `search`.
2. Grant: pre-approved commands are `stats*`, `show *`, `search*`, `candidates*`
   (`memory-permissions.yaml:7-12`); a new command prompts on every delegation until it has a
   `Bash(agtk memory <cmd>*)` entry. See [[memory-permissions-reach-the-host-session-not-the-curator]].
3. Tests pinning the list literally: `TestPreApprovedPermissionsNameCommandsThatExist`
   (`cli/tests/default_stack_render_test.go:283`), `TestTheMemoryStackRendersOnItsOwn`
   (`cli/tests/memory_stack_render_test.go:20`), `TestExtendingTheMemoryStackKeepsEveryDefaultGrant`
   (`:58`). Removing the search grant fails all three; a grant never added to their want-lists fails
   nothing. `curate` (spends money) must stay absent (`memory_stack_render_test.go:49`,
   `default_stack_render_test.go:318`).
4. Docs: `docs/CONSUMER-GUIDE.md:596-606` lists every subcommand. ADR 0002 enumerates the
   deterministic surface as `index, anchor, audit, lint, show, stats, candidates`
   (`docs/adr/0002-no-model-calls-in-agtk.md:9`); prose, untested, omits `search` and `hits`.
5. Explorer rules: `AGENT.md` Step 2 (`:87-106`) runs `search` and says not to read `INDEX.md` to
   route; Step 3 (`:108-129`) opens notes only via `show` (records the hit, prints `stale:`); search
   records neither. The `INDEX.md` header (`memory/index.go:37`) is drift-checked by lint, so edit it
   then run `agtk memory index`.
6. `lint` is two calls: `store.Lint(notes, parseErrs)` then `store.LintCandidates()`
   (`cli/memory.go:522,525`; `memory/lint.go:53`, `:117`). Candidate checks go in `LintCandidates`,
   note/index checks in `Store.Lint`, which also runs inside curator verification. Test:
   `TestMemoryLintReportsAnUnreadableCandidate` (`cli/tests/memory_test.go:389`).
7. Search's path-to-anchor matching: `coveringAnchors` (`memory/search.go:276`), `anchorCovers`
   (`:300`).
