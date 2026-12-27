# An acceptance stands for its phase

Amends `docs/adr/0051-an-owner-may-accept-a-finding.md` for how long an acceptance holds, and
`docs/adr/0043-the-fixer-triages-findings-and-the-reviewer-is-one-run-per-provider.md` for what the
triager is handed.

An acceptance that covers one pass is asked for again by every later pass that reports the risk, and a
whole-change review reports it every time. Remembering the fingerprint does not help. A fingerprint
hashes the category and the first quoted line, both a model's choice, so one risk on one unchanged line
comes back as a new finding each time. An owner asked the same question on every pass stops reading it.

## Decision

**An acceptance stands for the rest of its phase**, for every finding of the same risk, whatever its
fingerprint. The local phase and the pull request's keep separate ledgers, so neither's acceptances
reach the other.

**A finding that repeats an accepted risk is dismissed on that ground.** Only a finding the owner accepted
themselves is ever recorded `accepted`, with their words and their record. A later one is the Fixer's
decision not to act, which is what a dismissal is, so what holds a dismissal holds it: it cites code, the
Dismissal check judges it, one shown to be wrong is fixed, the loop report lists it, an owner's answer about the
finding comes first, and a rejected step cannot turn a finding held worth fixing into one. Three things
are its own. Its reply carries no false-positive marking, so it blocks approval as the accepted finding does.
It leaves the acceptance standing, for the next pass to rest on. And when the check could only not tell
whether the two are one, the owner is asked and no code changes: doubt is no reason to change code they
decided to leave.

**The triager says that two findings are one risk.** It is handed the findings the owner accepted, in
the review's own words, with what changed in each one's file and the names of all files changed since, so that a new caller
elsewhere is not taken for an old one, and names the one a new finding repeats
in `same_as`. The reviewer is still told nothing, so it cannot leave a finding out because a like one was
accepted.

**The code a match rests on is its evidence, and git says whether that changed.** The checker requires
that the owner accepted the named finding in an earlier pass and it still stands, that the new one is no
more severe and in the same file, and that the evidence cites that file and only lines unchanged since the
commit the accepted finding's review read. That is the code the finding describes: commits can land before
the pass takes the finding up, and fixes of the pass before the owner accepts. In the local phase the pass
reviews the commit it begins at. On a pull request the finding's thread names the commit, and with none
nothing rests on the acceptance. It never reads where a review said either finding is: those lines are a
model's, numbered at whatever head it read, and a posted comment does not always carry them all. A refused
match is no question for the owner: the finding is triaged again as if nothing had been accepted.

**An acceptance is a fact about the code it was given for, not a state a match depends on.** Whether a match
may rest on it is settled once, when the match's pass is recorded. A later step that decides the accepted finding
otherwise lets no new match rest on it, and takes nothing from one already recorded, which the Dismissal check
judges like any dismissal. When the accepted code has changed by then, the check agrees only if the scenario can
no longer happen. If it still can, the changed code is not what the owner accepted, and it is fixed.

**agtk makes the comparison the agents read.** `agtk code-review loop status` gives each accepted finding
with the names of every file changed since and which lines of its own file changed. It does not say what a changed line holds: `status` goes
to terminals and logs, which `docs/THREAT_MODEL.md` keeps file contents out of. The agents read the lines in
the tree, and a removed one that may have mattered is doubt, so nothing matches. The change under review can hide neither
through its `.gitattributes` or `.gitmodules`, which a git command an agent types would honour.

**The owner's own acceptance ends an unchecked dismissal of the same finding**, as a fix does, so no
check can overturn it into a change of code they decided to leave.

## Considered options

- **Hold an acceptance by fingerprint alone.** It misses the finding quoted or categorised anew, which
  is the usual case. Rejected.
- **Hold it for every finding on the same lines.** One line can carry two risks, such as two exceptions
  in one row of a threat model, and accepting one would silence the other. Rejected.
- **Record the later finding as accepted too.** It puts the owner's name on a finding they never saw, and
  every rule that trusts an acceptance because a person made it (no check, no evidence, over any
  answer) then needs an exception for one that a model made. Rejected.
- **Compare the lines the two reviews gave.** They are numbered at different heads, reach the ledger
  through a comment anyone's text can sit in, and say nothing about a second copy of the same line.
  Rejected.
- **Hold a match to the acceptance again at the check.** Later passes fix, dismiss and match the accepted
  finding in any order, so each order needs its own exception, and a match whose risk was since fixed could be
  neither agreed with nor fixed. Rejected.
- **Loosen the fingerprint.** It is what tells two defects on one line apart, and what a posted thread
  is matched by. Rejected.
- **Show the reviewer what was accepted.** A finding it leaves out is one nobody can check. Rejected.

## Consequences

- That a match is at the accepted place, and that its evidence covers the whole risk, is judged by the
  triager and the Dismissal check, as for any dismissal. A wider risk is passed over only when both misread
  it, the report shows it, and on a pull request approval still waits for a person.
- A finding in accepted code that changed is triaged afresh, even when the change alters nothing about
  the risk, and may come back to the owner.
- A forged acceptance in the ledger holds for the whole phase, not one pass. ADR 0051 already calls the
  record trust-based.
