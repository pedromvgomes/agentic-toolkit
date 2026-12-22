---
description: Text agtk did not write goes through prose or label before it enters a posted review or comment body
---

# Pass text agtk did not write through `prose` or `label` before posting it

A later run reads the hidden markers back from the raw body, so an unbroken `<!--` in a model's words or a changed file's name can forge one. A forged second marker makes the genuine one unreadable or ambiguous.

## Applies to

Rendering into a posted review body or comment in `source/toolkit/internal/reviewpost`, quoted evidence included: a code fence hides a marker from a reader, not from a parser. Fingerprints come from the finding, not the rendering, so escaping does not change identity.

## Example

Good: `fmt.Fprintf(b, "%s", clip(label(reason), reasonCap))`; `e := prose(f.Evidence)`.

Bad: writing `f.Evidence` or a file path into a body as it arrived, fenced or not.
