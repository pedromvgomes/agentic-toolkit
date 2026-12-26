# A defense is proportionate to what an attacker gains

Amended by `docs/adr/0063-a-finding-is-weighed-before-it-is-fixed.md` for the improbable dismissal, which is one of not worth fixing,
and by `docs/adr/0066-a-repository-states-its-rules-in-documents-a-review-reads-at-the-base.md` for a risk
the owner has accepted in writing, which a reviewer does not file.

Amended by `docs/adr/0070-a-finding-that-yields-nothing-is-judged-by-its-gap.md` for the severity and the triage
of a failure that yields nothing but would do security harm.

Amends the triage contract's **Dismissal**
(`docs/adr/0043-the-fixer-triages-findings-and-the-reviewer-is-one-run-per-provider.md`) and the
reviewers' severity calibration
(`docs/adr/0037-reviewers-attack-and-the-validator-carries-the-burden-of-proof.md`). It does not
supersede them: `harm` keeps its meaning, an improbable dismissal keeps its bar, and a
prompt-injection finding is still never dismissed.

Two failures kept recurring in consumer repositories.

- **Guards that protect nothing.** A reviewer flags input that only someone who already controls
  the workflow, the runner or the operator's config could set, and whose failure is a wrong link.
  The decision table had no outcome for a failure that is real but gives nobody anything: the
  scenario followed from the code, so it was `fix`, and the loop spent its passes hardening it.
- **Fixes that remove the feature.** A finding that span text bypassed the logger's redaction was
  "fixed" by deleting the text rather than routing spans through the same redaction. Later passes
  review only fix commits, so they polished the removal and never questioned it.

## Decision

**Authors weigh impact and gain before guarding.** The `proportionate-defenses` instruction, in
the `lean` stack the default stack extends, asks two questions before any guard: what the worst
case is, and what the failure gives whoever can write the input that writing it did not already.
Who writes a value is decided by its contents, not its channel, so a runner-set file holding a pull
request author's text is untrusted. Safe idioms are always used. A fixed list of sinks
(authorisation, secrets in output, interpreter and path sinks, outbound URLs, deserialisation,
archive extraction, redirects, fetched code, tenant isolation) is always guarded. A finding is fixed
through the mechanism the repository already has for its concern, and removing the behaviour is
raised with the person, not committed as a fix.

**Reviewers downgrade, they never suppress.** A review note in the same stack, and the built-in
reviewer prompts, file a no-gain finding at GREEN with its reasoning, so it is visible and is not
triaged. A fix that removes the behaviour or bypasses the repository's own mechanism is a finding.

**Triage gains a no-gain dismissal, bound to harm none.** `no_gain: true` with `no_gain_because`
is a reason only to dismiss. It needs a hostile input (not ordinary use), evidence citing where
the input is set, the writer named, and that writer's access covering what the failure gives on
the same axis. The checker refuses it unless `harm` is `none` and `no_gain_because` is set, as it
already does for an improbable dismissal. A no-gain argument with any other harm is escalated, and
offered to the owner for acceptance when they are present. The triager and the Dismissal verifier
are handed the names of the files the change touches, so evidence the change itself wrote settles
nothing.

**A fix goes through the repository's mechanism, and removal is escalated.** The triager names the
existing mechanism in `fix`, or says there is none. A change that removes or disables the
behaviour a finding concerns is `escalate`, unless the finding's own claim is that the code should
not exist.

## Considered options

**Make `harm` relative to the attacker's existing access.** Rejected: the checker enforces the
improbable bar on `harm` in code, and a relative harm would move that judgement into prose,
weakening every rule that reads `harm`.

**Let a review note say such a finding "is not a finding".** Rejected: review notes are
authoritative in the reviewer prompt, so the finding would vanish before any evidence, ledger or
verifier saw it.

**Allow a no-gain dismissal at any harm.** Rejected: the cases that matter, a pull request author
reaching a secret-bearing workflow or one tenant reaching another, are exactly where a model
misjudges who controls a value. Those go to a person.

## Consequences

- The motivating permalink finding is GREEN at review time and never reaches triage.
- The reviewer prompts ship in the binary, so their change reaches consumers with the next release;
  the instruction, the review note and the triage contract reach them on their next render.
- A consumer that disagrees shadows `proportionate-defenses` with an instruction or a review note of
  its own name.
