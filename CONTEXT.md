# agentic-toolkit
A toolkit that distributes agent definitions (skills, agents, rules, hooks, MCP servers,
settings) from source repos into consumer repos, and a repo-resident memory store that
keeps what an agent learned by exploring a codebase.

## Language

### Distribution
**Definition**:
One unit of agent configuration — a skill, agent, rule, instruction, command, hook, MCP
server, setting, workflow (a **Workflow Definition**, hatua's YAML format, which renders
nothing), or review note (which renders nothing and is read only by a **Review**). Identified
by a (category, name) pair.
_Avoid_: config, artifact, asset

**Category**:
The kind of a **Definition**. The set is closed: skill, agent, rule, instruction, command,
hook, mcp, setting, workflow, review note. Review note is valid only in a **Stack**'s lists;
its directory and list key are both `review-notes`.
_Avoid_: type, group

**Stack**:
A single YAML manifest listing **Definition** entries per **Category**, optionally layering
other stacks under it via `extends:`. Shareable: published in the **Catalog**'s `stacks/`,
pulled in by name or URL from another **Stack** or from an **Entry manifest**'s `stacks:`
field, and able to carry **Review note**s for every repo that composes it. Distinct
from an **Entry manifest** since ADR 0016 — nothing composes *into* a Stack the way `stacks:`
composes shared content into an Entry manifest, and a Stack has none of the Entry manifest's
own fields (`root:`-convention scanning, `context:`, `memory:`, `platforms:`).
_Avoid_: preset, profile, consumer config

**Ephemeral stack**:
A **Stack** a **Consumer** adds to a single render without naming it in its **Entry manifest**.
It is rendered over everything else, including the **Consumer**'s own content, and is gone from
a **Platform**'s output at the next render that includes that **Platform** and does not name the
stack again. It leaves no trace in the **Entry manifest** or the lockfile, so it is never part of
what a colleague or CI renders.
_Avoid_: temporary stack, one-off stack, overlay, session stack

**Entry manifest**:
The document naming a **Consumer**'s own content and composing shared content in — its own
type, not a **Stack** (ADR 0016 reverses an earlier decision that treated them as the same
type). `.agentic-toolkit/manifest.yaml` in the **Toolkit namespace**, with the lockfile
`.agentic-toolkit/lock.yaml` beside it, unless `--config`/`--stack` points the invocation at a
file elsewhere. Every path it names is relative to the directory that holds `.agentic-toolkit/`,
the repository root; a manifest `--config` names outside any `.agentic-toolkit/` directory roots
its paths at its own directory.

Its own `root:` (default `.agentic-toolkit/definitions`) names a directory `agtk` scans by fixed
per-**Category** convention (`root/skills/`, `root/instructions/`, ...) for **Definition**s the
consumer doesn't list by name; an absent per-category subdirectory just means none, not an
error. `context:` (default `.agentic-toolkit/repo.md`) names one optional file — read raw,
rendered first, no **Category** shape of its own. `memory:`
and `platforms:` are honoured only here, as native fields, never on a **Stack**. `stacks:`
composes shared **Stack** content in, the way `extends:` composes one Stack into another —
distinct fields on distinct types, because nothing composes *into* an Entry manifest the way
`extends:`/`stacks:` compose into whatever names them.
_Avoid_: root config, top-level stack, consumer config, local (as a field name)

**Consumer**:
The repo that `agtk` renders into. Owns an **Entry manifest**, a lockfile, and its own
**Memory store**.
_Avoid_: client, target, downstream

**Catalog**:
The directory of **Definition**s and **Stack**s a repo publishes for other repos to consume,
`.agentic-toolkit/catalog/` unless the **Entry manifest** says otherwise, and kept apart from the
**Definition**s the repo uses only itself, under `root:`. It is the default `root:` of every
**Stack**, so a **Stack**'s bare names resolve inside it. A repo consumes its own **Catalog**
the way any other repo does, through a **Stack** it lists, so nothing published is copied into
the repo that publishes it. A remote reference to a repo's **Catalog** may be written
`<repo>.git#<name>`: `#` stands for the **Catalog** path and the **Category** directory of the
list the entry is in, so the reference is the same pin as the long form. It scopes what a
**Bump** scan covers. A repo with no **Catalog** is a plain **Consumer**.
_Avoid_: library, registry, marketplace

**Pin**:
A version a repo fixes for something it depends on but does not own: the git ref of a remote
**Definition** or **Stack** written in an **Entry manifest** or a **Stack** (and resolved in the
lockfile when the repo has one), or an explicit package version written in a **Definition** (an
MCP server's `npx` package, say). A floating reference such as `@latest` is unpinned.
_Avoid_: lock (for the act), version lock

**Bump**:
Moving a **Pin** to a newer eligible version, and only when what rests on it differs in content:
the referenced **Definition**s, the files their actions copy, or the **Stack** file itself. One
**Bump** is one pull request per **Pin**.
_Avoid_: upgrade, update (`agtk update` replaces the binary)

**Cooldown**:
How long a version must have existed before a **Bump** may propose it, set per **Consumer**. A
version younger than that is reported as waiting, with the date it becomes eligible, and is not
proposed. A tag's age is the later of its commit's date and its annotated tag's date; a branch
advances only to the newest commit already older than the window.
_Avoid_: delay, quarantine, hold-back, minimum age

**Toolkit namespace**:
The directory `.agentic-toolkit/` at the root of a **Consumer**, holding everything `agtk`
reads from or writes into the repo that is agentic content, and nothing else. One directory, so
one path is claimed:

- `manifest.yaml` is the **Entry manifest** — what `agtk` opens before anything has told it
  where to look — and `lock.yaml` its lockfile. No committed file points at either; they are
  where the pointing starts. The directory that holds `.agentic-toolkit/` is the root every
  path in the Entry manifest is relative to.
- A subdirectory holds the configuration of one part of `agtk`, under a path that part fixes
  — `code-review/` for the **Review manifest** and its **Review note**s. Fixed rather than
  named by the **Entry manifest**, because `agtk` reads such a directory at a git ref, and a
  branch able to point it elsewhere could point it away from the rules its own change is
  judged against. Absent, that part runs on what is built into `agtk`, and the rest of `agtk`
  carries on; absent the **Entry manifest**, there is nothing to carry on with.

- The committed *content* sits beside them, at paths the **Entry manifest** may override and
  `agtk` defaults: `catalog/` (the **Catalog**), `definitions/` (the **Definition**s only this
  repo uses), `memory/` (the **Memory store**) and `repo.md` (the repo's description, the
  `context:` file). A path a manifest can override is never one `agtk` reads at a git ref,
  which is why `code-review/` stays outside `definitions/`.

Committing the lockfile is the repo's choice and `agtk` does not depend on it. A **Render**ed
tree is outside the namespace and is no place to commit into at all: those paths belong to a
**Platform**, and the ignore rule that covers one reaches whatever is put inside it.
_Avoid_: config dir, dot-directory, toolkit root, the toolkit directory

**Platform**:
A target agentic-coding tool with its own on-disk layout that a **Stack**'s definitions can
render into — `claude`, `codex`, and (declared but not yet rendered) `cursor`, `copilot`,
`opencode`, `agents`. A **Stack** opts additional Platforms in explicitly (`platforms:`);
omitting the field renders `claude` only, unchanged from before Platforms existed. Distinct
from a **Reviewer**'s Provider (the coding-agent CLI a **Runner** invokes, see Code review
below): a Platform is about which files get written for a tool to read, never about
invoking a model.
_Avoid_: adapter, target, tool

**Adapter**:
The package (`source/toolkit/internal/adapters/<platform>`) that **Render**s a resolved plan into one
**Platform**'s on-disk layout. Owns the mapping from each **Category** to that platform's
file conventions, and the policy where a canonical value has no native equivalent — a
converted construct, or a reported skip. The write/track machinery every Adapter shares
lives in `source/toolkit/internal/adapters/fsops`.

**Render**:
Writing resolved **Definition**s into a consumer's layout for each of its opted-in
**Platform**s (`.claude/` + `CLAUDE.md` for `claude`; `.agents/` + `AGENTS.md` + `.codex/`
for `codex`), one **Adapter** run per Platform. The inverse direction of `fetch`.
_Avoid_: install, apply, generate

**Cloud session**:
A coding-agent session that runs in a container a hosting platform provisions for the user,
rather than on the user's own machine. The container starts from a fresh clone, so nothing
the user configured locally is there until something puts it there, and the platform may
supply an identity of its own for what the session commits. Distinct from a **Consumer**'s
working copy on a developer machine, which keeps whatever was set up in it.

**Entry action**:
A step a stack entry asks **Render** to take beside writing the **Definition** it names, listed
under the entry's `actions:` key. The only kind is `copy`, which places files from the entry's
source repository, at its pinned commit, inside the directory the entry renders to — for a skill
that needs files its source keeps outside the skill's own directory. A path names its root
explicitly, `$SOURCE` for the source repository and `$TARGET` for the rendered directory, and no
other name expands. The set of kinds is closed: a stack cannot make Render run code.
_Avoid_: install, hook (a **Hook** is a lifecycle handler), transform, script

**Foreign key**:
A frontmatter key on a skill imported by URL that agtk does not model, such as a skill's own
`hooks:` or `version:`. It belongs to the skill's author, so Render keeps it as written for a
platform that reads it and reports it as dropped for one that does not. A skill defined in the
consumer's own repository has none: an unknown key there is an error.
_Avoid_: extra field, passthrough field, custom field

### Memory
**Note**:
One durable fact about the codebase, in one file, that cost real exploration to learn — an
invariant, a rationale, a gotcha, or a dead end. Never something grep or the LSP answers.
_Avoid_: memory, entry, fact file

**Kind**:
Which of the four a **Note** is: `invariant | rationale | gotcha | dead-end`.

**Anchor**:
A path (or glob) inside a **Note** recording the file the claim was derived from, together
with that file's git blob hash at the time it was stamped. The unit of both provenance and
staleness.
_Avoid_: reference, source, citation

**Stamp**:
Recording current blob hashes and glob expansions into a **Note**'s **Anchor**s. What
`agtk memory anchor` does, and the only sanctioned write to `notes/`.

**Stale**:
A **Note** whose **Anchor**ed content no longer hashes to the recorded blob. Derived on
demand from the working tree, never stored.
_Avoid_: outdated, dirty, invalid

**Confidence**:
The curator's judgment about whether a **Note**'s claim was checked: `verified | suspect`.
Independent of **Stale** — a note can be verified and stale, or fresh and suspect.

**Index**:
The generated `INDEX.md`, the listing of the **Memory store**. One row per **Note**: name,
**Kind**, description, **Anchor** paths. Never hand-authored, and never loaded into a session
eagerly. Committed and lint-checked, it is what the **Curator** and a person read to see the
whole store at once; an **Explorer** routes by **Search** instead of reading it.
_Avoid_: map, catalog, manifest

**Search**:
The ranked, deterministic matching of **Note**s against the files and words a question names, run
by `agtk memory search` with no model call. A **Note** whose **Anchor** covers a named file outranks
any that matches on words alone. It records no **Hit** — only reading a **Note** through `agtk
memory show` does — and a **Stale** **Note** is labelled, never demoted.
_Avoid_: query, lookup, retrieval

**Candidate**:
A finding an explorer staged during a session, with no quality bar applied. Lives in
`candidates/` until a curator promotes it to a **Note** or rejects it. The explorer's only
write: an explorer never authors, stamps or deletes a **Note**.
_Avoid_: draft note, proposal

**Unreadable candidate**:
A **Candidate** whose file cannot be parsed, so it is absent from the candidates a **Curator** can
rule on. It is a finding nobody has ruled on, made invisible rather than resolved, and only a person
can repair it: `agtk memory lint` names it, and a **Curate** run fails while one remains. Never
subject to **Clearing**.
_Avoid_: malformed candidate, broken candidate, invalid candidate

**Verdict**:
What an explorer concluded about an existing **Note** it re-checked because that note was
**Stale**: `still-true | now-false | unchecked`. Recorded on a **Candidate** so the curator
inherits the check instead of repeating it. Never written into the **Note** — that would be
writing **Confidence**, which is the curator's alone.
_Avoid_: status, result

**Deferral**:
A **Finding** the **Fixer** records as real and not fixed in this change, because its fix lies in
code or behaviour the change is not about. It names an open issue that records the finding, is
never of a RED finding unless that finding's **Origin** is pre-existing or its owner chose the
deferral in answer to an **Owner question**, and goes through the **Dismissal check** like a
dismissal unless the owner chose it. It is not a
dismissal: its thread gets no false-positive marking and keeps waiting for a person. Its issue
carries `agtk:deferred` and the finding's **Severity** label (`agtk:severity-red`, `-amber` or
`-green`), and is off the **Backlog** unless it also carries `agtk:backlog-item`.
_Avoid_: postponement, won't-fix, waiver

**Acceptance**:
A RED or AMBER **Finding** its owner has decided to live with, of either **Origin**, an introduced
RED included; never a GREEN remark or a prompt-injection finding, which is left for a person.
It stands for the rest of the review phase: a later pass's finding of the same risk, in the same
unchanged code and no more severe, is a **Dismissal** on that ground, whatever fingerprint the review gave it. The owner records it by running `agtk code-review accept`, which is not
pre-approved and writes an acceptance record into the phase's ledger; it is never the **Fixer**'s
own decision, and the checker refuses an acceptance with no such record. It names the risk that
remains and an open issue tracking the fix, or none. It is not a **Triage** decision, a
**Dismissal**, a **Deferral** or a **False positive**: its thread gets no false-positive marking,
so one at or above the **Approval floor** keeps blocking **Approval**.
_Avoid_: waiver, won't-fix, sign-off

**Hit**:
One read of a **Note** through `agtk memory show`. The numerator that says whether the
**Memory store**'s cost is being repaid. Recorded in a log local to one checkout until a fold moves
it into a **Hit shard**.

**Hit shard**:
A committed record of the **Hit**s one fold moved out of a checkout's local log: per **Note**, how
many reads and the first and last of them. Written by `agtk memory hits fold`, which never commits
it, so it travels with the branch that committed it. A **Curate** run compacts the shards into one
committed file, and the hit rate and the **Cold** list are computed over those together with the
reads not yet folded. Telemetry, not content: it is never a **Note**, and a lost one costs a count,
not a claim.
_Avoid_: hit file, hit log, counter, hit count (for the committed thing)

**Memory store**:
The directory holding the **Index**, `notes/` and `candidates/`, located by `memory.root` in the
entry manifest, `.agentic-toolkit/memory/` by default. Committed, so notes are reviewable in PRs
and travel with the branch that wrote them — which is why its path is one a repo chooses rather
than one a **Platform**'s **Adapter** owns. It sits inside the **Toolkit namespace** as content,
and the **Entry manifest** carries its path.
_Avoid_: memory bank, knowledge base

**Explorer**:
The agent that answers understanding questions by reading the **Memory store** before
exploring, re-checks a **Stale** **Note** it relies on, and stages what it learned as a
**Candidate**. A **Definition**, so it runs inside the session that delegated to it.
_Avoid_: researcher, code-explorer

**Curator**:
The agent that turns **Candidate**s into **Note**s — promoting, merging near-duplicates, and
rejecting anything re-derivable or unverified — then stamps and regenerates the **Index**. The
only author of **Note**s, and the only thing that writes **Confidence**. Unlike the
**Explorer** it is not a **Definition**: it ships inside `agtk` and runs in its own process,
so it gets a context holding the candidates and the **Index**, never the session transcript.
_Avoid_: reviewer, promoter

**Curate**:
One run of the **Curator** over the staged **Candidate**s, or with `--stale` over **Stale**
**Note**s. The one `agtk` subcommand that invokes a model; every other one is deterministic
and safe on the path of a hook.
_Avoid_: promote, sweep

**Clearing**:
Removing a **Candidate** once a **Curate** run has ruled on it. Done by `agtk` after it has checked
the **Curator**'s report against the store, and never by a model call, so a ruled-on **Candidate**
does not come back for a second ruling whatever the **Curator** did or could not do about it. Not
the ruling itself: promoting, merging or rejecting is the **Curator**'s judgment, and **Clearing**
only files away what that judgment finished.
_Avoid_: sweep, purge, cleanup

**Seed**:
One proactive sweep over a codebase whose **Memory store** holds no **Note**s yet, staging
**Candidate**s for a **Curate** run to rule on. Unlike an **Explorer**'s ordinary staging it
answers no question — so the cost bar that asks what an answer cost is meaningless to it, and
it asks instead what a competent reader would get wrong. A **Seed** never authors a **Note**.
_Avoid_: bootstrap, backfill, import

**Cold**:
A **Note** with no recorded **Hit** in the committed record or the local log. The prune signal,
once there have been at least as many **Hit**s as there are **Note**s: a low hit rate says the
store is not being repaid, and the cold list says which **Note**s to drop. Below that threshold the list is non-empty by
arithmetic and says nothing about the notes in it.
_Avoid_: unused, dead, orphaned

### Code review
**Reviewer**:
One configured critic of a change — a name, a **Provider**, a model, and a prompt body. Declared
in the **Review manifest**. The unit that is spawned, and the unit a **Finding** is attributed to.
_Avoid_: agent, critic, panelist

**Runner**:
One configured model invocation — a **Provider**, a model and a prompt body. The shape a
**Reviewer**, the **Judge** and the **Validator** all take, because the three differ in what
they are asked and not in how they are launched. It says nothing about what a run may do:
every run in a review is read-only, and how that is enforced is a fact about the provider
rather than something a **Review manifest** can weaken.
_Avoid_: run, invocation, job

**Panel**:
A named set of **Reviewer**s, with how many instances of each to run and whether findings are
validated. One panel runs per review. Which one is a **Context**'s default, possibly raised by
an **Escalation**. Its **Reviewer**s fill one of two scopes: `full-diff`, which every review runs,
and `critical-focused`, which runs only when the **Critical surface** is touched.

The built-in **Review manifest**'s panels are one `unified` **Reviewer** per **Provider**
(`default`, `default-codex`), and the same with a `security` reviewer beside it (`secured`,
`secured-codex`), each falling back to its twin on the other provider. Each codex **Reviewer**
runs the codex model ADR 0043 pairs with its Claude twin's, `gpt-6.2-sol` beside Opus. None of
them runs a **Judge**, a **Validator**, an **Attacker** or a **Quorum** above one: weighing their
**Finding**s is the **Fixer**'s job (ADR 0043). A custom manifest may name any of those.

A panel may name the **Judge** and the **Validator** that answer for it, instead of the ones the
**Review manifest** declares. A panel is how one context's reviewers are chosen, so it is where
the runs that reconcile them belong: without this a repo reviewing locally with one **Provider**
and its pull requests with another could say so for its reviewers and not for its judge. Both
are overrides — a panel naming neither uses the manifest's, so declaring them on one panel is
never the price of declaring them on all. A panel that resolves no judge reports its reviewers'
findings, folded where two from different runs on overlapping lines under the same category make
one claim, as the review (ADR 0044).
_Avoid_: profile, preset, tier

**Block**:
A **Provider** declining to serve the credential it was given, rather than attempting the run
and failing — reported by `agentic-driver` as `Result.Blocked`, distinct from every other bad
verdict a run can return. It is the one outage `agtk` both routes around and keeps off the pull
request: a **Panel** that stayed unavailable because every run on it was blocked retries once on
its **Fallback panel**, and if that also comes back blocked, the review reports "no verdict" to
the caller without posting anything to the pull request — a block is a credential/quota
condition, not a defect the review invariant exists to surface. An ordinary failure (a bad
schema, a sandbox refusal, a timeout) is not a Block and always posts.

Only `claudecode`'s dialect can report one as of this writing; `codex`'s cannot, so a panel that
runs on `codex` fails ordinarily under load rather than triggering a fallback.
_Avoid_: rate limit, throttle, outage (an outage posts; a Block does not)

**Missing provider**:
A run whose **Provider** could not be started on this machine at all — its CLI is not on `PATH`,
or the binary it resolved to is absent, empty, a directory or not executable — so nothing was
attempted. Like a **Block**, a different provider can fix it, so it counts toward trying the
**Fallback panel**. Unlike a **Block**, it never keeps the review off the pull request: a review
that is still unavailable after the fallback, or that has no fallback to try, posts its "no
verdict" like any other outage, because a missing binary is a setup problem somebody has to
see. A provider that started and then failed — timed out, was cancelled, crashed, emitted an
unreadable stream — is an ordinary failure, not a Missing provider, even though
`agentic-driver` reports all of them with the same error.
_Avoid_: not installed, uninstalled, unavailable (every run that did not answer is unavailable)

**Fallback panel**:
The **Panel** named in another's `fallback:` field, tried once, whole, when every run of the
first panel that did not answer was **Block**ed or hit a **Missing provider**. A run that
answered, or a failure with any other cause sitting alongside them, is not this condition: the review's unavailability
then has a cause a different provider cannot fix, and it must stay as visible as any other
outage. Explicit per panel rather than inferred from a naming convention, because a **Panel**
carries no provider of its own — each **Runner** in it does — and inference would silently
break on a manifest that names its panels differently. Retried whole rather than by role: a
**Panel**'s **Reviewer**s, **Judge** and **Validator** are not decomposable, so a block that
hits only the judge still re-runs the reviewers too, on the other provider.

Refused, at parse time, if it costs less than the panel declaring it — equal cost is the floor,
not the ceiling. A panel an **Escalation** rule raised is not allowed to fall back to one the
rule would not have chosen; that would spend a fraction of the review the rule asked for and
say nothing about it. Refused too if it shares a provider with the panel declaring it: "a
different provider" is the property enforced, not a convention a manifest is trusted to follow,
because a shared provider recurs into the identical block instead of recovering from it.

A `security:prompt-injection` **Finding** the first panel's reviewers already caught survives
into the fallback panel's own verdict, matched by fingerprint, even when the fallback panel's
reviewers do not independently reach it — the one place this pipeline still reattaches a
finding across two different runs, because the retry that recovers a block is otherwise the one
path that could convert an already-detected injection into a review that reads as clean.
_Avoid_: retry, backup panel, secondary

**Context**:
What a review runs against — the local working tree, or an open PR. It names the default
**Panel**, and it decides what a run is obliged to do rather than what it may: a context that
posts validates every **Panel** that does not set `validate: false`. One manifest therefore
describes both the pre-push review and the PR review.
_Avoid_: environment, mode, target

**Escalation**:
A rule that raises the **Panel** above the **Context**'s default when a change meets its
condition. Rules only ever raise, so a mistaken rule costs money and never yields a shallower
review than the default; every rule is evaluated and the highest target wins, so their order
carries no meaning.

"Highest" is what a **Panel** spends — its **Reviewer** count times its **Quorum**. Depth needs
a total order over panels and panels carry only names, so the order is the thing "deeper"
already meant. A declared rank would be a second thing to keep true, and a manifest whose
`deep` panel was cheaper than its `standard` one would then be ordered by an adjective rather
than by what it does. Equal cost is not a raise.
_Avoid_: matcher, trigger, override

**Signal**:
A property of a change that `agtk` detects itself — a touched concern like `auth`,
`concurrency` or `fix-revert`. The vocabulary is closed and ships with the binary, because
detecting one is language knowledge that has to be tested somewhere other than a consumer's
YAML. A repo names paths instead.
_Avoid_: heuristic, marker, flag

**Exclusion**:
A changed file no **Reviewer** is shown, and which counts toward nothing a rule measures. Most
are mechanical — the file changed, but nobody wrote the change: a lockfile, a vendored tree, a
generated file, a binary, a pure rename, a symlink. That vocabulary is closed and ships with
the binary, for the reason **Signal**'s is.

A repo adds its own as globs, for the one thing detection cannot reach: source a person wrote
that is not worth a review's budget. It only ever removes files, which is the opposite
direction from an **Escalation**, so it is declared in the **Review manifest** rather than
given on a command line — committed where anyone can read it, and read from the base ref, or
the **Rules base**, so a branch cannot exclude itself. A repo's own reason is reported ahead of a mechanical one,
because only it points at a line somebody can edit.
_Avoid_: ignore, skip, filter, exemption

**Critical surface**:
The files of a repo whose defects cost the most, declared in the **Review manifest** under
`critical:` and, in a context that posts, read from the base ref, or the **Rules base**, so a
branch cannot declare its own files non-critical.
A change touches it when a changed file belongs to it. It is the union of its sources, each of
which returns the critical files in a change with a reason per file, shown by `explain`. A
source that cannot answer leaves a file unclassified, never non-critical.
_Avoid_: hot path, hotspot, core files

**Critical-focused reviewer**:
A **Reviewer** a **Panel** lists in its `critical-focused` scope. It is shown only the diff of the
changed files in the **Critical surface**, told those files are a chunk of a larger change, and
may still read the whole tree. Its runs join the panel's only when the panel lists such a
reviewer, the **Critical surface** is non-empty and a critical file changed, and the critical
files are fewer than the reviewable changed files; in any other review the panel is what it
would be without the scope, and none of those cases is a gap. When its runs are on the plan and
do not answer, after the **Fallback panel**, the review is partial like any other unanswered
run. Its **Finding**s go through the panel's **Judge**, **Validator** and fold together with the
`full-diff` reviewers', and agreement between runs is counted across both. The same **Reviewer**
may fill both scopes; the scope decides what it is shown. A **Panel**'s cost for ordering — an
**Escalation**'s "highest" and a **Fallback panel**'s floor — counts the `full-diff` scope only,
because the other is conditional.
_Avoid_: second panel, hotspot reviewer, role (a **Runner**'s role is reviewer, judge or validator)

**Finding**:
One issue a **Reviewer** reports: a file, a line range, a severity, an **Origin**, a **Failure
scenario** and a body. A finding without a failure scenario is not accepted. The unit **Judge**ment is applied to
and the unit that becomes an inline comment. One the **Validator** could neither confirm nor
disprove is **unverified**: kept one severity lower and marked, and the **Judge** cannot drop,
raise or demote it again. An unverified finding counts at its lowered severity.
_Avoid_: issue, comment, result

**Failure scenario**:
The inputs or state that lead a change to a wrong result or a crash, stated by the **Reviewer**
that files the **Finding** and answered by whoever disputes it. It is what the **Validator** tries
to make impossible and what an author's reply names, so a finding cannot be dismissed by assertion.
Not part of the **Fingerprint**.
_Avoid_: reproduction, impact, rationale

**Origin**:
Whether a **Finding**'s defect was introduced by the change, or was already reachable before it:
`introduced` when the defect, or the path that reaches it, does not exist at the change's base;
`preexisting` when the same input already failed the same way there. Judged against the base of
the whole change, the one its branch merges into, never against a narrowed pass's range, so code
the branch itself added stays introduced in every pass. When it is not known it is introduced,
and two findings merged into one are introduced if either was. Only a pre-existing RED may be a
**Deferral**.
_Avoid_: preexisting flag, legacy bug, old code

**Attacker**:
A **Reviewer** running the `builtin:attacker` prompt, which a custom **Review manifest** may run
beside its axis reviewers; the built-in manifest runs none. An axis reviewer starts from a
category and looks for instances of it; the attacker starts from how to make the change fail in
production and follows the failure across axes. It files each finding under the axis the failure
belongs to, and a panel names it `solo` so it runs once whatever the **Quorum**.
_Avoid_: red team, adversary

**Judge**:
The single run that reads every surviving **Finding**, merges near-duplicates, sets final
severity and decides which reach the PR. A custom **Review manifest** may name one; the built-in
manifest names none, and a **Panel** without one reports its reviewers' findings as the review.
It reconciles a set; judging one claim on its own evidence is the **Validator**'s job, and the
two are separate because they are different questions. It decides; it does not transmit — the
App credential never enters a model's process, so `agtk` alone calls GitHub. The same separation of authority from
action that ADR 0003 makes for the **Curator**.
_Avoid_: reducer, arbiter, referee

**Quorum**:
How many independent instances of each **Reviewer** a **Panel** runs, except those it names
`solo`, which run one. A custom **Review manifest** may set one; every built-in panel runs one
instance of each reviewer. Agreement between independent runs is the confidence signal: a
**Finding** two runs reach independently, including an attacker and an axis reviewer, is
corroborated, and corroboration is what spares it from demotion.
_Avoid_: duplicates, redundancy, disputed

**Validator**:
A run handed one candidate **Finding** and its evidence that defends the change against it, and
carries the burden of proof: it rejects the finding only by citing the code that makes its
**Failure scenario** impossible, and a finding it can neither confirm nor disprove is **unverified**.
A custom **Review manifest** may name one; the built-in manifest names none, and every built-in
**Panel** sets `validate: false`. A panel that leaves `validate` unset is validated in a
**Context** that posts; a posted review says its findings were not checked only when its panel
asked for validation and no validator answered. Independent of the
**Judge** by construction — it sees one claim, not the set — which is the whole of what it adds.
_Avoid_: verifier, checker, second pass

**Fixer**:
The step that acts on a review's **Finding**s, separate from the **Reviewer** that raised them. It
**Triage**s every finding, applies the fixes, and keeps the **Dismissal**s it made. The reviewer
is never handed what the fixer decided. On a pull request
the `pr-review-resolver` skill plays the fixer, so "resolver" names that skill and not the role.
_Avoid_: remediator, author

**Triage**:
The **Fixer**'s decision on each **Finding**: fix, dismiss or escalate. One fresh Opus run per
pass reads all of that pass's findings against the code. A dismissal needs cited code evidence; a
finding it cannot settle with evidence is escalated, and an escalation is settled without a
person: a small local fix is applied, otherwise a fresh run tries to reproduce the **Failure
scenario**, and a finding it cannot reproduce is dismissed. The one exception is a
`security:prompt-injection` finding, which is never dismissed or fixed but left for a person, and
a phase is not clean while one stands. **Acceptance** by the owner is an outcome a person
settles, never the **Fixer**: the Fixer records a finding as accepted only once the owner has.
_Avoid_: judgement, verdict, validation

**Worth fixing**:
What a **Finding** is when its **Failure scenario** can be triggered in the code as it ships, by a
caller in the tree, an input from outside the program or a public API's documented use, and somebody
loses something by it. One that needs two or more unlikely conditions at once is worth fixing only when
it would leak, corrupt or bypass access, or its owner answered about it in an **Owner question**.
Decided in **Triage** before any fix, and never because a fix failed. A
finding that is not worth fixing is a **Dismissal**.
_Avoid_: important, valid, actionable

**Redesign**:
One fresh run's replacement for a fix that kept causing **Finding**s **Worth fixing** after one
correction. It is handed the original finding and everything the earlier attempts caused, and
rethinks the approach they share: it may remove what keeps needing fixes. Another patch, or a neater
rewrite of the same idea, is not one.
_Avoid_: retry, rework, patch

**Owner question**:
A **Comment thread** the App opens on a pull request when the review loop cannot go on without its
owner's decision, with `agtk:needs-human` on the pull request. Answered by a reply from an account
with write access other than the App. The label is only a signal, and taking it off answers nothing. It is not a **Finding** and its post is not a **Review**.
_Avoid_: escalation, prompt, approval request

**Dismissal**:
A **Finding** the **Fixer** has decided not to act on, with the code evidence for it. A finding
that is not **Worth fixing** is dismissed with its callers cited as evidence, whatever its **Failure
scenario** would damage if it could happen, or, when something reaches it, with the unlikely
conditions it needs as the reason; one that is reachable and leaks, corrupts or bypasses
access is never dismissed on that ground. One whose whole harm the **Threat model** accepts is dismissed
on that entry, unless the change edits the document, and one that repeats a risk under **Acceptance** is
dismissed as that risk. A `security:prompt-injection` finding is never dismissed at
all. A finding dismissed for yielding nothing needs a cited line showing who can write its hostile input,
that writer already holding at least what the failure would give them, on the same axis, and a reason
why the gap it comes from is not worth closing where it starts. A change
that removes the behaviour a finding concerns is never its fix, unless the finding's own claim is
that the code should not exist.
Never handed to a **Reviewer**. On a pull request a dismissal is
published as a **False positive** marking, an `agtk: false positive` reply on the finding's
**Comment thread**, which is what clears it for **Approval**, except one dismissed as an accepted risk
of the phase, which keeps blocking it as the accepted **Finding** does; a local one lives in a run-state
ledger outside the reviewed tree. The **Dismissal check** reads them from there.
_Avoid_: rejection, suppression

**Dismissal check**:
The one run, before a review phase ends, that re-reads only the **Dismissal**s against the
code. It runs whether the phase ends clean or at its pass cap or a stall, so a dismissal is never
left unanswered because the passes ran out. Its verdict is final: a dismissal it overturns goes
back to the **Fixer** as a fix, or to the owner when it repeats an accepted risk and the check could
only not tell the two apart, and the fix is covered by the next review of the fix commits but
is not itself checked again; at the cap, that fix is a commit no review has read.
_Avoid_: second opinion, appeal, audit

**Review**:
The one artifact a review run posts: a single GitHub review with event `COMMENT`, carrying a
summary body and one inline comment per surviving **Finding**. A review run posts nothing else
— **Approval** is a separate act, reachable only from its own subcommand.
_Avoid_: report, verdict, comment

**Severity**:
How much a **Finding** matters: `RED | AMBER | GREEN`. RED and AMBER are both defects and
differ in the strength of the claim rather than in what they oblige: each must be fixed, or
marked a **False positive**, before **Approval**. GREEN is a remark, and obliges only that its
**Comment thread** be resolved. Unattended, the **Fixer** still fixes a GREEN remark whose fix
is small and changes no behaviour, but only while a later pass remains to review that commit;
with a person present, the person's approval of the plan that names the fix stands in for that
pass.

AMBER is the default **Approval floor**, so "at or above the floor" reads as "a defect rather
than a remark". A repo that wants only RED to oblige a fix sets the floor to RED.
_Avoid_: priority, level

**Approval**:
A GitHub review with event `APPROVE`, posted by the App so it counts toward a repo's required
approvals — which a solo author cannot satisfy alone, since nobody may approve their own PR.

It counts only because the App can push. GitHub weighs a review by whether its author has write
access, and drops one that does not out of the set it decides from, so the App's write grant on
repository contents is what makes an approval an approval rather than a decoration. See ADR
0009.

Granted only when a **Review** exists for the PR's current head commit and reached a verdict,
every **Finding** it reports at or above the **Severity** floor is marked a **False positive**
or was deferred or cleared by its owner in answer to an **Owner question**,
and no **Comment thread** on the PR is unresolved. A **Review** that read only what changed since
an earlier one speaks for the whole change together with it, back to one that read everything; a
**Finding** from an earlier one that the head's did not repeat is cleared by a **False positive**
marking, or by an answer from somebody with write access on a thread that is then resolved —
never by its absence, since the head's **Review** did not read that code. See ADR 0018. One its owner
was asked about waits for their answer instead (ADR 0068). Nothing overrides any of it. A defect is
cleared by changing the code or by its owner's answer, and a wrong **Finding** by saying so on the PR,
and those are the only ways: there is no flag that approves anyway, because one would make the whole of this
a checklist rather than a control.

A **Review** here is presumed to be what a panel actually produced. The one exception is a
**Relay**'s `run --pr` leg, which posts a review this process computed elsewhere and never runs
one itself — see **Relay**'s own note on the trust that requires and the condition it depends on.



Never reachable from a review run. No model decides it, no tool grant contains it, and the
**Judge** cannot reach it: a run that could approve the code it just reviewed is the hazard
GitHub blocks `GITHUB_TOKEN` approvals to prevent. A person types the command, or the **Factory**'s
**Finishing step** runs it through the same check and no other path.
_Avoid_: sign-off, gate, merge

**False positive**:
A **Finding** somebody with write access has said is not a defect, marked by replying on its
**Comment thread**. It clears that finding for **Approval** and nothing else: the thread
stays, the comment stays, and a later **Review** reports the finding again while the code still
quotes the same evidence.

A reply rather than resolution, because the two are different claims. Resolving says the
conversation is finished; it does not say the defect was never there, and a **Severity** at or
above the floor is a defect until somebody writes down that it is not.

An agent acting for somebody with write access may write the marking. A thread is resolved by its
author: the App resolves the threads of its own **Finding**s, and only on evidence: a whole-change
**Review** of a later head whose **Reported marker** no longer names the finding, a **False
positive** marking, or a GREEN **Severity**. A thread a person wrote is resolved by that person. A
**Deferral**'s thread and a prompt-injection finding's are never resolved by the App. See ADR 0062.

Write access rather than anyone who can comment, because the author of a change is the party a
review does not trust. A **Finding** its own author could dismiss is one an injected
instruction can dismiss too, and that is the conversion ADR 0007 exists to prevent, reached at
the last step instead of the first.
_Avoid_: suppression, waiver, dismissal, ignore

**Review root**:
The copy of the code under review that `agtk` writes outside the project directory, one file
at a time from `git ls-tree`. No **Reviewer** ever runs with it as its working directory —
that is the **Review workdir** — and the instruction files a coding-agent CLI discovers by
walking upward (`AGENTS.md`, `AGENTS.override.md`, `TEAM_GUIDE.md`, `.agents.md`,
`CLAUDE.md`, `.codex/`, `.claude/`) are never written into it, so there is no window in which
they exist to be neutralised.

Written rather than checked out, because both ways of checking out hand the reviewed branch
something. A `git worktree` leaves a `.git` behind, which gives a codex reviewer the whole
repository through a directory the sandbox has no reason to refuse. `git archive` honours the
reviewed head's own `.gitattributes`, so `export-ignore` lets a branch hide files from the
review and `export-subst` lets it rewrite them. Codex has no equivalent of
`--setting-sources ""`, so discovery is closed by where the child runs and what that directory
holds, not by a flag.

A symlink or a gitlink in the tree is refused and named rather than written: either one makes
"the reviewed code is a copy outside the project directory" untrue, since following it leads
back out.
_Avoid_: checkout, workspace, head, worktree

**Review workdir**:
The empty directory a **Runner**'s child process actually runs in — a sibling of the **Review
root**, holding nothing and belonging to no repository. It is what makes "no reviewer runs
with the reviewed code as its working directory" a fact about the filesystem rather than an
instruction: everything under the review root is material a run opens by absolute path, and
nothing above the workdir is a project to walk up into.
_Avoid_: scratch dir, sandbox, cwd, temp

**Fingerprint**:
What identifies a **Finding** across runs: its path, its category and the code it quotes,
hashed. Not its line, which moves on every push, and not its prose, which differs between two
runs describing one bug — so identity means "this code, this kind of problem". Carried in a
posted comment so a later run reads it rather than re-deriving it.
_Avoid_: id, key, hash

**App registration**:
The GitHub App id and private key one machine holds, in agtk's own config directory. What a
**Review** is posted as, and what posting or approving one always requires — on this machine, or
on a **Relay**'s, since a relay posts through a registration of its own rather than around this
requirement. A read that only needs to see GitHub state, such as `explain --pr` or `run --pr`
with `--dry-run`/`--no-post`, needs neither: on a machine holding no registration at all it falls
back to a token in `GH_TOKEN`, then `GITHUB_TOKEN`, then `gh`'s stored login for github.com, while a broken or half-written registration
still refuses rather than being read around, or relayed around — the same rule both follow.
Registered once per machine rather than once per repository, and never written into a
repository — a fork, a clone or a leaked secret scan has nothing to find. The key is readable by
its owner alone, and one any other account can read is refused rather than used: the blast
radius of an App key is one machine, and a key a second account can read makes that untrue.

The short-lived installation token minted from it is held in memory for one run and written
nowhere. It reaches every repository the App is installed on, so it never enters a model's
process — a **Reviewer** inherits the operator's environment, which is why the token is
passed as an argument rather than placed in one.
_Avoid_: secret, credential file, PAT

**Relay**:
The repository `AGTK_CODE_REVIEW_RELAY=owner/name` names, whose own GitHub Actions workflow
holds an **App registration** of its own and posts or approves a **Review** through it when this
machine holds none. What it is dispatched with differs by action. `approve` has no panel to run
and hands the relay only the pull request; the relay's own run is `agtk code-review approve --pr
N` from scratch, exactly as it would run on a registered machine. `run --pr`'s posting path runs
the panel on *this* machine instead — reading the pull request through the same token fallback
`explain --pr` uses — and hands the relay the review it already computed, as the JSON
`code-review post` reads; the relay's own run is `code-review post`, which posts that review as
the App and starts no model. Either way this process waits on the run it dispatched, reporting
only whether it succeeded and where — never what it posted, which stays on the pull request and
in a log this process never reads.

The token that dispatches either (`GH_TOKEN`, `GITHUB_TOKEN` or `gh`'s stored login, the same sources a read falls
back to) reaches only the relay repository — triggering and reading its own Actions runs, and
for `run --pr` carrying the computed review in the dispatch's own input — and never the
repository under review; the relay's own GitHub Actions workflow is what reaches that
repository, through its own installation token and the App id and key it holds. A broken or
half-written registration on this machine still refuses rather than being relayed around, the
same rule a read follows.

`--force` and `--full` are accepted under a relay rather than refused: the token fallback that
reads the pull request for `run --pr` always reports `ByViewer: false` (ADR 0019), so this path
never finds a review by this installation to vouch for and already reviews the pull request
whole, exactly what either flag asks for regardless of whether it is passed. `--json` still
refuses: a relayed
run reports only how the relay's run ended, not the review `--json` promises. Its own default
branch must be named `main` — a dispatch names that branch directly rather than asking GitHub
which one is the default, and a relay repository whose default branch is called anything else
has every dispatch refused with GitHub's own "no ref found" error.

Trusting the review a `run --pr` dispatch carries is a deliberate, narrower trust than trusting
the relay's own registration: whoever holds a token that can dispatch the relay's GitHub
Actions workflow can make it post any review body, under the App's real identity, for the pull
request's current head — including a body that claims a clean verdict. `agtk code-review post`'s
own check refuses a different event, a stale head, or a mismatched file-comment commit, but it
does not, and cannot, verify that the body it is handed came from an actual panel run. See ADR
0020's Decision and Consequences for the accepted trade-off and the condition it depends on: a
relay repository kept private to the people who are also the ones whose pull requests it posts
to.
_Avoid_: CI, pipeline, bot job

**Fingerprint marker**:
The HTML comment a posted inline comment carries its **Fingerprint** in, invisible in
rendered markdown, so a later run reads identity off the PR rather than re-deriving it. It
names the scheme's version, because a change to what is hashed makes every existing marker
mismatch — and without a version that reads as "every finding is new" rather than as "the
scheme moved".

Two words, because the bare noun belongs to **Signal**, which lists it under `_Avoid_`. A
comment carrying a fingerprint and a detected property of a change are unrelated things, and
a glossary that gave them one word would ban it for one of them and canonise it for the
other.
_Avoid_: tag, sentinel, watermark, marker (bare)

**Comment thread**:
One conversation on a pull request's diff, rooted at the comment that opened it. State is read
back off the pull request on every run and never cached: the pull request is what a person
actually looked at, and it survives a fresh clone. Its state is what a re-review turns on — an
**open** or a **resolved** thread carrying a **Finding**'s **Fingerprint** withholds that
finding, and an **outdated** one does not, because GitHub collapses an outdated thread and the
finding is invisible where the code now lives. Nor does one the App resolved as fixed: a finding
reported again after that was not fixed, and is posted again.

A thread hangs off a line, or off a whole file where a **Finding** names no line the change
adds. The second is the only way a finding stated in the **Review** body becomes something a
person can answer, and a finding naming a path the change does not touch can be neither — it is
stated in the body alone, and blocks nothing, because `agtk` can offer no way to answer it.

Resolution ends a conversation; it does not clear a defect. **Approval** requires every thread
resolved, and separately requires each **Finding** at or above the floor to be marked a **False
positive** — so resolving is necessary for approval and never sufficient.

Only a thread the App itself opened carries an identity. Anyone who can comment on a pull
request can type the characters that open a **Fingerprint marker**, and one naming a finding's
fingerprint would make a review silent about code somebody chose without touching the code.

Read over GraphQL. REST reports neither resolution nor staleness — it answers `position: null`
for a comment whose code has moved and says nothing at all about resolution — so two of the
four states have no REST answer, and they oblige opposite things.
_Avoid_: conversation, discussion, comment chain, review thread

**Suppression**:
A **Finding** withheld from a **Review** because a **Comment thread** already carries its
**Fingerprint**. Deterministic and `agtk`'s: it happens before the **Judge**, so a withheld
finding is never issued an id and the judge — which answers with ids `agtk` issued — cannot
restore one. The judge narrows further and never widens.

One-directional in the other sense too: a thread list that could not be read withholds nothing
and says so. "Nothing was withheld" is what a clean pull request produces and what a failed
read produces, and only one of them means the pull request is clean.

A `security:prompt-injection` finding is never withheld. ADR 0008 carves it out of the judge's
reach because a dropped one converts an injected instruction into a clean review, and a
suppressor that removed it first would open that hole from the other side.
_Avoid_: dedupe, skip, filter, squelch

**Reported marker**:
The HTML comment a posted **Review**'s body carries beside its **Review marker**, naming every
**Finding** the run still reports by **Fingerprint** and **Severity**, those withheld by
**Suppression** included. It is what makes a finding's absence mean something: the **Review
marker** names only what was not withheld. A run that cannot vouch for the whole list carries none,
and a **Review** without one is no evidence that anything was fixed.
_Avoid_: observed list, seen findings, marker (bare)

**Review marker**:
The HTML comment a posted **Review**'s body carries, naming the commit reviewed, the earlier
commit it read on from when it read only what changed since, whether the run reached a verdict, every surviving **Finding** by **Fingerprint** and **Severity**, and
which of them `agtk` could give no **Comment thread** to. It is how **Approval** learns what the
last review found, since nothing is persisted and the pull request is the only record.

The last of those is what keeps the gate from demanding an answer nobody can write: a
**Finding** with no thread blocks nothing, and a `security:prompt-injection` finding with no
thread blocks everything.

In the body rather than in the comments, because a **Review** is one statement about one commit
and some of its findings never become comments at all. A per-comment record could not carry a
finding with no line, and could not say that a run reached no verdict — which is the one thing
approval must never read as a clean review.
_Avoid_: summary, header, footer, marker (bare)

**Review manifest**:
`.agentic-toolkit/code-review/manifest.yaml`: the single declaration of **Reviewer**s, **Panel**s and the
prompt bodies they use. Read by `agtk code-review` and by nothing else. A roster a skill also
carried would be a second one, and the two would disagree the first time either changed. Its
path sits in the **Toolkit namespace**'s directory and is fixed there rather than set by the
**Entry manifest**, for the reason every path in that directory is.

Its top-level nodes are each the repo's or the built-in manifest's, never a mix: a node a repo
declares is used whole, a node it omits is absent, and a node it sets to `inherit` is the
built-in manifest's, whole, with the built-in's leniency toward a rule that cannot be evaluated. A repo that adopts the built-in roster and adds only its own **Critical
surface** therefore says `inherit` for every other node.
_Avoid_: panels.json, roster file, review config

**Review note**:
A document a repository writes for its own **Review**s, in `.agentic-toolkit/code-review/notes/`:
what matters in this repo, the rules a change is held against, and repo documents it includes.
Independent of the **Review manifest**, so a repo that keeps the built-in panels still has its
own notes. A note may name the paths it applies to, and then reaches only a change touching one
of them. Read with everything it includes at the change's base, or its **Rules base**, never from
the branch under review. A repo with no notes gives its reviewers no repo rules: no document is read for it by
default.

A **Stack** may also carry notes, as a **Definition** of its own **Category**, and a repo that
composes the **Stack** is reviewed against them before its own. A stack note includes
**Definition**s of the same **Stack** by name, so the rules a **Platform** is rendered with and
the rules a **Review** holds a change to can be one document. A repo note of the same name
replaces a stack note, as a local **Definition** replaces a **Stack**'s. Which **Stack**s apply
is read from the **Entry manifest** at the change's base, or its **Rules base**, never from the
branch under review, and their content comes from the lockfile at that base (the machine's own when the base commits
none) and the source cache; a **Review** makes no
network call, and a cache that lacks a **Stack** is an error naming `agtk sync`, never a note
silently skipped. A repo's own **Definition**s may not be notes: those are read from the
working tree, which a branch controls.
_Avoid_: conventions, convention docs, review instructions, house rules

**Rules base**:
The commit where a stacked change left the branch its GitHub stack lands on, and what a **Review**
of it reads its rules at: the **Review manifest**, prompts, **Review note**s, **Entry manifest**,
**Stack**s and lockfile. The branch below is unmerged, so nothing is read there as a rule, while the
diff, a note's paths and a **Finding**'s **Origin** are still measured against it. A pull request
above the lowest of a GitHub stack has one, as does a local review given `--rules-base`; other
changes have none. A file changed since it is the change's own, so what a lower branch wrote cannot
support a no-gain or accepted-risk **Dismissal**.
_Avoid_: landing base, stack base

**Base documents**:
A repository's own Markdown documents as they stand at a change's base (on a pull request, at the
tip of the branch it lands on; on a local stacked change, at the **Rules base**), given to a
**Review** beside the code under review and without the platforms' instruction files. A **Review note** points at one by
path instead of including it, and the reviewer never takes a rule from the branch's copy.
_Avoid_: context docs, convention docs, reference docs

**Threat model**:
The document (`docs/THREAT_MODEL.md`) in which a repository's owner states who and what is trusted,
which input is not, what may be logged and which risks are accepted. Written for whoever writes,
reviews or triages code. Not the security policy, `SECURITY.md`, which tells people how to report a
vulnerability.
_Avoid_: security model, security doc, security policy

### Feature flow
**Predecessor**:
A **Backlog item** another item is blocked by, through the issue's blocked-by link. An item does
not start until each of its predecessors is closed as completed or, in a stacked run, has its pull
request in the **Feature stack** the item joins. The first **Slice** of a plan has none.

It decides *waiting*, not *where*: the branch an item starts from is the one its body's `Source:` line names or, in a
stacked run, the one its caller names, and a predecessor only says when that work may begin.

Not "gate", which **Approval** already lists as a word to avoid. The two are different enough
that one word for both would be a real loss: a predecessor is a fact about ordering that any
session can read from GitHub, and approval is a control that no model may reach.
_Avoid_: gate, dependency, blocker, prerequisite

**Slice**:
One pull request's worth of a plan, carried by its own **Backlog item**. A plan spanning several
slices names them in landing order, and each slice's item has the item of the slice before it as
its **Predecessor**. A plan of a single slice has one item and no predecessor.
_Avoid_: phase, stage, milestone, chunk

**Wave**:
The **Backlog item**s of one **Feature** that may be implemented in parallel: each item's
**Predecessor**s are done or sit in an earlier wave, and no two items of the wave declare the same
file. A wave is done when its pull requests have merged or, in a stacked run, when each is in the
**Feature stack** and the session that opened it has ended without a stop.
_Avoid_: stage, phase, tier, batch

**Feature stack**:
The one GitHub stack that holds the pull requests of a **Feature** the **Factory** runs without
waiting for merges: the lowest targets the source branch, each other one the branch of the pull
request below it. Such a run is a stacked run. Items of one **Wave** are built side by side and
join the stack one at a time. Unrelated to a **Stack**, which is a manifest; say "Feature stack" in
full.
_Avoid_: chain, train, PR stack, stack (for this)

**Task**:
A unit of work inside a **Backlog item**, and the unit one **Implementer** is given: a
description, the files it is expected to touch, and a **Complexity**. Tasks land in order and one at a
time, so a task is also the unit that gets committed, reviewed, or sent back.
_Avoid_: step (a **Step** is a unit of a **Workflow Definition**), item, ticket

**Complexity**:
Which model a **Task**'s **Implementer** runs on: `routine | intricate`, for sonnet and opus.
`routine` is the default; an `intricate` task carries a one-line reason, because opus is the
exception the reason has to earn.
Two values rather than three, because a third would need a rule for what it selects and there
is no third model in the flow to give it.
_Avoid_: difficulty, size, weight, effort

**Coordinator**:
The main session that reads a **Backlog item** verified by `agtk backlog verify`, spawns one
**Implementer** per **Task**, reviews what comes back and decides whether it lands. Never a
subagent — not because nesting is refused, since it is allowed three layers deep, but because
the coordinator's model is the one thing in the flow that outlives a single call, and a
delegated coordinator would hold the implementers' transcripts in the context the flow exists
to keep clear.
_Avoid_: orchestrator, driver, parent

**Implementer**:
The subagent handed exactly one **Task** and the files it is expected to touch. It returns a short
structured report and nothing else: its transcript never reaches the **Coordinator**, which
reviews the diff instead. Denied the `Agent` tool, so "one implementer at a time" is a fact
about its tool set rather than a sentence it is asked to honour.
_Avoid_: worker, executor, builder

**Backlog**:
The set of a repo's open **Backlog item**s, in every state. One per repo; it is read from GitHub
on demand and kept nowhere else.
_Avoid_: queue, docket, board

**Backlog item**:
A GitHub issue in the **Backlog**: the unit the **Factory** moves through its states and the
**Dispatcher** picks up. It carries the `agtk:backlog-item` kind label, its state, its
**Predecessor**s and its place under a **Feature**; its body carries the work — goal, **Task**s,
verification. Only the body is ever read as work: comments on it never are. An open issue that
carries a state label and no kind label is read as a backlog item.

Not an issue of GitHub's native type Task, which nothing reads: a toolkit that ships to
user-owned repositories cannot rely on a type it has no way to create.
_Avoid_: ticket, story, card, job

**Stub**:
A **Backlog item** whose body holds a goal and nothing to implement yet. Carries `agtk:stub`,
is detailed by `detail-feature` or `detail-backlog-item`, and is never queued while it is a stub.
An item whose body is detailed but leaves something open carries `agtk:needs-info` instead, and
is refused the same way until it is detailed again.
_Avoid_: placeholder, skeleton

**Feature**:
One behaviour of the product, carried by an issue with the `agtk:feature` kind label and a
sub-issue of an **Initiative**. Its body is detailed for people, not for implementers: what the
behaviour is, how it is told to be done, and a **Mockup** of every screen it touches. Its
**Slice**s' **Backlog item**s are its sub-issues; it is never one itself — never dispatched,
never in a state — and it closes when its last item closes.
_Avoid_: epic, request issue, parent issue

**Initiative**:
The issue a request is planned under, with the `agtk:initiative` kind label. Its **Feature**s are
its sub-issues, and a request that plans one Feature still has one. Its body holds the request,
the decisions that span Features and the order they land in. Like a Feature it is never
dispatched and never in a state, and it closes when its last Feature closes.
_Avoid_: epic, project, programme

**Mockup**:
The picture of one screen a **Feature** touches. Its editable source is a Penpot file, and the
Feature's body embeds a PNG export of it from the unprotected `mockups` branch, pinned to a commit
SHA, so the body a run is verified against holds the picture itself and not a link whose target
can change.
_Avoid_: wireframe, design, screenshot

**Retired label**:
An `agtk:*` label an earlier release used and the current one does not, as `agtk:running` is.
`agtk` names each one, with the label that replaced it when one did. Only a retired label is
ever deleted from a repository, and only by a person: an `agtk:*` label `agtk` does not name
may belong to a newer release, and is left alone.
_Avoid_: legacy label, stale label, old label

**Factory**:
The loop that starts **Workflow Execution**s from their triggers without a person starting them:
queuing detailed **Backlog item**s whose **Predecessor**s are done or, in a stacked run, have their
pull requests in the **Feature stack**, sweeping stalled items back to the queue, and dispatching. A
Workflow Execution does what its **Workflow Definition**'s **Step**s do and nothing more; the one
that implements a Backlog item takes it from queued to an open pull request, or to a pushed branch
when it is told to build only, and stops there because its own Steps do.
_Avoid_: pipeline, automation, bot

**Dispatcher**:
The part of the **Factory** that chooses which queued **Backlog item**s start, within the caps
it keeps on how many run at once, and starts a **Workflow Execution** for each.
_Avoid_: scheduler, runner, picker

**Factory App**:
The GitHub App the **Factory** acts as. Distinct from the review **App registration**, and never
the **Relay**.
_Avoid_: bot, factory token

**Rules package**:
`agtk-rules`, the TypeScript package that gives the answers of `agtk backlog verify`, `labels`, `list`
and `state` where `agtk` cannot run. The Go code decides what they are. A version of it is tied to no
`agtk` version: it holds the rules of the commit it was released from.
_Avoid_: SDK, client library, the port (as a name)

**Rules contract**:
The shared cases, each with a command, the answers GitHub gives it and the expected result, that the
Go code and the **Rules package** both answer.
_Avoid_: fixtures, golden files

**Question tool**:
The tool a session's caller names for everything the session would ask a person: a question, a
plan to approve, a **Mockup** to look at. Its answer is the maintainer's decision for the skill that
asked, and never stands in for queuing a **Backlog item** or for a permission.
_Avoid_: ask tool, prompt, approval tool

**Result tool**:
The tool a session's caller names for what the session ends with: its report, with links to the issues
it wrote, and the reason for a stop. Called once, by the skill the caller started.
_Avoid_: finish tool, output, callback

### Merge

**Merge gate**:
The decision whether a pull request may be merged without a person: every **Hard stop** holds, and
the **Risk level** does not exceed the repo's **Merge ceiling**. It prints each reason, writes
nothing, and is not an **Approval**: it grants nothing on GitHub and counts toward no required
review.
_Avoid_: auto-merge check, merge bot

**Hard stop**:
A condition of the **Merge gate** that fails the verdict whatever the **Risk level** — a failing
check, a pending lydite referral, no **Approval** on the head, an unresolved **Comment thread**, a
release the merge would trigger.
_Avoid_: blocker, precondition

**Risk level**:
`low`, `medium` or `high`: how dangerous a pull request's change is, the higher of its **Risk
floor** and its **Risk assessment**'s rating. A level that cannot be determined is `high`.
_Avoid_: score, risk severity, priority

**Risk floor**:
The lowest **Risk level** a deterministic rule over the change's facts allows — a sensitive path
touched, a change to the **Merge manifest**, a **Finding** at or above the **Severity** floor. A
**Risk assessment** may raise the level above its floor and never lowers it.
_Avoid_: minimum risk, baseline

**Risk assessment**:
A model's reading of a pull request at one head commit, posted on it by the App as a comment that
carries a rating and its reasons. Missing, malformed, or made for another head, it reads as `high`.
_Avoid_: risk review, risk score

**Finishing step**:
The **Factory**'s process that takes an open pull request to its merge, apart from the session
that wrote the change: a fresh whole-change **Review** of the head, resolution of the App's
**Comment thread**s, **Approval**, a **Risk assessment**, the **Merge gate**, then the merge. It runs
as script **Step**s and holds the Relay dispatch credential that the implementing session does not.
When the **Risk level** exceeds the **Merge ceiling** it stops and the item is left for a person.
_Avoid_: merger, closer, post-processing

**Merge ceiling**:
The highest **Risk level** at which the **Factory** may merge a pull request without a person,
set per repo in its **Merge manifest**.
_Avoid_: risk threshold, risk tolerance

**Merge manifest**:
A repo's merge policy, `.agentic-toolkit/merge/manifest.yaml`: its **Merge ceiling**, **Risk
floor** rules, the paths whose change triggers a release, the hold label, the review App's slug
and the **Risk assessment**'s runner and prompt. Read from the pull request's base ref and never
its head, and absent in a repo that has not opted in to merging without a person.
_Avoid_: merge config, merge policy file

### Workflows

**Workflow Definition**:
The declarative description of an automated procedure, authored as YAML in hatua's Workflow
Definition format (hatua's own glossary uses the same term): its triggers, its **Step**s, how
one Step's outputs map to the next Step's inputs, and where it forks, repeats or recovers.
Distinct from a GitHub Actions workflow, which this repository names in full.
_Avoid_: workflow, pipeline, playbook, recipe

**Workflow Execution**:
One run of a **Workflow Definition** at one resolved commit: the trigger that started it, its
inputs, how each **Step** ended, and its outcome. Read, never edited.
_Avoid_: workflow run, job, build, pipeline run

**Step**:
One node of a **Workflow Definition**. An agentic Step runs a model session, a script Step runs
a command, and a control-flow Step — fork, repeat, for_each, try, set_var — is evaluated without
a model. Distinct from a **Task**, which is a unit of a **Backlog item**'s plan.
_Avoid_: task, stage, action, job

**Webhook registration**:
What makes one **Workflow Definition** triggerable from outside. It names a repository and the
Workflow Definition, holds the hard-to-guess URL and the signing secret issued for it, fixes the
ceiling on the token permissions a **Workflow Execution** it starts is given, and says which
inputs may be substituted unwrapped into a prompt.
_Avoid_: webhook, hook, endpoint

### Usage
**Project**:
The grouping a **Usage row** is costed under in the dashboard. Taken from `AGTK_PROJECT` when it
is set to something other than whitespace, otherwise the origin remote's `owner/name`, otherwise
the base name of the session's working directory — so it defaults to the repo and is not the
repo: several repos can share one **Project**, and one repo can be split across several. A remote
the strict `owner/repo` parser refuses (a GitLab subgroup, a nested GitHub Enterprise
organisation, a local path, Claude Code's cloud proxy address) leaves the repo null and names the
**Project** after the directory. A drill-down by repo and a drill-down by **Project** are
different groupings over the same rows.
_Avoid_: repo (as a synonym), workspace, product

**Usage row**:
The stored record of one model request's token use: input, output, cache-creation and cache-read
counts, the model that produced them, and the **Project**, repo, **Claude account**, **Monitoring
environment**, **Session id**, parent **Session id**, skill and agent it belongs to. The
**Project**, repo, **Claude account**, parent **Session id**, skill and agent fields are each null
when they cannot be determined, never an empty string. Identified by the request's `request_id`:
**Ingest** keeps the first copy it receives, and a re-sent row changes nothing. Holds counts and never a
dollar amount; cost is computed from it at query time against the **Price table**.
_Avoid_: event, record, entry, cost row

**Session id**:
The identity of one session of anything that runs `agtk` or a **Harness**, held in `AGTK_SESSION_ID`
for the processes that session starts. `agtk session init <source> [id]` sets it: for a Claude Code
session it takes the id from the session itself and writes it where the **Harness** reads
environment additions, for a GitHub Actions job it is the run's id, and for a shell it is the id given
or a new one. It exists only in the session's own environment, never in a file of the repository,
because several sessions can share one clone. A **Harness** session started where a **Session id** is
already set, by `agtk`, by a job or by hand, has an id of its own and records the inherited one as its
parent. A session that follows another in the same process, as after `/clear`, is not its child.
_Avoid_: run id, correlation id, trace id

**Monitoring environment**:
Where a session ran: `LOCAL`, `GHA`, `CLAUDE_CLOUD` or `AGENTIC_FACTORY`, from
`AGTK_MONITORING_ENVIRONMENT`, or recognised from the platform when that is unset. A dimension of a
**Usage row**, so a cloud session and a local one on the same repo can be compared.
_Avoid_: host, platform, runtime

**Active skill**:
The skill a session's **Usage row**s are tagged with at a moment: it begins when the skill is
activated, by the Skill tool or a slash command, and ends at the session's next user prompt. A
**Wake-up** is not a user prompt, so the skill that started the finished work is active again after
one. The **Collector** reads it from the session's own telemetry. A skill that finishes earlier in the
same prompt is still the **Active skill** until the prompt ends. A skill a subagent activates is active
for that subagent and for the subagents and background work it starts.
_Avoid_: current skill, span

**Wake-up**:
The prompt a **Harness** writes into a session by itself when work the session left in the background
finishes. It has a prompt id like one a person types, and belongs to the prompt that started the
background work: its **Usage row**s count to that prompt's **Skill run**. A notification delivered into
a prompt that is already running is not a **Wake-up**: the prompt keeps its own work.
_Avoid_: task notification, automatic prompt, resume

**Skill run**:
One execution of a skill, costed as everything it causes: its own turns, its subagents, and the
sessions `agtk` starts while it is the **Active skill** of the session that started them.
_Avoid_: invocation, call, skill usage

**Root skill run**:
The **Skill run** at the top of a chain of nested ones: the one whose session has no parent
**Session id** with an **Active skill**. Every **Usage row** that is not **Unattributed** resolves
to exactly one, and a dashboard's per-skill total is the sum of its roots, so a nested row is never
counted twice. Per-skill totals plus the **Unattributed** share account for every row. The nested
runs under a root are its children and are shown beneath it, not added to it again.
_Avoid_: top-level skill, parent skill, outer run

**Session registration**:
The notice `agtk` gives the **Collector daemon** of a session, naming its **Session id**, its parent's
if it has one and the **Monitoring environment**. `agtk session init` gives it for the session it runs in,
which is how a repo opts in to monitoring. For a session `agtk` starts, it is given only by an `agtk` that
itself runs in a session with a **Session id**, so a repo that never opted in is not measured. When it
asks the **Collector** to wait for the parent, the new session's rows are stamped with the parent's
**Active skill** at that moment, or when `agtk` itself started for a session it starts. Without a registration, a session's rows are not collected.
_Avoid_: link record, parent pointer, handshake

**Unattributed**:
The explicit bucket for a **Usage row** that does not resolve to any **Root skill run**: work
done with no skill, a started session whose parent's **Active skill** the **Collector** did not know, a
parent session with no rows, or a parent chain that is cyclic or too deep. Its rows keep their cost,
the reason they landed there and their session; they are never dropped and never spread across skills.
Its share is reported on every skill view, because a rising share means attribution is failing somewhere.
_Avoid_: other, misc, unknown (for a row; an unknown **Claude account** is a different thing)

**Collector**:
The deterministic part of `agtk` that receives a **Harness**'s OpenTelemetry events on the loopback
address, forwards only the fields of a **Usage row** to **Ingest**, and keeps in memory the ids, times
and skill names that say which prompt and skill a row belongs to. Makes no model
call and holds no model credential, no database credential and no credential to any repository, only
the **Ingest token**.
_Avoid_: agent, scraper, exporter, uploader

**Harness**:
The coding tool whose sessions the **Collector** measures: currently Claude Code. It decides which
events it emits and which fields they carry.
_Avoid_: client, runtime, provider

**Ingest**:
The act of posting a batch of **Usage row**s to the Worker, and the Worker's one route that
accepts them. Authenticated by an **Ingest token** that can write rows and read nothing; the
Worker stamps the row's owner and key id rather than trusting the body. The dashboard's query
routes are a different surface with a different credential.
_Avoid_: upload, sync (`agtk sync` is another thing), import, push

**Outbox**:
The **Collector**'s per-machine store of **Usage row**s received but not yet accepted by **Ingest**.
Its bound is configurable, and `0` means nothing is held: the **Collector** forwards before it
answers the **Harness**, except for the rows of a started session still waiting for its parent's
**Active skill**, which it holds in memory. A batch that fails stays in it, a full **Outbox** drops its oldest rows
and counts them, and it does not outlive a reclaimed cloud container.
_Avoid_: queue, backlog, retry buffer

**Claude account**:
The Claude identity (an `account_uuid`, its `organization_uuid` and a `user_email`) carried by each
event the **Harness** emits. A dimension of a **Usage row**, not an identity the Worker verifies: it
grants nothing, one person can have several, and a drill-down by it groups within one person's
rows. A missing value is stored as null and shown as unknown.
_Avoid_: user, owner (the owner is the GitHub login the **Ingest token** maps to), login, seat

**Flush**:
One send of the **Outbox** to **Ingest**: each batch is dropped only once **Ingest** has accepted
it. The **Collector daemon** runs it on an interval, or per event when the **Outbox** bound is `0`.
_Avoid_: sync, upload, push

**Ingest token**:
The write-only credential the **Collector** presents to **Ingest**. The Worker mints it for a GitHub
login, for one machine or environment, and it names the endpoint it is sent to, so it can reach only
the Worker that minted it. It carries a key id the Worker can revoke, and the Worker reports its state
(active, expiring, revoked) on every answer. It is kept in the environment or in one owner-only file
in the usage state directory, and never in the user configuration.
_Avoid_: key (as the name of the credential), api key, access token, password

**Collector daemon**:
The one long-lived `agtk` process per machine or container that runs the **Collector**, started by
`agtk monitor start`. The session-start hook calls that command, which returns once the daemon is
listening and does nothing when one already runs, so any number of sessions share it. It listens on
a fixed, configurable loopback port, because the **Harness**'s exporter does not retry.
_Avoid_: agent, watcher, service (the service is only how a machine starts it)

**Ingest contract**:
The versioned JSON Schema, with example batches, that fixes the shape of a batch the **Collector**
sends and of the answer **Ingest** returns. The **Collector** and the Worker each test against the
same files, so neither side's tests describe a contract the other never saw.
_Avoid_: API spec, payload format, protocol

**Price table**:
The mapping from a model to a rate per token kind, with effective dates. A query multiplies a
**Usage row**'s counts by the rate in force for its model and timestamp, so correcting a price
changes every total, past and future, without rewriting a row. A model with no entry is reported
as unpriced with its token counts, never costed at zero.
_Avoid_: pricing, rate card, cost table

## Flagged ambiguities
**"Severity"** — the term is a **Finding**'s RED, AMBER or GREEN. The whole-repository review of the
`repo-code-review` skill files issues instead, and rates each critical, high, medium or low: say
**issue severity** for that one. RED reads as critical or high, AMBER as medium, GREEN as low.

**"Verdict"** — the term is the memory store's still-true, now-false or unchecked. What a verifier
of the `repo-code-review` skill answers about a reported finding (confirmed, refuted or uncertain)
is a **finding verdict**.

**"Marker"** — the bare noun is a **Signal** synonym to avoid; the HTML comment that carries a
**Fingerprint** is a **Fingerprint marker**, always both words.

**"Root run" vs "Root skill run"** — ADR 0026 says "root run" in its prose and its Consequences
list; the term is **Root skill run**, so that it cannot be read as the root of anything but a
**Skill run** chain. The ADR's "root" and "root run" mean this.

**"Exclusion" vs "Suppression"** — both withhold, and they withhold different things at
different ends of a run. An **Exclusion** is about a *file*, decided before any reviewer runs:
the file is never shown, so no **Finding** about it exists. A **Suppression** is about a
*finding* that was made, withheld from a **Review** because a **Comment thread** already
carries its **Fingerprint**. An excluded file produces nothing to suppress, and a suppressed
finding came from a file that was reviewed.

**"False positive" vs "Suppression"** — both withhold something, and they are opposite acts.
**Suppression** is `agtk`'s and mechanical: a **Finding** is not posted again because a thread
already carries it. A **False positive** is a person's and is about the claim itself: the
finding is posted, stays posted, and is declared not to be a defect. Suppression never affects
**Approval**; a false positive is the only thing that clears a defect without a code change.

**"Candidate"** — a staged memory finding awaiting a **Curator**, and also a **Finding** that
has not yet passed a **Validator**. The memory sense owns the bare noun; in review, say
"candidate finding" and never "candidate" alone.

**"Panel"** — reads as a per-stack group of reviewers *within* one run, so that a polyglot
change would have several. A **Panel** is the entire roster for a run, and exactly one runs:
the one a **Context** defaults to, possibly raised by an **Escalation**. The per-stack sense
has no name because per-stack partitioning is not built.

**"Review"** — the activity and the artifact. **Review** is the artifact posted to the PR; say
"review run" for the activity, and **Approval** is never part of either. A **Comment thread**
is never a "review thread" for the same reason, even though that is GitHub's own field name —
the wire type in `source/toolkit/internal/githubapp` keeps GitHub's spelling because it is what GitHub
answers with, and nothing else does.

**"Gate"** — **Approval** and **Predecessor** list it as a word to avoid, and the **Merge gate**
keeps it. The two senses differ in what they do: an approval is a control no model may reach, and
a **Predecessor** is a fact about ordering, while the **Merge gate** is a decision the **Factory**
takes from facts and a graded **Risk assessment**, granting nothing on GitHub. Resolution: say
**Merge gate** in full, and never "gate" for an approval or a predecessor.

**"Judge" vs "Curator"** — both are single model runs holding final authority over what
survives, and neither performs the act its judgment authorises. Deliberately parallel; they
share no code and no store.

**"Verify"** — was used both for the CI structural check and for a curator confirming a claim
is true. Resolution: the command is `agtk memory lint`; `verified` is reserved for
**Confidence**.

**"Stale" vs "suspect"** — two independent axes that an earlier draft collapsed into one
field. Resolution: **Stale** is mechanical and derived from blob hashes; **Confidence**
(`suspect`) is a curator's judgment. `agtk memory audit` reports the first and never writes
the second.

**"Root"** — three unrelated meanings, always qualify which: `root:` in a **Stack** is the
convention root for bare-name **Definition** lookups; `root:` in an **Entry manifest** is the
convention root for locally-scanned **Definition**s (default `.agentic-toolkit/definitions`); `memory.root` is the
**Memory store** location.

**"Agent"** — a **Definition** **Category**, and also the thing that runs one. `memory.agent`
is neither: it names which coding-agent CLI `agtk` drives when it **Curate**s. Say "provider"
for that, and qualify the other two.

**"Absence" vs "quantified"** — the rule for when an **Anchor** takes a glob was written as
"when the claim is about the absence of something", which nobody applies to a sentence like
"every command except `lock` uses the frozen provider". Resolution: the trigger is
**quantification** over a file set — *every*, *only*, *no* — because a member that does not
exist yet is what falsifies such a claim. See `docs/adr/0005-glob-anchors-mark-quantified-claims.md`.

**"Hit rate"** — reads as a property of the **Memory store**, and once **Hit shard**s are
committed it is: distinct **Note**s hit over **Note**s, computed across the committed record and
the reads not yet folded, so a fresh clone reports what the branch carries. Resolution: until a
shard or compacted file exists, every **Hit** is one checkout's alone and the rate is a fact about
that working copy, so any claim that the store is or is not repaying its cost has to say which
record it rests on. Reads that were never folded, or were lost with a container, are absent from it.
It carries a second scope that reads the same way: *n* **Hit**s can warm at most *n*
**Note**s, so a rate below one read per note is bounded by how much reading has happened rather
than by how good the notes are, and **Cold** is empty of information over the same range. Both
scopes have to hold before a rate is evidence for pruning.

**"Task"** — a unit of work inside a **Backlog item**, and also the name of the Claude Code tool
that spawns a subagent. The glossary sense owns the bare noun; call the mechanism "the Agent
tool", never "a Task", so that "one task at a time" stays a statement about work and not about
calls.

**"Review" in the feature flow** — one change is reviewed twice, and neither pass is a new
sense of the word. The local loop before a pull request exists and the pass posted to it
afterwards are both review runs; **Review** is still only the artifact posted, and only the
second produces one. They differ in **Panel** and therefore in which model family reads the
change, which is the point of running both.

**"workflow"** — a **Workflow Definition** is never called "a workflow", nor a **Workflow
Execution** "a workflow run". A GitHub Actions workflow is named in full at its first mention in
a paragraph or comment, and a GitHub Actions workflow run likewise; later mentions in the same
passage may shorten it. The bare word stays plain English — "the bare-repo workflow", "the CI
workflow", "workflow-agnostic skills" — where neither sense can be meant.

**"step"** — a **Step** is a node of a **Workflow Definition**; a **Task** is a unit of a
**Backlog item**'s plan. A Workflow Definition that implements a Backlog item has Steps that land
its Tasks, so the two meet in one sentence and are never interchangeable. A GitHub Actions job's
steps and a procedure's numbered steps stay plain English, where a reader cannot take them for
either term.

## Example dialogue
> **Dev:** `graph.go` changed, so the note about SHA pinning is suspect now, right?
> **Domain expert:** It's *stale*, not suspect. Stale just means the anchored blob moved —
> `agtk memory audit` computed that from the working tree. Suspect is a curator saying "I kept
> this but I couldn't confirm it."
> **Dev:** So a verified note can be stale?
> **Domain expert:** Constantly. Verified is about who checked the claim; stale is about
> whether the file has moved since. The explorer re-checks the pointers on a stale note as
> part of the task it was already doing — that's the whole point of anchors being cheap.
