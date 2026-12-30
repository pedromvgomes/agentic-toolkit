---
about: "appliedByTrustedApp and access.write hold as described, at new lines"
saw:
  - source/toolkit/internal/backlog/verify.go
targets: bot-login-suffix-differs-by-api
verdict: still-true
---

appliedByTrustedApp is at `verify.go:306-311`; the non-User skip in access.write is at `verify.go:328-331`.
The pr-review-resolver reference file was not re-checked.
