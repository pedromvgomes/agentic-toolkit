# The Factory's server acts on the review ledger

The review loop's ledger is trust-based: the session that fixes the findings can write it
(`docs/adr/0051-an-owner-may-accept-a-finding.md` and
`docs/adr/0067-the-pull-request-loops-state-lives-on-a-shared-branch.md`).

**The Factory's server may merge or advance a pull request on the next step the library reads from
that ledger,** a clean one included.

## Considered options

**The ledger as information only,** with every merge decision resting on what the session cannot
write, such as the App's review and checks. Rejected by the maintainer.

## Consequences

A session that edits its ledger can get its pull request merged unreviewed. The risk is accepted.
