# The backlog has three levels, told apart by labels

Extends `docs/adr/0028-a-backlog-item-is-trusted-by-who-wrote-it.md`, whose seven canonical labels
become eleven and whose trust conditions are unchanged.

A request is bigger than one **Feature**, and a Feature is bigger than one pull request. Work is
specified at three levels, each by a different session and each to a different depth:

- an **Initiative** holds a request and the decisions that span the Features planned from it;
- a **Feature** is one behaviour of the product, detailed for people, with a **Mockup** of every
  screen it touches;
- a **Backlog item** is one pull request's worth of a Feature, detailed for an implementer.

Detail is written where the knowledge is. A Feature's behaviour is known when the request is
planned. An item's files and tasks are known only against the code as it stands when the item is
about to be built, so items start as **Stub**s and are detailed afterwards.

## Decision

**The three levels are three kinds of issue, nested as sub-issues.** An Initiative's sub-issues are
its Features, a Feature's sub-issues are its Backlog items. An Initiative is always created, also
when a request plans a single Feature, so a request has the same shape whatever its size. An
Initiative closes when its last Feature closes, a Feature when its last item closes.

**The kind is a label.** Every issue the toolkit writes carries exactly one of `agtk:initiative`,
`agtk:feature` and `agtk:backlog-item`. Kind and state are separate axes: an issue still carries at
most one state label. An open issue with a state label and no kind label is read as a Backlog item,
so items written before the kind labels exist stay on the backlog.

**A kind label never grants trust and can only refuse.** Anybody with triage access can apply a
label, and trust rests on `agtk:queued` and the body's authorship (ADR 0028). `agtk backlog
verify` therefore refuses an issue carrying `agtk:initiative` or `agtk:feature` as
`not-a-backlog-item`, and never reads the kind label to accept anything. A wrongly applied kind
label costs a planning session a surprise; it cannot cost an unattended run a grant.

**Two states join the canonical set.**

- `agtk:in-progress` replaces `agtk:running`. It is the label of an item a session is working on,
  applied when that session picks the item up, in both modes. `agtk:queued` stays on until the
  session has verified the item: verification refuses an item without it.
- `agtk:needs-info` marks an item whose body leaves something open. It is a flag beside the state,
  as `agtk:stub` is, and `verify` refuses it as `needs-info`, as it refuses a stub. It differs from
  `agtk:needs-human`: that label stops a run at a question only a person can answer, and this one
  sends an item back to be detailed.

**Initiatives and Features are never listed as backlog items.** `agtk backlog list` skips an issue
carrying either kind label, however many state labels it also carries.

**A Mockup is a Penpot file with a frozen export.** Penpot is the editable source. Its PNG exports
are committed to an unprotected orphan branch, `mockups`, which the writing skill pushes to
directly, and the Feature's body embeds each export by a permalink pinned to a commit SHA. The
body is the work and the hash of the body is what the Factory verifies; an image pinned to a SHA
is covered by that hash, and a link to a Penpot file is not. The Penpot link sits in the body as
the editable source and is never authoritative.

**Features are ordered by blocked-by links.** When one Feature needs another first, the first item
of the later Feature is blocked by the last item of the earlier one, so the Factory enforces the
order, and the Initiative's body says why. The Features themselves carry no links: a Feature is
never in a state.

## Considered options

**GitHub's native issue types.** Task, Bug and Feature exist on a user-owned repository too.
Rejected: the toolkit ships into repositories it does not own, and a type has to be created in
the owner's settings, which `agtk` and `gh label create` cannot do. A type is also one more place
that says what an issue is, beside the label. A custom Initiative type would need an organisation,
and converting an account to one is irreversible.

**"Epic" for the Feature level.** Rejected: it would rename a term CONTEXT.md, the ADRs, the
skills and the Factory already use. The word stays on **Feature**'s avoid list.

**A link to a Penpot file as the whole Mockup.** Rejected: what the link shows can change after
the body was verified, so an unattended run would read a design nobody vouched for.

**Mockups committed through a pull request.** Rejected: a specification session would open a
change to the code's history to record a picture, and the branch it must merge into is protected.

**An Initiative only when a request plans several Features.** Rejected for the same-shape
property: a skill that sometimes finds a parent and sometimes does not has two paths to test.

## Consequences

- **The Factory must follow the rename.** It applies and removes `agtk:running` by name, and an
  item carrying the old label is not read as being in any state until the label is replaced.
  Repositories keep an `agtk:running` label they created earlier, since no label is ever deleted.
- **A stop leaves the item unqueued, in both modes.** A session picks an item up by swapping
  `agtk:queued` for `agtk:in-progress`, and any stop takes `agtk:in-progress` off again. The
  session never applies `agtk:queued`, so a person re-queues the item once the stop is dealt with,
  and an interactive stop says so.
- **`agtk backlog labels` prints eleven labels.** Each is created with `gh label create --force`,
  so a repository picks up the new ones on its next planning run.
- **`agtk backlog list` reads two more labels,** `agtk:needs-info` and `agtk:backlog-item`, which
  adds two reads per run.
- **The `mockups` branch must never be force-pushed or deleted.** A permalink is valid only while
  the commit stays reachable from some ref.
- **A private repository's embedded images render for signed-in viewers only.**
