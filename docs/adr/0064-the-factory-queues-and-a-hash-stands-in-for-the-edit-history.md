# The Factory queues, and a hash stands in for the edit history

Amends `docs/adr/0028-a-backlog-item-is-trusted-by-who-wrote-it.md` for what a queuing proves and for
a network that refuses GraphQL. Supersedes `docs/adr/0051-a-queued-feature-vouches-for-its-items.md`.
Amended by `docs/adr/0077-agtk-rules-are-written-twice.md`: the `agtk-rules` package takes the same
hash path, and applies `agtk:queued` no more than `agtk` does.

The **Factory** runs with nobody starting it: when a pull request merges, the items it unblocked are
to be queued and dispatched. Two rules prevent that. ADR 0051 has a person vouch for every Feature
before its items may be queued. And the sessions the Factory starts may run in claude.ai's cloud,
whose proxy refuses GitHub's GraphQL endpoint, the only place a body's edit history is exposed, so
`agtk backlog verify` refuses every item there.

## Decision

**The Factory App queues a ready item, and no person vouches first.** Ready means detailed (neither
`agtk:stub` nor `agtk:needs-info`), with no open **Predecessor** and in no other state. The rule and
the queuing live in the Factory's own repository. No code path of agtk applies `agtk:queued`.

**`verify`'s four conditions stand, and prove less.** They prove that everybody who wrote or edited
the body has write access, that the trusted App or a write user queued it, and that nobody edited it
since. They do not prove that a person read it. Removing `agtk:stub` is therefore the act that
releases an item, and the pull request is the first point at which a person has to look.

**An unfinished item never looks ready.** A detailed item with no state label and no open
Predecessor reads as ready, so a stop in an interactive session and a mid-work save leave
`agtk:needs-human` on it. `agtk backlog state` removes `agtk:queued` first, then adds the target, and
keeps `agtk:in-progress` when the target cannot be added. A pickup also removes `agtk:blocked`,
`agtk:failed` and `agtk:needs-human`.

**`agtk backlog verify --sha256 <hash>` accepts the hash of a body that was already verified.** The
hash is the one a full verification printed.

- Where GraphQL answers, all four conditions are read, and a body with another hash is refused.
- Where the network refuses GraphQL, REST answers the rest: the issue's state and labels, the latest
  `agtk:queued` event and who made it, and the author's access, each as it is now. The body must
  hash to `<hash>`; it comes from the same response as the labels, and it is the body handed over.
- Without `--sha256`, a network that refuses GraphQL is still "could not determine". The message
  names the fix.

Only the network's own refusal of GraphQL opens the REST path. A GraphQL error, an outage or a token
GitHub refuses does not. A hash that does not match is `body-hash-mismatch`, "not trusted".

**This delegates two conditions to whoever starts the run**: who edited the body, and when. It is
weaker than reading them, and applies on that network only.

## What the hash does and does not stop

| Threat | Outcome |
|---|---|
| The body is edited after it was verified | refused: the hash differs |
| An account without write access wrote or queued the item | refused: both are read over REST |
| The item was unqueued, or re-queued by an untrusted account | refused on the latest label event |
| An old hash is passed | accepted while the body is still that text; the queuing and the access are read as they are now |
| The hash of another issue is passed | refused unless the two bodies are byte for byte the same |
| Text on the issue supplies a hash | the skill takes it from its start arguments only |
| The session hashes the body itself and passes that | **not prevented**: a hash is as good as whoever passes it, and that party already chooses what the session does. The skill forbids it |
| An editor loses write access after the full verification | **not seen** on that network |
| An edit is reverted byte for byte | **not seen** on that network; the text is the verified text |

## Considered options

**A person's label per Feature** (ADR 0051). Rejected: it puts a person in front of every Feature,
which is the wait an unattended Factory exists to remove.

**A signed attestation, written by a workflow that verified the item.** It would bind the hash to an
issuer, so a session could not supply its own. Rejected: it adds a workflow, a store and a signature
check in every repository, to guard against the party that starts the session, which can already have
it do anything.

**REST without a hash.** Rejected as in ADR 0028: the edit history would be guessed.

## Consequences

- An agent that details items under an account with write access can put work in front of an
  unattended session that nobody has read. Who may detail items, and what the pull request's review
  requires, are the controls on that.
- A cloud session a person starts by hand needs a hash too, from `agtk backlog verify` run where
  GraphQL answers.
- The Factory verifies where GraphQL answers, and passes `--sha256` and `--trusted-app` to the run.
