# A retired label is deleted only by a person

Narrows `docs/adr/0028-a-backlog-item-is-trusted-by-who-wrote-it.md` in three places: `agtk` writes
one thing to GitHub, labels, which are a repository's `agtk:*` labels and the state labels of one
issue; its rule that no label is ever deleted admits one exception, a **Retired label** deleted by a
person at a terminal; and a state change may remove `agtk:queued` from an item. `agtk` still writes
no issue body and no comment, and never applies `agtk:queued`, the one label a trust check judges.

The canonical label set changes between releases: `docs/adr/0032-the-backlog-has-three-levels-told-apart-by-labels.md`
replaced `agtk:running` with `agtk:in-progress`. Only the skills that create issues made sure the
canonical labels existed. A repository that had not been planned since the change had no
`agtk:in-progress`, and `implement-backlog-item`'s pickup swap, one `gh issue edit --add-label
--remove-label` call, failed as a whole and left the item `agtk:queued`. The same repository kept
`agtk:running` beside its replacement, with nothing to say that one of the two was dead.

## Decision

**`agtk backlog labels sync` owns the repository's `agtk:*` labels, and every skill that writes an
`agtk:*` label runs it first.** No skill carries a label loop, and there is no skill wrapping the
command. It runs in one of two modes:

- `agtk backlog labels sync --repo owner/repo`, the only mode a skill runs: read the repository's
  labels once, paginated, and create or update every canonical label that is missing or differs in
  colour or description. It deletes nothing and edits no issue. When the labels already match it
  costs that one read. It goes on past a label it fails to write, then exits non-zero naming each
  one. A failure is reported by the calling skill and is not fatal to it.
- `--full`, run by a person: everything plain `sync` does, then, for each **Retired label** on the
  repository, add its replacement to every open issue that carries it, when it has one, and delete
  it. Before writing anything it prints what it will change and asks for confirmation on the
  terminal. When standard input is not a terminal it refuses before writing anything, and there is
  no flag that skips the confirmation. A retired label is deleted only once every carry-over to its
  replacement has succeeded.

**It writes with the caller's own token,** the same one the `agtk backlog` reads use, so every label
event names the person or session that ran it, as a `gh` call would. The writes go through a client
of their own that can do nothing but label writes; the read client stays unable to write, and the
`backlog` package still names only read results.

**`sync` never adds or removes `agtk:queued`.** The trust check judges who queued an item, and a
carry-over only ever adds a retired label's replacement.

**`agtk backlog state owner/repo#N --to <label|none>` owns an item's state change,** and every skill
that moves an item between states runs it instead of composing `gh issue edit` calls. It reads the
item's labels, removes each of `agtk:queued`, `agtk:in-progress` and `agtk:in-review` the item
carries except the target, in that order, and then adds the target when the item lacks it. The
target is `agtk:in-progress`, `agtk:in-review`, `agtk:failed`, `agtk:needs-human` or
`agtk:needs-info`, or `none` to remove and add nothing. It writes with the caller's token through
`LabelClient`, which gains one method, `RemoveLabelFromIssue`; a label the issue does not carry is
not an error.

- **It never applies `agtk:queued`,** as a target or otherwise. `AddLabelToIssue` still refuses it.
  It removes `agtk:queued` because withdrawing a queuing vouches for nothing, and an item left
  queued while a session works on it, or after one stopped, is dispatched again.
- **Removals come first, one call per label, each attempted whatever the others did.** A failed write
  is recorded and the rest still run, so a label that does not exist on the repository (the sync
  failed, or the local `agtk` predates the label) cannot leave `agtk:queued` on the item as one
  combined call did. The command exits non-zero naming each failure, says on stderr when the item
  still carries `agtk:queued` or ends with no state label, and prints the same as JSON with `--json`.
- **It writes labels and nothing else.** The comment a stop leaves on the item stays the session's,
  posted with `gh`.

**`agtk backlog closes owner/repo#N` names the issues a pull request closes.** It reads, and writes
nothing: the item, its Feature when the item is the Feature's last open sub-issue, and that
Feature's Initiative when the Feature is the Initiative's last open one.

**`agtk` names the retired labels.** `agtk backlog labels --retired --json` prints each retired label
with its replacement, or none. The list is data in the binary beside the canonical set.

**Only a label `agtk` names as retired is ever deleted.** The canonical set is whatever the local
binary knows, and a newer release can add a label an older binary has never heard of.

## Considered options

**A `sync-labels` skill that runs `gh` in a loop, with `agtk` read-only.** Keeps `agtk` from writing
to GitHub at all. Rejected: comparing eleven labels and deciding which to write is deterministic
work done by a model, the `jq`-into-`while` pipeline matches no simple pre-approval so an unattended
run can stop on a prompt, and "only by a person" rests on skill text a model can get past rather
than on a terminal it cannot fake.

**Delete every `agtk:*` label outside the canonical set.** Needs no retired list. Rejected: run
with an older `agtk` against a repository a newer release has labelled, it deletes the newer
labels and strips them from every issue that carries them, with no way to tell afterwards what
they were.

**Delete only an `agtk:*` label no issue carries.** Never strips a state. Rejected as the main
rule because a retired label that is still in use is the case that matters, and it would stay
forever beside its replacement.

**Delete retired labels on every sync, without carrying issues over.** Cheap, and a retired label
is gone from every repository the moment a skill touches it. Rejected: a skill run would strip
`agtk:running` from an item before anyone had carried it over, and deletion would become a side
effect of unrelated work instead of an act a person chose.

**A `--yes` flag for `--full`.** Scriptable. Rejected: a model can pass a flag, and nothing would
then stand between a skill and a delete but its text.

**Write as an App installation.** Label events would not carry the person's name. Rejected: it
needs App credentials on every machine that syncs, and the backlog code is kept away from App keys
on purpose.

**Leave the state change to the skill, composing `gh issue edit` calls.** Rejected: it is
deterministic work a model repeats from prose in every session that moves an item, the fallback for
a missing label is five steps of text carried in context on every run, and a model that misreads one
step leaves an item queued.

## Consequences

- `LabelClient` has five methods: it creates, updates and deletes a repository label, and applies and
  removes a label on one issue. `TestALabelClientWritesLabelsAndNothingElse` pins the five.
- A skill that moves an item to a state needs an `agtk` that has `backlog state`, and checks the
  usage line of `agtk backlog state --help` the way it checks `backlog verify`.
- `Bash(agtk backlog state*)` can be pre-approved: it never applies `agtk:queued`.
- A repository missing a canonical label gets it the next time any label-writing skill runs, not
  only on its next planning run.
- `agtk` needs a token that can write labels wherever a skill syncs. A read-only token makes `sync`
  fail, which the calling skill reports and goes past.
- `Bash(agtk backlog labels sync*)` can be pre-approved: it matches `--full` too, and the terminal
  check is what keeps a model from deleting.
- Retired labels stay on a repository until a person runs `agtk backlog labels sync --full`. A
  Factory that still applies `agtk:running` by name fails to after that run; the person running it
  checks first.
- Skills that call each other each sync: `/plan-initiative` and every `write-feature` it calls,
  `/detail-feature` and every `detail-backlog-item`. Every sync after the first costs one read.
- Retiring a label in a later release means adding it to the retired list, with its replacement
  when it has one, in the same change that removes it from the canonical set.
