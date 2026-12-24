# The pull-request loop's state lives on a shared branch

Amends where the ledger of `docs/adr/0043-the-fixer-triages-findings-and-the-reviewer-is-one-run-per-provider.md`
is kept, and where `docs/adr/0029-a-pull-request-is-waited-on-by-agtk-not-by-the-session.md` reads an
open question.

A pull request's review loop is started on one machine, answered on GitHub and resumed on another. State
kept on one machine leaves every other one to guess it from comments, commit times and a label, and each
guess is wrong in some case.

## Decision

**The `pr` phase's ledger is a file on the branch `agtk-state` of `origin`**, `loops/<branch>/pr.json`,
and every clone reads and writes it there. No clone keeps a copy. The `local` phase's ledger stays a file
in the git directory: its findings are not published before the pull request's first Review posts them.

**agtk pushes it with the user's own git credential, and only ever to `agtk-state`.** The commit is
marked `[skip ci]` and runs no local hook, since it carries no code.

**A save replaces only what the command read.** The push holds a lease on the branch's tip. When another
loop wrote first it is retried; when this loop's own file changed it is refused, and the command says
another machine moved the loop on.

**State that cannot be read is never taken for no state.** When git cannot read it from GitHub, the
step stops with git's reason. A remote that goes silent holds the step, as it holds any git command.

**A step needs HEAD to be the branch's head on GitHub.** Fixes are pushed before their pass is recorded,
so the state never names a commit another clone cannot fetch.

**Questions are recorded there before they are posted.** Which threads ask one, and which still wait, is
read from the state and from nothing on the pull request.

**Starting a loop removes the state of branches the remote has dropped.**

## Considered options

- **A bot comment on the pull request.** It is noise for people, anyone with write access can edit it, its
  size is limited, and writing it takes the App's credential. Rejected.
- **A hidden ref, such as `refs/agtk/*`.** Claude's cloud git proxy accepts pushes to branches only.
  Rejected.
- **Check runs.** Only an App can write them. Rejected.
- **Rebuild the state from the comments.** It is the guess this decision removes. Rejected.
- **A local copy beside the shared one.** The two drift apart. Rejected.

## Consequences

- agtk pushes to the repository as the user, on a branch that is not the pull request's.
- Every step of the `pr` phase needs GitHub.
- The state is public in a public repository, dismissal reasons included.
- Anyone who can push can edit it. Approval and the relay never read it, so an edit approves nothing.
- A repository whose rules refuse the new branch cannot run the loop.
