---
about: "the agtk-rules contract compares request paths decoded, so path escaping is checked only by the package's own tests"
saw: ["planting bugs against the random comparison"]
---

`source/toolkit/internal/rulescontract/cases_test.go` compares `URL.Path` and the parsed query, so a
login sent with `/` where `%2F` belongs passes both the shared cases and the random comparison.
`source/rules/packages/agtk-rules/test/github/go.test.ts` is what covers the escaping.
