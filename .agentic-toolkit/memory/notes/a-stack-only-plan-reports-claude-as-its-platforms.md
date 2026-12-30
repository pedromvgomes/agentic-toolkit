---
name: a-stack-only-plan-reports-claude-as-its-platforms
kind: gotcha
description: "Plan.EffectivePlatforms returns a hard-coded [claude] for a plan with no entry manifest, so a missing platform is not proof that platforms: dropped it."
anchors:
  - path: source/toolkit/internal/resolver/types.go
    blob: b3d3d5d527f0
  - path: source/toolkit/internal/cli/lock.go
    blob: d7d7d3f76e71
  - path: source/toolkit/internal/cli/status.go
    blob: f0be424a664b
confidence: verified
---

`Plan.EffectivePlatforms` (`source/toolkit/internal/resolver/types.go:365-370`) returns `[claude]`
when `EntryManifest` is nil, which is what a single-stack input from `loadResolveInput`
(`source/toolkit/internal/cli/lock.go:169`, the `single` field at `:157`) produces. A platform missing
from the result is therefore not evidence that `platforms:` dropped it.
`ephemeralOnDroppedPlatforms` (`source/toolkit/internal/cli/status.go:290-295`) makes no
`EntryManifest` check. A message that blames the `platforms:` field has to check that
`plan.EntryManifest` is set.
