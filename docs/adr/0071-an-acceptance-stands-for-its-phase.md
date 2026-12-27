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

**The triager says that two findings are one risk.** It is handed the findings the owner accepted, in
the review's own words, and names the one a new finding repeats in `same_as`. The reviewer is still
told nothing, so it cannot leave a finding out because a like one was accepted.

**The checker holds the match to what git shows.** The owner accepted the named finding themselves, in
an earlier pass, and it still stands accepted. They have answered nothing about the new finding since,
and it is no more severe and lies within the lines they accepted, whose text is unchanged and stands
once in the file. A match never rests on another match. A match the
checker refuses is no question for the owner: the finding is triaged again as if nothing had been
accepted.

**The Dismissal check judges every match.** The owner's decision is no claim about the code, but that a
finding they never saw is the risk they accepted is one. A second reader compares the two findings, and
one it overturns is fixed.

**The owner sees every match.** The entry says why the two are one risk, and repeats the risk and
words the owner's acceptance was recorded with. The loop report prints the new finding's own place and
scenario beside the risk it was matched to, with that reason and the check's verdict. An accepted finding
still blocks approval, matched or not.

## Considered options

- **Hold an acceptance by fingerprint alone.** It misses the finding quoted or categorised anew, which
  is the usual case. Rejected.
- **Hold it for every finding on the same lines.** One line can carry two risks, such as two exceptions
  in one row of a threat model, and accepting one would silence the other. Rejected.
- **Loosen the fingerprint.** It is what tells two defects on one line apart, and what a posted thread
  is matched by. Rejected.
- **Show the reviewer what was accepted.** A finding it leaves out is one nobody can check. Rejected.

## Consequences

- A wider risk is accepted for the owner only when the triager and the check both misread it. The report
  shows the match, and approval still waits for a person.
- A finding on accepted lines that changed is triaged afresh, even when the change alters nothing about
  the risk, and may come back to the owner.
- A forged acceptance in the ledger holds for the whole phase, not one pass. ADR 0051 already calls the
  record trust-based.
