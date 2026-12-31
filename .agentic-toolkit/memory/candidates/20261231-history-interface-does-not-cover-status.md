---
about: "reviewloop's history interface is not enough to reproduce `loop status`: accepted_findings diffs with git, and IsAncestor and ResolveCommit cannot report a failed read"
saw:
  - source/toolkit/internal/reviewloop/history.go
  - source/toolkit/internal/reviewloop/acceptance.go
  - source/toolkit/internal/reviewloop/reviewloop.go
---

`Status` calls `ledger.acceptedFindings()` (`reviewloop.go:401`), which reads `l.repo.ChangedSince`
and `l.repo.ChangedLines` (`acceptance.go:212-213`), outside `history`. A git error only omits the
two fields. `IsAncestor` returns a bare bool (`history.go`), so a second implementation over a
network that answers false on a failed request makes `rewritten` (`ledger.go:538`) call the ledger
lost, and `status` then answers `next: review`.

The pr phase's head is the branch tip on origin (`home.go:157`), never the checked-out HEAD, and it is
read after the ledger (`ledger.go:505-520`); a head read before the ledger can predate a commit the
ledger names.
