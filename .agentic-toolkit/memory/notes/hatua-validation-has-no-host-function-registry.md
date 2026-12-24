---
name: hatua-validation-has-no-host-function-registry
kind: dead-end
description: hatua's definition-level validation knows only its core functions, so a Host function call in a workflow reads as an unknown reference; copying its expression walk or filtering its diagnostics was tried and rejected.
anchors:
  - path: source/toolkit/internal/definitions/workflowvalidate.go
    blob: fcabc480416f
  - path: source/toolkit/internal/definitions/hostmanifests.go
    blob: 7b5ff6a21127
  - path: source/toolkit/go.mod
    blob: 939bbbdcb064
confidence: suspect
---

`ValidateWorkflowSource` is `hatua.LoadDefinition` then `hatua.ValidateDefinition` against the
Host manifests, with every diagnostic a failure
(`source/toolkit/internal/definitions/workflowvalidate.go:22-45`). The manifests it ships cover
components and triggers only; `source/toolkit/internal/definitions/hostmanifests.go` declares no
function manifest.

The reason, as the explorer reported it from hatua's source (`hatua.dev/go v0.1.1`,
`source/toolkit/go.mod:24`, still that version): `ValidateDefinition` builds its function registry from the core
declarations alone and its inputs carry only context and connections, so `{{agtk.x(...)}}` is
reported as `EXPR_UNKNOWN_REFERENCE: Nothing named agtk is in scope here`. Host function
registration exists one layer down (`expressions.HostFunctions`, `MergeRegistries`) but is not
reachable from definition validation. `suspect` because the hatua side was not re-read during
curation; the agtk side above was.

**Already tried:** copying hatua's expression walk into agtk, and filtering its diagnostics for
the unknown-reference code. Both were rejected as a second copy that drifts from the library.
The function manifest waits on a hatua change (hatua#158, agentic-toolkit#214). Check the hatua
version in `go.mod` before repeating either attempt: a bump may have made the registry reachable.
