# Merge policy is read from the base ref, and a repo opts in

The settings that decide whether the Factory may merge a pull request are in a manifest of their
own, `.agentic-toolkit/merge/manifest.yaml`, beside the code-review manifest and not inside it.
Reviewing a change and merging it are different decisions, owned and tuned separately.

## Decision

**The manifest and the assessment prompt it names are read from the tip of the pull request's base
branch and never its head.** A manifest tightened after the pull request opened applies to it. Read from the head, a pull request could raise its own merge ceiling, empty its
sensitive paths or rewrite the prompt that judges it, and then pass its own **Merge gate**.

**A change to the merge manifest, its prompt, a CI workflow, `.lydite/` or a release path is
always `high`.** These floors are built in and the manifest cannot disable them.

**A repo with no merge manifest at its base ref gets no unattended merge.** `agtk pr gate` returns
`false` with "repo has not opted in", so no existing consumer changes behaviour.

**The manifest names the review App's slug**, because the gate runs with a token only and cannot
derive the App's login from a registration it does not hold.

## Considered options

**A `merge:` block in the code-review manifest.** Rejected: it reuses the base-ref loader and the
runner type, both of which can be shared without sharing the file, and it makes the review
manifest's schema carry a policy that changes for different reasons.
