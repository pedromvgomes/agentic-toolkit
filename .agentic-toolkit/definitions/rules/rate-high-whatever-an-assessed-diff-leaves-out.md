---
description: Report every changed content left out of the diff a risk-rating model is given, and rate it high.
---

# Rate a change high for any content the rating model is not given

The change's author chooses what gets left out, by putting a NUL byte in a text file or padding the diff. A model's rating of the rest says nothing about it.

## Applies to

`reviewgit.Repo.Patch`, `pullRequestDiff` in `internal/cli/prassess.go`, `reviewrun.Assess` and any filter or size cap added between git and the model. Name what is left out to `riskassess`, which forces `high` (ADR 0080).

## Example

Good: `Patch` returns the file in `hidden`, and `AddHiddenContents` rates it `high`.

Bad: dropping lockfiles or cutting a long diff before the run and keeping the model's level.
