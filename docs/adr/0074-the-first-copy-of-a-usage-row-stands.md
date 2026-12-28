# The first copy of a usage row stands

Amends `docs/adr/0025-usage-data-lives-in-d1-behind-a-worker-and-cost-is-computed-at-query-time.md` and
`docs/adr/0027-the-dashboard-knows-a-github-user-and-ingest-knows-a-key.md`, which let a later ingest of a
row replace the earlier one.

Ingest inserts a row when its owner has none with that `request_id`, and otherwise leaves the stored row as
it is. The answer counts such a row as accepted, so the Collector drops it, and also names it in
`duplicated`, so whoever reads the answer can tell a replay from a first send.

The Collector settles a row's prompt and skill before it sends it, and a retry sends the stored bytes
again. A second copy with other content can only come after the Collector lost what it knew, as after a
restart, so it is the one more likely to have lost its skill. The first copy is the better one.

## Considered options

**The later copy replaces the earlier.** Rejected. A replay could change totals already read, and a leaked
key could rewrite the rows of its owner whose id the holder knows.

**Refuse a second copy that differs.** Rejected. The Collector cannot act on the refusal, and the row is
already stored.

**A `request_id` unique across all owners.** Rejected. A key could then block another owner's row by sending
its id first, and `duplicated` would tell a key's holder that another owner's row exists.

## Consequences

- A row stored wrong is corrected by an operator in the database, never by sending it again.
- A session whose rows are sent with the tokens of two owners is stored once for each. Every query is scoped
  to one owner, so no total counts it twice.
