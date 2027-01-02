---
about: "a one-shot caller of prwait.Poll must check Result.Err and the verdict: a failed or ended poll leaves empty failing and pending lists"
saw:
  - source/agentic-toolkit/prwait/prwait.go
---

`step` returns verdict "" (or cap-reached when `Options.Cap` is 0) with `Result.Err` set on a first
failed read, and `take` returns closed without judging a pull request that is not open. Both leave
`Failing`/`Pending` empty, which reads as green. A head with no checks yields verdict "" and one
pending `Item{Kind: "none"}`. A non-empty `Options.Viewer` skips `ReadViewer`, which an App
installation token is refused. `judge` and `current` (superseded runs) are unexported.
