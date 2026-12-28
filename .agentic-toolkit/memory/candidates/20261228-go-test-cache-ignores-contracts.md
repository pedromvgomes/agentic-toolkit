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
contracts-only change does not invalidate a cached pass. `ci-test.yml` uses `setup-go` with
`cache: true` and runs `go test ./...` without `-count=1`.

Inferred, not observed: whether the restored CI cache actually holds a test result for this package.
