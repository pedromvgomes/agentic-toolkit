---
about: "a finding with no quoted evidence is dropped while decoding and counted nowhere"
saw: ["source/toolkit/internal/reviewrun/invoke.go"]
---

`decodeFindings` in `source/toolkit/internal/reviewrun/invoke.go` skips a finding whose evidence
is blank without adding it to the refused count. `Review.unvouched` in
`source/toolkit/internal/reviewrun/reported.go` reads that count through `Refused()`, so a review
that lost a finding this way still vouches that its reported list is whole. The reviewer schema
requires the quote, which keeps the case rare.
