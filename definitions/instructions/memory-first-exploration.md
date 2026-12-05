---
description: |
  Before answering any question about why the codebase is the way it is — invariants,
  rationale, gotchas, dead ends — the agent delegates to the `memory-explorer` agent, so
  an exploration already paid for is not paid for twice.
requires:
  - agents/memory-explorer
---

## Memory-first exploration

This repo can keep a memory store of durable facts that cost real exploration to learn. It pays off
only if consulted before the exploration is repeated. `agtk memory stats` says where it is and
whether it holds anything; `memory.root` is configurable, so never assume a path.

While the repo has a store, delegate these to the `memory-explorer` agent before answering from your
own reading:

- why something is built the way it is
- what breaks if you change X
- what constrains a piece of code
- whether an approach has already been tried and abandoned

A stale or missing note is still a reason to delegate: re-verifying and re-staging is the explorer's
job.

The one exception is a repo that has not adopted memory. Read `agtk memory stats` as one of three
outcomes, not two:

| What you see | Meaning | Do |
|---|---|---|
| `agtk` is not installed | nothing to consult | explore normally |
| exit 0 and `notes: 0` | the store is empty | explore normally |
| **a non-zero exit** | the command could not answer | **say so and keep delegating** |

A non-zero exit is not evidence of no memory: `agtk memory stats` refuses when it cannot read the
entry manifest (a YAML typo is enough), so the fullest store with one broken line looks the same as
no store. Report what it printed on stderr and treat the store as present but unreachable; fixing
the manifest is the user's call. Do not decide by looking for a path, and do not infer it from the
session-start digest, which is silent for an empty store and an unconfigured hook alike.

Do **not** delegate code *location* ("where is X", "what calls Z", a signature): grep, the LSP and
serena answer those faster, and the store does not keep them.

You never write to the store. The explorer stages findings into `candidates/`; a curator promotes
them. Never hand-edit a note or `INDEX.md`; `agtk memory index` generates it.
