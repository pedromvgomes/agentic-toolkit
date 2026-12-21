---
description: Comments state what the code does and why, never what it used to do or which change introduced it.
---

## Comments describe the code, not its history

A comment is read by someone looking at the code as it is now, who never saw an earlier version. The
commit message, PR description and `git log` explain a change; a comment that narrates one is stale
as soon as the next lands. This covers every comment and docstring (source, tests, fixtures, config,
markdown) and test names, which say what behaviour they protect, not which bug prompted them. ADRs
are the exception, since the rejected alternative is the decision's content, but they too do not
narrate which PR changed what.

Do not write: PR or ticket numbers; "used to", "previously", "no longer"; `Regression:` preambles or
corrections addressed to a past author; roadmap words ("for now", "arrives later", "will be replaced
by"); change bookkeeping ("Added", "Moved from X", "Renamed").

State the rule, invariant or failure mode in the present tense instead: "without this, X happens" is
a property of the code, "this used to do X" is a changelog entry.

```
// ✗ Regression: toString() previously keyed off a `dirty` flag nothing ever set.
// ✓ toString() detects edits by comparing serialisations. A `dirty` flag a caller has to remember
//   to set means the CST is replayed and every AST edit is silently discarded.
```

The test: could a reader who has never seen an earlier version act on the comment?
