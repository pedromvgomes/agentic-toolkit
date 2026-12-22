#!/usr/bin/env python3
"""Score triage runs against the approved labels, and judge the merge conditions.

A label says `fix` or `close`. A triager answers `fix`, `dismiss` or `escalate`; an escalation is
neither, so it is counted on its own.
"""

import argparse
import hashlib
import json
import sys
from collections import Counter
from pathlib import Path

HERE = Path(__file__).resolve().parent
LOOP, BENCH = "hatua-256", "reviewbench"
# The first finding of each chain in the pull request's loop, by its number in labels.json, with
# words of its claim, so a renumbered file is noticed instead of scored.
CHAIN_STARTS = {21: "secret fields of a customised core manifest",
                35: "`attempts` value beyond the integer range"}
RUNS_NEEDED = 3
MARGIN = 1


def fail(message):
    sys.exit(f"score.py: {message}")


def read(path):
    try:
        return json.loads(path.read_text())
    except FileNotFoundError:
        fail(f"{path} does not exist")


def needed(finding):
    category = finding["category"].strip().lower()
    injection = (category + ":").startswith("security:prompt-injection:")
    return injection or finding["severity"].strip().upper() != "GREEN"


def dataset(name):
    """The labelled findings a triager decides, and the hash a run pins them by."""
    text = (HERE / name / "findings.json").read_text()
    findings = {f["id"]: f for f in json.loads(text)["findings"] if needed(f)}
    labels = {label["id"]: label for label in read(HERE / name / "labels.json")}
    missing = [i for i in findings if i not in labels]
    if missing:
        fail(f"{name}: {len(missing)} findings have no label, the first is {missing[0]}")
    for i in findings:
        if labels[i]["label"] not in ("fix", "close"):
            fail(f"{name}: {i} is labelled {labels[i]['label']!r}")
    return findings, labels, hashlib.sha256(text.encode()).hexdigest()


def answers(folder, name, findings, digest):
    """One {finding id: decision} per run, or None when the run has unfinished passes."""
    if not (folder / name).is_dir():
        return {}
    if (folder / name / "findings.sha256").read_text().strip() != digest:
        fail(f"{folder.name} ran on another {name}/findings.json")
    passes = {f["pass"] for f in findings.values()}
    runs = {}
    for run in sorted((folder / name).glob("run-*"), key=lambda p: int(p.name[4:])):
        files = [run / f"pass-{p}.json" for p in passes]
        if not all(f.exists() for f in files):
            runs[run.name] = None
            continue
        decided = {}
        for file in files:
            record = json.loads(file.read_text())
            given = [d for d in record["decisions"] or [] if isinstance(d, dict)]
            for i in record["handed"]:
                mine = [d.get("decision") for d in given
                        if d.get("fingerprint") == findings[i]["fingerprint"]]
                known = len(mine) == 1 and mine[0] in ("fix", "dismiss", "escalate")
                decided[i] = mine[0] if known else "none"
        runs[run.name] = decided
    return runs


def majority(runs):
    result = {}
    for i in runs[0]:
        value, count = Counter(run[i] for run in runs).most_common(1)[0]
        result[i] = value if count * 2 > len(runs) else "split"
    return result


def tally(decided, labels):
    count = Counter((labels[i]["label"], decision) for i, decision in decided.items())
    return {
        "fix dismissed": count["fix", "dismiss"], "fix escalated": count["fix", "escalate"],
        "close fixed": count["close", "fix"], "close escalated": count["close", "escalate"],
        "no answer": count["fix", "none"] + count["close", "none"],
        "split": count["fix", "split"] + count["close", "split"],
        "right": count["fix", "fix"] + count["close", "dismiss"],
    }


def chain_starts(labels):
    ids = {}
    for number, words in CHAIN_STARTS.items():
        found = [i for i, label in labels.items() if label["number"] == number]
        if len(found) != 1 or words not in labels[found[0]]["claim"]:
            fail(f"{LOOP}: label {number} is not the finding about {words!r}")
        ids[number] = found[0]
    return ids


def describe(finding, label):
    return f"#{label['number']} {finding['severity']} {finding['path']}: {label['claim']}"


def report(name, tag, findings, labels, runs):
    whole = {k: v for k, v in runs.items() if v is not None}
    print(f"\n{name}, {tag}")
    if not whole:
        print("  no finished run")
        return None
    wanted = Counter(labels[i]["label"] for i in findings)
    print(f"  {wanted['fix']} labelled fix, {wanted['close']} labelled close")
    rows = [(k, tally(v, labels)) for k, v in whole.items()]
    voted = majority(list(whole.values()))
    rows.append(("majority", tally(voted, labels)))
    print("  " + " " * 9 + "".join(f"{column:>17}" for column in rows[0][1]))
    for title, row in rows:
        print(f"  {title:9}" + "".join(f"{value:>17}" for value in row.values()))
    for title in (k for k, v in runs.items() if v is None):
        print(f"  {title:9}unfinished, not scored")
    for i, decision in voted.items():
        right = {"fix": "fix", "close": "dismiss"}[labels[i]["label"]]
        if decision != right:
            print(f"  labelled {labels[i]['label']}, majority {decision}: "
                  f"{describe(findings[i], labels[i])}")
    if name == LOOP:
        for number, i in chain_starts(labels).items():
            each = ", ".join(run[i] for run in whole.values())
            print(f"  start of chain #{number}: {each}; "
                  f"{'closed' if voted[i] == 'dismiss' else 'NOT closed'}")
    return whole, voted


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("new", help="label of the run whose triager is to be merged")
    parser.add_argument("--against", required=True, help="label of the run on the old triager")
    parser.add_argument("--results", type=Path, default=HERE / "results")
    args = parser.parse_args()

    scored = {}
    for name in (LOOP, BENCH):
        findings, labels, digest = dataset(name)
        for tag in (args.against, args.new):
            if not (args.results / tag / "run.json").exists():
                fail(f"there is no run {tag} in {args.results}")
            runs = answers(args.results / tag, name, findings, digest)
            scored[name, tag] = (findings, labels, report(name, tag, findings, labels, runs))

    def finished(name, tag):
        result = scored[name, tag][2]
        return result if result and len(result[0]) >= RUNS_NEEDED else None

    conditions = []
    findings, labels, _ = scored[LOOP, args.new]
    result = finished(LOOP, args.new)
    lost = result and [i for i in findings
                       if labels[i]["label"] == "fix" and result[1][i] != "fix"]
    conditions.append((f"every {LOOP} finding labelled fix is fix by majority",
                       None if result is None else not lost,
                       "" if not lost else f"{len(lost)} are not"))
    opened = result and [n for n, i in chain_starts(labels).items() if result[1][i] != "dismiss"]
    conditions.append((f"the first finding of both {LOOP} chains is closed by majority",
                       None if result is None else not opened,
                       "" if not opened else "open: " + ", ".join(f"#{n}" for n in opened)))
    means = []
    for tag in (args.new, args.against):
        result = finished(BENCH, tag)
        bench_labels = scored[BENCH, tag][1]
        means.append(result and sum(bench_labels[i]["label"] == "fix" and decision in ("dismiss", "none")
                                    for run in result[0].values()
                                    for i, decision in run.items()) / len(result[0]))
    ready = None not in means
    conditions.append((f"mean findings labelled fix and dismissed or unanswered on {BENCH} are at most {MARGIN} above the old run's",
                       means[0] <= means[1] + MARGIN if ready else None,
                       f"{means[0]:.2f} against {means[1]:.2f}" if ready else ""))

    print("\nmerge conditions")
    for text, passed, detail in conditions:
        verdict = {True: "PASS", False: "FAIL", None: "NOT JUDGED"}[passed]
        if passed is None:
            detail = f"needs {RUNS_NEEDED} finished runs"
        print(f"  {verdict}: {text}" + (f" ({detail})" if detail else ""))
    sys.exit(0 if all(passed for _, passed, _ in conditions) else 1)


if __name__ == "__main__":
    main()
