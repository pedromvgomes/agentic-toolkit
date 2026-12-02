# A retired label is deleted only by a person

Narrows `docs/adr/0028-a-backlog-item-is-trusted-by-who-wrote-it.md`: its rule that no label is
ever deleted now admits one exception, a **Retired label** deleted by a person. `agtk` stays
read-only, and no skill deletes a label as a step of other work.

The canonical label set changes between releases: `docs/adr/0032-the-backlog-has-three-levels-told-apart-by-labels.md`
replaced `agtk:running` with `agtk:in-progress`. Only the skills that create issues made sure the
canonical labels existed. A repository that had not been planned since the change had no
`agtk:in-progress`, and `implement-backlog-item`'s pickup swap, one `gh issue edit --add-label
--remove-label` call, failed as a whole and left the item `agtk:queued`. The same repository kept
`agtk:running` beside its replacement, with nothing to say that one of the two was dead.

## Decision

**One skill, `sync-labels`, owns the repository's `agtk:*` labels, and every skill that writes an
`agtk:*` label calls it first.** It runs in one of two modes:

- `--sync`, the default and the only mode another skill uses: read the repository's labels once,
  and create or update, with `gh label create --force`, every canonical label that is missing or
  differs in colour or description. It deletes nothing and edits no issue. When the labels already
  match it costs that one read. A failure is reported and is not fatal: the caller goes on, as it
  did before the sync existed.
- `--full-sync`, run by a person: everything `--sync` does, then, for each **Retired label** on the
  repository, add its replacement to every open issue that carries it, when it has one, and delete
  it. Before writing anything it lists what it will change and asks for confirmation, and with
  nobody to answer it stops. A retired label is deleted only once every carry-over to its
  replacement has succeeded. When the local `agtk` cannot name the retired labels, it stops before
  writing anything.

Every read of a repository's labels or issues paginates: `gh`'s default page hides labels past the
thirtieth. `gh label list` and `gh label create` are pre-approved for skills; `gh label delete` is
not, so the delete prompts the person who ran the sync even where the skill's text would not.

**A state change still removes `agtk:queued` when the label it adds is missing.**
`implement-backlog-item` syncs before its first label write, which can be a stop that comes before
the pickup. When a combined `--add-label --remove-label` call still fails because the label to add
does not exist (the sync failed, or the local `agtk` predates the label), it removes the old label
alone and then tries to add the new one. An item with no state label is reported and waits for a
person; an item left `agtk:queued` while a session works on it, or after one stopped, is dispatched
again.

**`agtk` names the retired labels; it does not delete them.** `agtk backlog labels --retired --json`
prints each retired label with its replacement, or none. The list is data in the binary beside the
canonical set, and `agtk` still writes nothing to GitHub.

**Only a label `agtk` names as retired is ever deleted.** The canonical set is whatever the local
binary knows, and a newer release can add a label an older binary has never heard of.

## Considered options

**Delete every `agtk:*` label outside the canonical set.** Needs no retired list. Rejected: run
with an older `agtk` against a repository a newer release has labelled, it deletes the newer
labels and strips them from every issue that carries them, with no way to tell afterwards what
they were.

**Delete only an `agtk:*` label no issue carries.** Never strips a state. Rejected as the main
rule because a retired label that is still in use is the case that matters, and it would stay
forever beside its replacement.

**Delete retired labels on every skill run, without carrying issues over.** Cheap, and a retired
label is gone from every repository the moment a skill touches it. Rejected: a skill run would
strip `agtk:running` from an item before anyone had carried it over, and deletion would become a
side effect of unrelated work instead of an act a person chose.

**Have `agtk` create the labels.** One command instead of a `gh` loop in a skill. Rejected: `agtk`
would write to GitHub, which 0028 keeps it from doing, and it would join the actors whose label
events the trust check has to judge.

## Consequences

- A repository missing a canonical label gets it the next time any label-writing skill runs, not
  only on its next planning run.
- Retired labels stay on a repository until a person runs `/sync-labels --full-sync`. A Factory
  that still applies `agtk:running` by name fails to after that run; the person running it checks
  first.
- "Only by a person" rests on the skill's text, the confirmation and the missing pre-approval for
  `gh label delete`, not on anything a model cannot get past.
- Skills that call each other each sync: `/plan-initiative` and every `write-feature` it calls,
  `/detail-feature` and every `detail-backlog-item`. Every sync after the first costs one read.
- Retiring a label in a later release means adding it to the retired list, with its replacement
  when it has one, in the same change that removes it from the canonical set.
