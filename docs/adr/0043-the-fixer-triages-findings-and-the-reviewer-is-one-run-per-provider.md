# The fixer triages findings, and the reviewer is one run per provider

Amended by `docs/adr/0063-a-finding-is-weighed-before-it-is-fixed.md` for when a finding is dismissed and how a rejected report is corrected.

Supersedes in part `docs/adr/0037-reviewers-attack-and-the-validator-carries-the-burden-of-proof.md`.

A review exists so an agent can fix its own change and the pull request can merge without a person
reading every finding. Each finding the fixer acts on that was not a defect costs an edit and a
risk of regression; each real defect it drops is not raised again.

## Decision

**The reviewer is one `unified` run per provider.** The built-in **Review manifest** declares four
**Panel**s: `default`, one `unified` **Reviewer** on Claude Opus, for a local review;
`default-codex`, one `unified` reviewer on codex `gpt-6.2-sol`, the Opus-tier peer, for a pull
request; and `secured` and `secured-codex`, the same with a `security` reviewer beside it. Each
falls back to its twin on the other provider. None has an **Attacker**, a **Quorum** above one, a
per-finding **Validator** or a **Judge**, and all four set `validate: false`; a custom review
manifest may still name every one of them (ADR 0044). The reviewer files **Finding**s and nothing
else, and every pass reviews without knowledge of any earlier one.

**A security reviewer is added by escalation signal.** The `unified` prompt covers security. A
change carrying a risk **Signal** (`auth`, `crypto`, `concurrency`, `sensitive-data`,
`fix-revert`, `migrations`, `ci-cd`, `iac`, `bugfix-lines`) or referenced from 20 or more files
escalates to the context's `secured` panel. Size alone escalates nothing: a bigger change is
the same reviewer reading more of it.

**A codex reviewer runs at the tier of its Claude twin.** The pairing is the repository's
convention for naming a codex peer of a Claude model:

| Claude | codex |
|---|---|
| Fable | `gpt-6.2-astra` |
| Opus | `gpt-6.2-sol` |
| Sonnet | the terra family |
| Haiku | the luna family |

The built-in Claude reviewers are Opus, so `unified-codex` and `security-codex` run
`gpt-6.2-sol`. A codex model is named by its full id: the codex CLI refuses a bare family name
such as `astra` on a ChatGPT account. The pairing is a naming judgement, matching each model's
place in its own provider's line-up, not a measured equivalence of the two.

**The fixer does the weighing.** One fresh Opus run per pass **Triage**s all of that pass's
findings against the code: fix, dismiss or escalate. A **Dismissal** cites code evidence. An
escalation is settled without a person: a small local fix is applied; otherwise a fresh run tries
to reproduce the **Failure scenario**, and a finding it cannot reproduce is dismissed. The one
exception is a `security:prompt-injection` finding: the model that would dismiss it is the one
reading the injected text, so it is never dismissed by the fixer and is left for a person. An
improbable edge case is dismissed only when its impact is limited, and the limit is judged by
impact, not by label: an improbable dismissal is refused when its failure scenario, if it
happened, would let an unprivileged party read or change data they may not, bypass authorisation
or authentication, execute attacker-chosen input, lose or corrupt data, or fail silently in
production. Such a finding is fixed or reproduced however unlikely. A finding merely categorised
`security` whose scenario does none of these may be dismissed as improbable, with its unlikely
preconditions cited. Refusing every `security` category instead was rejected: the category is a
reviewer's label, so a harmless finding filed under it would block a change on its name alone,
while the impact is what the dismissal has to answer for.

**The reviewer is never handed the dismissals.** The flow is a review of the full diff, then of
the fix commits only, until nothing is left to fix, before the pull request is opened and again
after. The fix commits are reviewed with no context, so a dismissed finding is not re-raised
because the fix commits do not touch it. On a pull request a dismissal is published as a **False
positive** marking, the `agtk: false positive` reply on the finding's thread that clears it for
**Approval**; a local one lives in a run-state ledger outside the reviewed tree. Neither is part
of what a reviewer is given.

**A Dismissal check runs once before a change is done.** It re-reads the dismissals only. Its
verdict is final; an overturned dismissal is fixed and covered by the next review of the fix
commits, and is not checked again, so two runs cannot disagree forever. Each phase is capped at
five passes.

## Evidence

ReviewBench pull requests, one run per scenario, findings matched blind against the golden
findings. A single run per scenario carries noise of at least four golden findings either way out
of 116, so a difference of that size is not a result.

- **The judge.** On ten general pull requests a judge-less Opus `unified` run covered 32 of 116
  golden true positives (23 of the 55 high or medium) at $5.09; the same reviewer with the judge
  covered 36 (25) at $8.82. Unmatched findings were 13 of 41 without the judge and 12 of 41 with
  it. On eleven security pull requests the judge-less run covered 69 of 133 (43 of the 69 high
  or medium) and 29 of the 40 security findings at $5.46, against 66 (41) and 32 of 40 at $8.91
  with the judge. The judge can only drop findings, so the gap between a judged and a judge-less
  run of the same reviewer is run-to-run variance rather than the judge's effect. What the
  judge does buy is not measurable at this sample size, and it costs about 1.7 times as much.
- **Triage.** One run per pull request triaged 158 findings: Opus dismissed 7 of the 74 that
  should be fixed and wrongly fixed 12 of the 53 nits and non-bugs; Sonnet dismissed 2 and
  wrongly fixed 26. Opus escalated 32, of which 10 were should-fix. These rates were measured on
  judged output; on judge-less output, which carries the findings a judge would have merged or
  dropped, they are unmeasured.
- **Security.** On the eleven security pull requests (40 golden security true positives, 34 of
  them high or medium), both runs with the judge: the `unified` reviewer covered 24, a `security`
  reviewer alone 25, and both together 26. The second reviewer added two findings, in two pull
  requests, for about as much again in cost, and covered a fifth as many non-security findings
  as `unified`. Neither found 14 of the 40. Most golden security findings were written by model
  reviewers. This is why the security reviewer is added by signal rather than run on every
  change.
- **Unmeasured.** `gpt-6.2-sol` as a `unified` pull-request reviewer has not been benchmarked;
  `default-codex` is chosen so a pull request is read by a model trained differently from the
  one that reviewed it locally, and `gpt-6.2-sol` by the pairing above, not on a coverage
  result.

## Considered and rejected

- **A judge between reviewer and fixer.** It prunes before anyone has read the code, the pruning
  is invisible, and the fixer reads the code anyway; at this sample size it buys no measurable
  coverage for about 1.7 times the cost.
- **A size ladder of deeper panels.** More reviewers or a quorum above one on a larger change
  multiplies the cost of every large review, and nothing above measures what the extra runs
  find that one reviewer reading the whole change does not.
- **A security reviewer on every change.** It added two findings across eleven security pull
  requests for about double the cost.
- **Dismissing every escalation.** It loses the real findings among the escalated.
- **A human queue for escalations.** It defeats an unattended merge.
- **Handing the reviewer the dismissals.** The reviewer would then see the fixer's reasoning,
  which couples the two and makes an agreement between them uninformative.
- **Sonnet as the fixer.** It dismisses less, and wastes more fixes.

## Consequences

- ADR 0037's stance stands: every reviewer assumes the change is broken and files every finding
  it can tie to a **Failure scenario**, which stays a required field. Its rules that every
  built-in panel validates and runs one attacker do not hold for the built-in manifest.
- `--panel quick|focused|standard|deep` and their codex twins name no built-in panel.
- A judge-less panel reaches a verdict whenever a reviewer answers, so no judge outage can leave
  a built-in review unavailable.
