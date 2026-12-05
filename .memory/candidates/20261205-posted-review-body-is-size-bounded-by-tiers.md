---
about: "The posted review body is rendered under three shrinking cap tiers and then a reduced body, because GitHub refuses a review body past 65,536 characters and a refused body loses the whole review, marker included"
saw:
  - source/toolkit/internal/reviewpost/body.go
  - source/toolkit/internal/reviewpost/tests/payload_test.go
---

`Body` in `body.go` renders with each entry of `capTiers` until the result is at most `bodyLimit` (60,000 characters, counted in runes), then falls back to `reducedBody`, which keeps every fixed-size notice (no-verdict line, not-checked notice, deadlock notice, Since and fallback notes) and records the longest prefix of findings that fits, prompt-injection findings first. A finding left out makes the marker incomplete, so approval stays closed and a head never reads as clean; the marker has no field for an omitted count. Text a model or provider wrote is clipped, flattened to one line and neutralised when it is actually cut, so a cut cannot leave a code fence or `<details>` open. Evidence stays byte for byte (ADR 0008), so the number of unattachable findings shown is what is capped. The payload tests (`TestABodyStaysWithinGitHubsLimit…`) are the executable statement of the bound; a new list added to the body without a cap re-opens it.
