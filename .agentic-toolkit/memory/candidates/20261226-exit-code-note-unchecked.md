---
about: "exit-code and help-stream note not re-checked"
saw:
  - source/toolkit/internal/cli/tests/help_probes_test.go
targets: agtk-exit-codes-and-help-stream-are-read-by-hooks-and-skills
verdict: unchecked
---

Read while detailing a session-registration command; its stale anchors were outside that task, so
none of its pointers were re-read.
