---
about: "Plan.EffectivePlatforms for a plan resolved from --stack, and what its absent platforms may be read as"
saw:
  - source/toolkit/internal/resolver/types.go
  - source/toolkit/internal/cli/lock.go
  - source/toolkit/internal/cli/status.go
---

`Plan.EffectivePlatforms` (`source/toolkit/internal/resolver/types.go`) returns a hard-coded
`[claude]` when the plan has no `EntryManifest`, which is what `loadResolveInput`
(`source/toolkit/internal/cli/lock.go`) produces for `--source`/`--stack`. A platform missing from
the result is therefore not evidence that `platforms:` dropped it. `ephemeralOnDroppedPlatforms`
(`source/toolkit/internal/cli/status.go`) makes no `EntryManifest` check, so its message names the
platform and never the field. A message that blames `platforms:` has to check that
`plan.EntryManifest` is set.
