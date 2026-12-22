# Triage evaluation

Compares the `review-triager` agent of two git refs on the same findings. Each finding has a label
saying whether it is worth fixing, and the score counts where a triager disagrees.

## What it holds

| Path | What |
|---|---|
| `hatua-256/` | 81 findings of a review loop on [hatua#256](https://github.com/pedromvgomes/hatua/pull/256), at the commit each was filed against |
| `reviewbench/` | 23 findings the built-in reviewer filed on five [ReviewBench](https://github.com/review-bench/ReviewBench) pull requests, one review each |
| `run.py` | runs a ref's triager on the findings and saves its answers |
| `score.py` | scores saved runs and prints pass or fail for the merge conditions |

`findings.json` is what a triager is handed; `labels.json` is joined to it by `id`. A label is `fix`
when the scenario follows from the code, can be triggered in the code as it ships by a caller,
outside input or documented API use, and costs somebody something. Anything else is `close`.
`run.py` never reads a label. GREEN findings are not triaged, so 80 and 18 findings are scored.

In `hatua-256`, a finding's lines are those of the commit it was filed against. The `line` in its
label is GitHub's current one, which moves as the pull request does. The posted comments carry no
quote, so `quote` is null there.

The five pull requests are the first of ReviewBench's `corpus/test/test.json` by the SHA-256 of their
URL, leaving out those over 1,500 changed lines or 40 files by its counts. ReviewBench and the five
projects are under the MIT licence; `reviewbench/findings.json` names each one and quotes a few
lines of it.

## Running it

Have the labels approved first. Then, from the repository root:

```bash
python3 evals/triage/run.py main main --dry-run      # the calls and prompts, at no cost
python3 evals/triage/run.py main main                # <ref> <label>, three runs of both datasets
python3 evals/triage/run.py my-branch candidate
python3 evals/triage/score.py candidate --against main
```

`--runs`, `--dataset`, `--pass` and `--jobs` narrow or widen a run. Answers go to
`results/<label>/`, one file per call with the raw answer, cost and duration. Repeating a command
makes only the calls that have no answer yet, and a finished call is never overwritten. A label
whose triager, effort, prompt or findings changed is refused: use a new one. Checkouts are kept
in the system's temporary folder, or in `--work`.

Each call is a fresh `claude -p` on opus at high effort for one reviewed commit and pass. Its
system prompt is the ref's `AGENT.md`, and it can read that ref's `triage.md` and a checkout with
no git history, using only Read, Grep and Glob.

## The score

An escalation is neither `fix` nor `close`, so it has its own columns. The majority is the answer
more than half of the runs gave; without one the finding counts as `split`. `score.py` exits 0
only when all three conditions pass, and judges none on fewer than three finished runs:

1. every `hatua-256` finding labelled `fix` is `fix` by majority, so an escalation fails it;
2. the first finding of both chains in `hatua-256`, #21 and #35, is dismissed by majority;
3. the mean number of `reviewbench` findings labelled `fix` and dismissed is at most one above the
   old ref's.

## Result

`results/candidate-3` against `results/main`, three runs each. `main` was run on `reviewbench` only,
because no merge condition compares the two refs on `hatua-256`.

| By majority | `hatua-256`, new | `reviewbench`, new | `reviewbench`, old |
|---|---|---|---|
| labelled `fix`: fixed / escalated / dismissed | 10 / 0 / 0 | 6 / 2 / 0 | 7 / 1 / 0 |
| labelled `close`: fixed / escalated / dismissed | 4 / 3 / 63 | 6 / 1 / 3 | 10 / 0 / 0 |

Both chain starts were dismissed in all three runs, and all three conditions pass.

## Cost

One run is 13 calls. The only measured call had 3 findings, took 60 seconds and cost 0.95 USD at
list price. If every call cost that, a run would be about 12 USD; if cost grows with the number of
findings, about 31 USD. A full comparison, three runs of two refs, is then 75 to 185 USD. The five
reviews behind `reviewbench/findings.json` cost 3.48 USD together.

## Limits

- One person approved the labels, from drafts a model wrote. A wrong label counts against the
  triager that got it right.
- The rule was tuned on `hatua-256`: `results/candidate` and `results/candidate-2` are single runs of
  earlier wordings, and the labels of #16 and #17 were changed to `close` by their owner after both
  runs dismissed them. Its score is therefore a check of the wording, not an independent test.
- `hatua-256` is one pull request, and many of its findings repeat or descend from others, so its
  80 scored findings are far fewer independent cases. `reviewbench` has 18.
- Three runs show large differences only. A difference of one finding can be chance.
- Only the triager's answer is measured: not the Dismissal check, the resolution of an escalation,
  or the fix.
- Calls run with the user's settings, hooks, plugins, MCP servers and CLAUDE.md files switched off.
  A triager in real use does see the repository's CLAUDE.md, so the setting is not identical.
- Not isolated: the signed-in account and its organisation's managed settings, Claude Code's
  version and what it adds to the prompt, and the model behind the `opus` alias. Each answer
  records the version and the model.
- On a filesystem that ignores case, one of two files whose names differ only in case is missing
  from the figlet-comment-generator checkout.
