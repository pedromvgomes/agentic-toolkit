---
about: "CI and make test run the Go suite with -count=1, so a contracts-only change cannot replay a cached pass"
saw:
  - Makefile
  - .github/workflows/ci-test.yml
targets: go-test-cache-ignores-the-contracts-directory
verdict: now-false
---

`Makefile` `test:` runs `$(GO) test -count=1 ./...` and `.github/workflows/ci-test.yml` runs
`go -C source/toolkit test -count=1 ./...`. `git log -S'count=1' -- Makefile` shows the flag arrived
with "ci: run only the jobs a change can affect" (716f60b6), so it is not specific to `agtk-rules`.
`usageingest/contract_test.go`, `usagetoken/token_test.go` and `usagerow/row_test.go` read
`contracts/usage-ingest/` from outside the module.

Unchecked: the claim about how `cmd/go` computes the cache key. A bare `go test` without the flag was
not tried.
