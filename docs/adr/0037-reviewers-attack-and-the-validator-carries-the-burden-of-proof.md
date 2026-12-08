# Reviewers attack, and the Validator carries the burden of proof

Superseded in part by `docs/adr/0043-the-fixer-triages-findings-and-the-reviewer-is-one-run-per-provider.md`
and `docs/adr/0044-a-panel-may-run-without-a-judge-or-a-validator.md`. The built-in panels run no
attacker and validate nothing, so the rules below that every built-in panel validates and runs
one attacker hold only for a custom review manifest that names them. The attacking stance and the
required failure scenario stand.

A panel review splits the work between two stances. Every **Reviewer** assumes the change is
broken and files any **Finding** it can tie to a **Failure scenario**, whether or not it is
certain; the **Validator** then defends the change, and rejects a finding only by citing the code
that makes its scenario impossible. A finding it can neither confirm nor disprove is kept one
severity lower and marked unverified, and the **Judge** may merge it into another finding it
names, but never drop, raise or demote it again.

The earlier arrangement asked one prompt to do both jobs: attack the change, and file only what is
certain. The two pull in opposite directions, and the certainty bar won: a defect a Reviewer
suspected but could not prove was never filed, and nobody learned it had been considered. Recall
is now the Reviewers' job and precision the Validator's, which sees one claim with fresh context.

**The failure scenario is a required field of the Finding**, not prompt text. A finding filed
without one is not accepted, and an author cannot dismiss a finding without answering the
scenario. It is not part of the **Fingerprint**, which stays path, category and quoted code:
putting prose in the identity would orphan every thread already posted.

**Every built-in panel validates, on local runs as well as on pull requests.** A custom review
manifest whose panel does not validate still runs, and its output says its findings were not
checked.

**Merging names its target.** The Judge expresses a merge by naming the surviving finding, not by
omitting an id: an unverified finding the judge omits without naming a survivor is not a merge,
and is kept as it stands. A merged finding's reviewers count toward the survivor's corroboration,
so an attacker and an axis Reviewer that describe one defect under different categories are still
shown as corroborated, without any change to what a **Fingerprint** hashes.

**Every built-in panel runs one attacker.** An axis Reviewer starts from a category and looks for
instances of it; the attacker starts from "how do I make this fail in production?" and follows the
failure across axes with no checklist. It files each finding under the axis the failure belongs
to, so a finding it shares with an axis Reviewer is corroborated. A panel names the
reviewers that run once whatever its **Quorum**, and the attacker is one, so adding it leaves the panels' relative depth order, and with it every
**Escalation**, unchanged.

## Considered options

- **Drop what the Validator cannot verify.** Loses the findings that are hardest to prove: races
  and rare inputs. Rejected.
- **Keep an unverified finding at its filed severity.** An unverified RED would stand beside a
  confirmed one. Rejected for one severity lower, which still obliges a fix while it stands at RED or AMBER; a
  filed AMBER becomes GREEN and obliges nothing.
- **A second, opt-in prompt set for the adversarial stance.** Two prompt sets to keep true
  beside each other. Rejected: the built-in prompts change in place.
- **Adversarial instructions folded into each axis prompt instead of an attacker.** One
  instruction among a checklist; a Reviewer whose only job is to break the change searches
  differently. Rejected as the only mechanism, kept beside the attacker.
- **An attacker only on the larger panels.** The default panel is the smallest, so most reviews
  would miss it. Rejected.
- **A finding quota.** A forced finding is noise the Validator has to remove. A Reviewer that
  files nothing lists the attacks it tried and why each failed.

## Consequences

- A custom review manifest keeps running without the attacker, and one that does not set `validate`
  says, on a local run, that its findings were not checked (a posting context always validates); the consumer guide says what to change.
- The failure scenario is a required field of the reviewer's answer schema, so a provider fills
  it whatever the prompt says. A finding whose scenario is empty is refused and counted, and a
  Reviewer whose every finding was refused is reported as not having answered.
- A finding of the `security:prompt-injection` category is exempt from the failure-scenario
  requirement, the validation and the unverified lowering.
- The pre-review plan can bound the Validator's runs but not count them: there is one per
  distinct candidate finding.
