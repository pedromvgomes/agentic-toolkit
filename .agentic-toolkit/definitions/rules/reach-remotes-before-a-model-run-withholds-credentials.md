---
description: Resolve GitHub tokens and do every git fetch before a model run, which unsets the credentials for the rest of the process.
---

# Resolve tokens and fetch from remotes before a model run, never after

`provider.WithholdCredentials` unsets the GitHub tokens in `agtk`'s own environment and nothing restores them. A later token lookup or fetch fails, or succeeds only on machines that authenticate another way.

## Applies to

Every command under `source/toolkit/internal/cli` that calls `curator` or `reviewrun`. After the run, git reads only local objects, and GitHub is read with a token already held. The exception is `reviewgit.Repo.Network`, which passes git the tokens that `reviewgit.KeepForRemotes` kept before the run (`keepTokensForRemotes`).

## Example

Good: `runPRAssess` resolves the token, fetches the commits, runs `assessWithModel`, then reads the checks with the same client.

Bad: calling `review.FetchCommit` after `reviewrun.Assess` returns.
