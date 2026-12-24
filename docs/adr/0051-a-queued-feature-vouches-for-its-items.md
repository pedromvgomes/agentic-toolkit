# A queued Feature vouches for its items

Superseded by `docs/adr/0064-the-factory-queues-and-a-hash-stands-in-for-the-edit-history.md`.

Amends `docs/adr/0028-a-backlog-item-is-trusted-by-who-wrote-it.md` for where the vouching act sits.

An unattended session acts only on an item a person with write access queued and nobody edited
since. A person who has detailed a whole Feature would otherwise queue every item by hand, one
`agtk:queued` at a time, and the Factory has no act of its own to start from.

## Decision

**A person with write access applies `agtk:feature-queued` to a Feature.** The label is not a
state: a Feature still has none, and `agtk backlog list` still skips it. No code path of agtk
applies it, by the rule that already holds for `agtk:queued`.

**`agtk backlog plan` verifies the label before it prints a plan.** The latest event that applied
the label is by a person with write access. Every item's last edit is earlier than that event and
was made by somebody with write access. No item was linked to the Feature after it. Every item is
detailed, neither `agtk:stub` nor `agtk:needs-info`, and at least one is not blocked.

**The Factory re-runs `agtk backlog plan` before it queues each wave, and applies `agtk:queued` to
that wave's items only if it still verifies.** It queues as the trusted App `agtk backlog verify`
already accepts, and `verify` runs unchanged on each item when its session starts. `verify` alone
cannot see the Feature label, so the re-run is what keeps the Factory's own `queued` event from
vouching for a body nobody read: an item edited after the person's label is refused when its wave
is reached, however long after the label that is.

## Considered options

**`verify` trusts the Feature label directly**, so the Factory never writes `agtk:queued`. Rejected:
it moves the trust root from the item to its parent for every consumer of `verify`, and it removes
the check that the vouching event sits on the item that is acted on.
