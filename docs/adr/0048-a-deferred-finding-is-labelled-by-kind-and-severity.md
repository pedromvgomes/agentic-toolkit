# A deferred finding is labelled by kind and severity

Status: accepted.

Extends `docs/adr/0032-the-backlog-has-three-levels-told-apart-by-labels.md`, whose eleven canonical
labels become fifteen, and the **Deferral** rule as
`docs/adr/0043-the-fixer-triages-findings-and-the-reviewer-is-one-run-per-provider.md` and
`docs/adr/0046-a-finding-carries-its-origin.md` leave it.

A **Deferral** names an open issue that records the finding, and the checker confirms the issue
exists and is open. Nothing on the issue says it records a deferral, or how much the deferred
finding matters. A repository's deferred defects are scattered among its other issues, a RED one
deferred because it predates the change reads like any feature request, and an issue a Fixer
created reads to `agtk backlog list` as a backlog item when it carries a state label, though nobody
detailed it for an implementer.

## Decision

**Four labels join the canonical set.** `agtk:deferred` is a kind label: the issue records a
review finding deferred to a later change. `agtk:severity-red`, `agtk:severity-amber` and
`agtk:severity-green` say the deferred finding's **Severity**. `agtk backlog labels sync` creates
them like every other canonical label.

**Every deferral's issue carries `agtk:deferred` and exactly one severity label, the finding's.**
The Fixer applies both to the issue it names, whether it created it or the issue already existed,
through `gh api` REST calls, running `agtk backlog labels sync` first when the repository lacks
them. An issue already carrying another severity's label is not reused: the finding is deferred to
an issue of its own.

**The checker enforces it.** `check-triage.py` reads the issue through `gh api
repos/{owner}/{repo}/issues/N`, one REST call that returns its state and labels, and refuses the
deferral unless the issue is open and carries `agtk:deferred` and the label of the finding's
severity and no other severity's. The refusal names each missing label and the command that
applies them. A severity that is none of the three counts as AMBER, as it does for whether a
finding needs a decision.

**A deferred finding is off the backlog unless it is also a backlog item.** An issue carrying
`agtk:deferred` is skipped by `agtk backlog list` and refused by `agtk backlog verify` as
`not-a-backlog-item`, as an Initiative or a Feature is, except when it also carries
`agtk:backlog-item`. A finding deferred to an existing backlog item therefore never takes the item
off the backlog. `agtk:deferred` is the one kind label carried beside another.

## Consequences

- A repository's open deferrals are one label query, and its deferred REDs another.
- A Fixer that defers needs a token that can write labels on the issue's repository; a deferral
  whose issue it could not label is refused and the step stays open.
- The checker's lookup moves from `gh issue view`, which goes through GraphQL, to REST, so a
  network that refuses GraphQL no longer refuses every deferral.
- Turning a deferred finding into work means detailing it as a backlog item and adding
  `agtk:backlog-item`; `agtk:deferred` and its severity stay as the record of where it came from.

## Considered options

**One combined label per severity, `agtk:deferred-red` and so on.** Three labels instead of four,
and no way to carry a severity without the kind. Rejected: "every deferral" becomes a query over
three labels, and the severity labels could not be reused by anything else that wants to say how
much a finding matters.

**Make the deferral's issue a stub backlog item.** It would carry `agtk:backlog-item` and
`agtk:stub` and sit on the backlog waiting to be detailed. Rejected: most deferrals are not one
pull request's worth of work anyone has decided to do, and a backlog that fills with every
deferred GREEN stops saying what is planned. A person promotes a deferral to an item when they
choose to.

**Leave the labels to the contract, with no checker enforcement.** Cheaper, and the checker makes
no extra decision. Rejected: the Fixer is a model, and a contract rule nothing checks is followed
until a run forgets it; the checker already reads the issue, so the labels cost no extra call.
