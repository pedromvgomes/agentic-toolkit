---
about: "loop raise is guarded by terminals on stdin and stdout, which an agent's pty wrapper would satisfy"
saw:
  - source/toolkit/internal/cli/codereview_loop.go
  - source/toolkit/internal/reviewloop/reviewloop.go
---

`agtk code-review loop raise` refuses unless `inv.Env.IsTerminal` is true for both stdin and stdout (`codereview_loop.go`, the raise spec). An agent's shell tool has neither, so it cannot lift a phase's cap, but a pty wrapper (`script`, `expect`, a Python pty) would satisfy the check: the guard stops ordinary agent use, it does not authenticate a person. Beyond that guard the ledger records each raise (`raised` in the ledger, validated by the shape check in `reviewloop`), so a raise is auditable; and the cap a phase starts with is fixed when the ledger is created, `begin --max` only lowers it, and nothing but `raise` lifts it. A ledger opened with a mistaken `--max 1` therefore stays capped until a person raises it.
