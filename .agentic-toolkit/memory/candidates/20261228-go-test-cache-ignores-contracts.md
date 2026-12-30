---
about: "go test's result cache does not track the contracts/ files the ingest contract test reads, since they sit outside the module root"
saw:
  - source/toolkit/internal/usageingest/contract_test.go
  - contracts/usage-ingest/**
  - .github/workflows/ci-test.yml
---

`contract_test.go:23` reads `../../../../contracts/usage-ingest/v1`, outside the module root
`source/toolkit`. `$(go env GOROOT)/src/cmd/go/internal/test/test.go:2049-2063` (go1.27.5) skips
stat/open entries outside `a.Package.Root` ("Do not recheck files outside the module"), so a
contracts-only change does not invalidate a cached pass. `ci-test.yml` and the Makefile's `test` target run `go test` with `-count=1`, so only a `go test`
run by hand without it can replay such a cached pass.
