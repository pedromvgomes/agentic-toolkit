# The review loop redesigns a failing fix, then asks its owner

Amends the deferral rule of `docs/adr/0046-a-finding-carries-its-origin.md`, what a comment may
direct under `docs/adr/0028-a-backlog-item-is-trusted-by-who-wrote-it.md`, who applies a raise
under `docs/adr/0052-the-triage-pass-ceiling-is-ten-and-the-default-five.md`, and what is worth fixing
under `docs/adr/0063-a-finding-is-weighed-before-it-is-fixed.md`.

A fixer that sees only the latest finding patches the patch before it. A loop with no way to ask its
owner turns every hard case into a halt, and one that halts before a pull request exists leaves the
work where nobody sees it.

## Decision

**A bug that needs several unlikely things at once is dismissed, unless it does serious harm.** Triage
lists each unlikely condition a scenario depends on, with the line it comes from. With two or more, and
a harm that is neither security nor data, the finding is not worth fixing and those conditions are the
reason, which the Dismissal check re-reads. This narrows ADR 0063, where being reachable and losing
somebody something was enough. A finding its owner answered about is exempt.

**A fix gets one correction, then a Redesign.** agtk attributes a finding to an earlier fix by the
commit that last wrote its lines. A second finding worth fixing on the same fix sends the original
finding and everything its attempts caused to a fresh run, which replaces those attempts.

**The implementation review never prevents a pull request.** What it leaves open is
part of the pull request's first Review, as Findings like any other, with their history. A finding whose Redesign failed there gets one more.

**A stuck pull-request phase asks.** The App posts each Owner question as a comment thread, through
the same `COMMENT` review path as its findings and without a review marker, so it never counts as a
Review. The open thread holds Approval, and the pull request gets `agtk:needs-human`.

**An answer is a reply on that thread from any account with write access other than the App.** The
App's own comment names the finding, so the answer cannot be moved to another. A direction applies to
that finding only and never widens the change. The label tells people that a question waits. The loop
never reads it, so taking it off by hand changes nothing. Whether an agent may answer for the owner is settled by which account it runs as.

**An answer may defer an introduced RED, or clear a prompt-injection finding.** The Fixer may do
neither. A deferral reverts nothing: the attempts stay in the code, and the issue lists them and what
they do not cover. The finding is then clear for Approval once its own thread and the question's are both
resolved.

**An answer takes effect without a second prompt.** agtk reads it from GitHub, checks who wrote it and
applies it, a further pass included, up to the ceiling of ten.

## Considered options

- **Close a finding whose fix keeps failing.** It ships a real bug because the agent could not fix
  it. Rejected.
- **Dismiss a finding on one unlikely condition.** It would close real bugs that are merely rare.
  Rejected.
- **Keep only regressions after the first pass, or lower the cap.** Neither improves a decision.
  Rejected.
- **Accept answers only from an account other than the one the loop runs as.** It moves a deployment
  choice into a check. Rejected.
- **Revert the failed attempts on a deferral.** Other fixes can rest on them, so taking them out breaks
  work that was reviewed. Rejected.
- **A relay action for questions.** The existing path carries them unchanged. Rejected.

## Consequences

- A real bug that needs two unlikely conditions can ship. The reason on its thread says which they are.
- While the loop runs as its owner's account, a reply it writes in the answer's form counts, and
  posting one raises no prompt.
- An Acceptance still blocks Approval; a deferral the owner chose does not, because it leaves an open
  issue behind.
