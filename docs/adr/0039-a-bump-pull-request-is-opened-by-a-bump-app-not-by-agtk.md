# A Bump pull request is opened by a dedicated bump App through a shipped workflow, never by agtk

`agtk` finds the **Pin**s that have a newer version and rewrites them in the working tree; it
never writes to GitHub beyond the `agtk:*` labels (ADR 0034). A reusable GitHub Actions workflow
published by this repo runs that command on a schedule and opens one pull request per **Pin**.
It authenticates as a **bump App**, a GitHub App of its own holding contents and pull-request
write permission and nothing else, whose id and private key sit in the **Consumer**'s secrets. The
workflow mints an installation token per run and fails when it is absent. A pull request opened
with the default `GITHUB_TOKEN` triggers no workflows, so no gate would ever run on content that
executes on developers' machines.

**The key's placement answers ADR 0020's reasoning.** A key that mints `contents: write` must
not sit where other people's pull requests can reach it, so the bump App is installed per
**Consumer** or scoped to the repositories that run the workflow, and its id and private key are
repository secrets, not environment secrets (an environment secret resolves empty inside a called
reusable workflow, ADR 0035's finding on release dispatch). The workflow triggers on a schedule and
on `workflow_dispatch` only, never on `pull_request`, so no pull request's code runs with the key.
A `Consumer`'s own auto-merge settings decide what happens to an approved bump pull request; the
workflow itself never merges.

**The review App is not extended.** The review App's key approves, and ADR 0019's `ByViewer`
bookkeeping assumes it is never the author of what it reviews: as author it would review its own
pull request, GitHub would refuse its approval, and its comments could not be told from the
change author's. Folding write permission into it would also make every repo that only wants
reviews grant that permission. A bump pull request therefore has an author no reviewing identity
shares.

**Considered and rejected.** `agtk` opening the pull request itself needs a write-capable GitHub
client and its own credential-surface guard, and supersedes ADR 0034's labels-only rule for a job
the workflow's token already does. Renovate and Dependabot cannot carry it: Dependabot's
ecosystem set is closed, and Renovate regenerates the lockfile only when self-hosted. The same
command stays usable from a self-hosted Renovate post-upgrade task.
