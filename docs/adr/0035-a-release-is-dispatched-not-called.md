# A release is dispatched, not called

Status: superseded by ADR-0059.

Narrows `docs/adr/0030-a-release-is-the-merge-of-its-notes.md`: where it says the release is a
reusable workflow that `auto-release.yml` calls, the release is a workflow that `auto-release.yml`
dispatches. The merge of the notes is still the release, and `docs/adr/0034-release-checksums-are-signed-with-minisign.md`
still holds the signing key in the `release` environment.

The `release` environment's secret `MINISIGN_KEY` resolved empty inside `release.yml` when
`auto-release.yml` called it, and resolved inside the same `release.yml` dispatched on `main` on its
own. The value was verified: it signs a probe that `source/toolkit/internal/selfupdate/minisign.pub`
verifies. `signing-key`, and `release` beside it, read that secret, so a call could never pass either.

## Decision

**`auto-release.yml` dispatches `release.yml` and waits for the run it started.**

- `release.yml` has one trigger, `workflow_dispatch`, with the inputs `version`, `mode`
  (`release` or `finish`), `sha` and `dry_run`. It has no `workflow_call` and no `tag` input. A person
  finishes a tag by dispatching `mode=finish` with the version.
- The `release` and `finish` jobs of `auto-release.yml` run `gh workflow run release.yml --ref main`
  with `GITHUB_TOKEN`. A dispatch made with that token starts a run, which a tag push made with it
  does not. The jobs read the run URL `gh` prints, write it to the step summary and run
  `gh run watch --exit-status` on it, so the `auto-release` run takes the release's verdict and its
  concurrency group is held until the release ends. A dispatch that prints no run URL fails the job.
- The dispatcher jobs hold `contents: read`, `actions: write` and `checks: read`, and no secret,
  no environment, no checkout and no `contents: write`. `release.yml` keeps the seams of ADR 0030
  and ADR 0034 unchanged, and refuses a ref other than `main` in `verify`.
- **Failure is visible, not closed.** Once the dispatch is accepted the release proceeds whatever
  becomes of the waiting job, so a cancelled or failed waiter leaves the release running. A red
  `auto-release` beside a green release run means read the dispatched run, not release again.

## Consequences

- **Two runs per release**: the `auto-release` run and the dispatched `release` run. The tag message
  names the dispatched run, which made the tag.
- **Re-running failed jobs of `auto-release`** dispatches `mode=release` again, and `verify` fails it
  at "already tagged" once the tag was pushed. Recover by re-running the failed jobs of the dispatched
  `release` run, or by re-running all jobs of `auto-release`, whose plan then yields a finish. This
  narrows ADR 0030's "a re-run retries at the original commit" and its concurrency rule for the
  call.
- **`--ref main` runs the `release.yml` on `main` now**, not the one at the commit that was pushed. An
  old `auto-release` run that is re-run meets today's inputs, and an input the file no longer
  declares is a visible 422 with nothing tagged. `signing-key` reads `minisign.pub` at the head the
  dispatched run started on, which is `main`'s head.
- **`mode=release` can be dispatched by a person with write access.** `verify` bounds it: the notes
  exist at the commit, the commit is on `main`, the tag does not exist, and the environment admits
  `main` alone. It is a second way to start a release that the sweep's "more than one pending version
  fails" rule does not see.

## Considered options

- **A repository secret, or `secrets: inherit` on the call.** The key would be readable by every
  workflow and job in the repository, not by the two jobs of the `release` environment, which admits
  `main` alone. The owner rejected holding the key outside the environment. Whether `inherit` itself
  would resolve the secret was not tested.
- **Dispatch and finish.** `auto-release` would go green when the dispatch is accepted, even when the
  release fails, and its concurrency group would stop covering the release.
- **Finding the run by a correlation input.** An input and a run name that carry it would find the
  run on a `gh` that prints no URL. The URL `gh` prints identifies the run exactly, and a job that
  receives none fails, so no input is added.
