---
description: Put text a change's author or a model wrote into a review prompt on one line or inside a fence.
---

# Put untrusted text into a review prompt through `onOneLine` or `writeFenced`

A raw newline in a file name or in a model's sentence ends its bullet or heading, so the text after it can start a section the next model reads as part of the prompt.

## Applies to

Prompt composition in `source/toolkit/internal/reviewrun`: paths, thread bodies, diffs, evidence and every free-text field of a finding or verdict. `onOneLine` is for a value on a bullet or heading; `writeFenced` is for a block or a list, and a list's items also go through `bulleted`, which keeps each to one line.

## Example

Good: `fmt.Fprintf(&b, "- issue: %s\n", onOneLine(f.Issue))`.

Bad: `fmt.Fprintf(&b, "- file: %s\n", f.Path)`.
