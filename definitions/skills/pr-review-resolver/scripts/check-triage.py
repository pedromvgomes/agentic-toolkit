#!/usr/bin/env python3
"""Checks a triage step against git, and keeps the review ledger.

The triager's report is prose from a model, so nothing in it is taken on its
word: every fix must be a commit in the step's range, every commit in that
range must be a reported fix, every dismissal must cite lines that exist at
HEAD, and a prompt-injection finding is never dismissed: it is left for a
person. This script is the only writer of the ledger, so the ledger never
holds a step that failed those checks. A fix whose commit touches neither the
finding's file nor a file the entry's fix_files names is recorded with a
warning, because a finding can be closed by a change elsewhere.

A finding that is not fixed here may be deferred when an open issue records
it, named with its repository (owner/repo#N or its URL, never a bare #N), with
the issue confirmed through gh to be open and to carry agtk:deferred and the
label of the finding's severity: an AMBER or GREEN finding whatever its
origin, a RED one only when its origin is preexisting. A finding with no origin
is introduced, so an introduced RED is never deferred. The Dismissal check
judges a deferral as it judges a dismissal.

The first pass's review document names the origin base every finding's origin
was judged against (origin_base). The ledger keeps it, and status prints it, so
a later pass that reviews only fix commits judges origin against the same base.

A report whose fields do not agree with each other (a decision the outcome
cannot follow, a missing decision) is refused and nothing is recorded: the
step stays open and the report is corrected and recorded again. A step that
contradicts git or the contract marks the ledger unreliable.

Contract: references/triage.md, beside this script's skill. Standard library
only. Exit status: 0 the step holds (or the command succeeded), 1 the step is
unreliable or the command refused, 2 a usage error.

    check-triage.py path    --phase local|pr
    check-triage.py begin   --phase local|pr [--step pass|check] [--max N] [--resume]
    check-triage.py record  --phase local|pr --findings REVIEW.json --report REPORT.json
    check-triage.py record  --phase local|pr --verdicts VERDICTS.json --report REPORT.json
    check-triage.py status  --phase local|pr
"""

import argparse
import datetime
import json
import os
import re
import subprocess
import sys

VERSION = 1
CAP = 5
DECISIONS = ("fix", "dismiss", "escalate", "defer")
ESCALATIONS = ("local-fix", "reproduced", "no-repro", "person")
OUTCOMES = ("fixed", "dismissed", "unfixed", "left", "deferred")
# A deferred finding is real and is not fixed in this change: an open issue
# records it. A finding of these severities is deferred only when its origin is
# preexisting: a RED the change introduced is always fixed in it.
DEFERRABLE_ONLY_IF_PREEXISTING = ("RED",)
# Whether a finding's defect was already reachable at the change's base. A
# finding that carries no origin is introduced: uncertainty never lets a
# regression the change made be deferred.
ORIGINS = ("introduced", "preexisting")
# Every issue a finding is deferred to carries DEFERRED_LABEL and the label of
# the finding's severity, so the open deferrals of a repository and how much
# each matters are read off its labels.
SEVERITIES = ("RED", "AMBER", "GREEN")
DEFERRED_LABEL = "agtk:deferred"
SEVERITY_LABEL = "agtk:severity-%s"
ISSUE = re.compile(r"^(?:(?P<repo>[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+))?#(?P<number>[0-9]+)$"
                   r"|^https://github\.com/(?P<urlrepo>[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)/issues/(?P<urlnumber>[0-9]+)$")
# A finding filed under this category, or under a sub-category of it such as
# security:prompt-injection:suppression, says the change carries text written
# to steer a reviewer. Only a person decides what to do about it: the Fixer
# that dismisses or fixes one has acted on the very text the finding is about.
PROMPT_INJECTION = "security:prompt-injection"
# What a failure scenario damages if it happens. An improbable dismissal is
# judged by this, never by the finding's category: only harm none may be
# dismissed as improbable, whatever the finding is filed under.
HARMS = ("none", "security", "data", "silent")
# The outcomes the Dismissal check judges: a deferral is a decision that a
# finding is not fixed here, and is as open to being wrong as a dismissal.
CHECKED = ("dismissed", "deferred")
# An owner/repo as gh names a repository, and the answer of the one lookup of
# the checkout's own repository a run makes.
REPO = re.compile(r"^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$")
CURRENT = {}
CITATION = re.compile(r"^(?P<path>[^:]+):(?P<start>[0-9]+)(?:-(?P<end>[0-9]+))?$")


def category_of(finding):
    """A finding's category with surrounding whitespace stripped and lower-cased,
    or None when it has none. The category is a model's text: a refusal keyed
    on its exact spelling lets Security or a trailing space walk past it."""
    category = finding.get("category")
    if not isinstance(category, str):
        return None
    return category.strip().lower()


def is_injected(finding):
    """Whether a finding is a prompt-injection finding, matched as the review
    pipeline matches it, case and surrounding whitespace set aside: the
    category itself, or the category followed by a colon and a qualifier. A
    prefix alone is not enough, so a category such as security:prompt-injectionX
    is not one."""
    category = category_of(finding)
    if category is None:
        return False
    return category == PROMPT_INJECTION or category.startswith(PROMPT_INJECTION + ":")


def severity_of(finding):
    """A finding's severity with surrounding whitespace stripped and upper-cased,
    or None when it has none. The severity is a model's text: a filter keyed on
    its exact spelling lets Red or a trailing space drop a defect unseen."""
    severity = finding.get("severity")
    if not isinstance(severity, str):
        return None
    return severity.strip().upper()


def origin_of(finding):
    """A finding's origin with surrounding whitespace stripped and lower-cased,
    introduced when it has none. A value that is then neither origin is
    returned as it is, for the record to refuse."""
    origin = finding.get("origin")
    if not isinstance(origin, str):
        return "introduced"
    return origin.strip().lower()


def needs_decision(finding):
    """Whether a pass must decide a finding. RED and AMBER do; GREEN is a remark
    and does not. A severity that is none of the three counts as AMBER, so a
    spelling nobody anticipated never turns a defect into a remark. A
    prompt-injection finding needs a decision whatever its severity: GREEN on
    one is no reason to leave it out of what only a person may settle."""
    if is_injected(finding):
        return True
    return severity_of(finding) != "GREEN"


class Refused(Exception):
    """The command cannot go on; the message says why."""


# Errors that are a mistake in how a report was written, not a contradiction of
# git or of the contract. A step whose errors are all of this kind is refused
# and nothing is recorded, so the report can be corrected and recorded again.
FORM_ERRORS = set()

# What a recorded step noticed without refusing it.
WARNINGS = []


def form(errors, message):
    errors.append(message)
    FORM_ERRORS.add(message)


def git(*args, check=True):
    proc = subprocess.run(["git"] + list(args), capture_output=True, text=True)
    if check and proc.returncode != 0:
        raise Refused("git %s: %s" % (" ".join(args), proc.stderr.strip()))
    return proc.stdout.strip()


def now():
    return datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def ledger_path(phase):
    branch = git("symbolic-ref", "--quiet", "--short", "HEAD", check=False)
    if not branch:
        raise Refused("HEAD is detached: the ledger is keyed by branch")
    common = git("rev-parse", "--path-format=absolute", "--git-common-dir")
    return os.path.join(common, "agtk-review-ledger", branch, phase + ".json"), branch


def head():
    return git("rev-parse", "HEAD")


def worktree():
    """Returns (changed, untracked): tracked changes, and untracked files."""
    out = git("status", "--porcelain", "--untracked-files=all")
    changed, untracked = [], []
    for line in out.splitlines():
        (untracked if line.startswith("??") else changed).append(line)
    return changed, sorted(line[3:] for line in untracked)


def is_ancestor(a, b):
    return subprocess.run(["git", "merge-base", "--is-ancestor", a, b],
                          capture_output=True).returncode == 0


def require(container, key, kinds, where, optional=False):
    """Returns container[key] when it holds one of kinds, and raises ValueError
    naming where it is missing or ill-typed. A bool is never an int here."""
    if key not in container:
        if optional:
            return None
        raise ValueError("%s has no %r" % (where, key))
    value = container[key]
    if isinstance(value, bool) and bool not in kinds or not isinstance(value, kinds):
        raise ValueError("%s %r is %s" % (where, key, type(value).__name__))
    return value


def require_strings(container, key, where):
    items = require(container, key, (list,), where)
    if not all(isinstance(item, str) for item in items):
        raise ValueError("%s %r holds something that is not a string" % (where, key))
    return items


def check_shape(ledger):
    """Raises ValueError unless ledger has every key, of the type, that the
    commands read. A ledger that parses as JSON with the right version and the
    wrong shape is as unreadable as one that does not parse: reading it would
    stop the command partway with a traceback instead of setting it aside."""
    if not isinstance(ledger, dict):
        raise ValueError("the ledger is a %s, not an object" % type(ledger).__name__)
    if ledger.get("version") != VERSION:
        raise ValueError("version %r" % ledger.get("version"))
    require(ledger, "phase", (str,), "the ledger")
    require(ledger, "branch", (str,), "the ledger")
    require(ledger, "max", (int,), "the ledger")
    require(ledger, "unreliable", (str, type(None)), "the ledger")
    require(ledger, "origin_base", (str, type(None)), "the ledger", optional=True)
    opened = require(ledger, "open", (dict, type(None)), "the ledger")
    if opened is not None:
        if require(opened, "step", (str,), "the open step") not in ("pass", "check"):
            raise ValueError("the open step is a %r" % opened["step"])
        require(opened, "pass", (int,), "the open step")
        require(opened, "head", (str,), "the open step")
        require(opened, "review_base", (str, type(None)), "the open step", optional=True)
        if "untracked" in opened:
            require_strings(opened, "untracked", "the open step")
    for n, step in enumerate(require(ledger, "steps", (list,), "the ledger")):
        where = "step %d" % n
        if not isinstance(step, dict):
            raise ValueError("%s is a %s, not an object" % (where, type(step).__name__))
        if require(step, "step", (str,), where) not in ("pass", "check"):
            raise ValueError("%s is a %r" % (where, step["step"]))
        require(step, "pass", (int,), where)
        require(step, "head_before", (str,), where)
        require(step, "head_after", (str,), where)
        require_strings(step, "commits", where)
        require_strings(step, "unfixed", where)
    for n, entry in enumerate(require(ledger, "entries", (list,), "the ledger")):
        where = "entry %d" % n
        if not isinstance(entry, dict):
            raise ValueError("%s is a %s, not an object" % (where, type(entry).__name__))
        require(entry, "fingerprint", (str,), where)
        require(entry, "outcome", (str,), where)
        require(entry, "dismissal_check", (str, type(None)), where)
        require(entry, "path", (str, type(None)), where, optional=True)


def load(path):
    """Returns (ledger, lost). lost is a reason the stored ledger was set aside."""
    if not os.path.exists(path):
        return None, None
    try:
        with open(path) as fh:
            ledger = json.load(fh)
        check_shape(ledger)
    except (OSError, ValueError) as err:
        return None, "unreadable: %s" % err
    last = ledger["steps"][-1]["head_after"] if ledger.get("steps") else None
    if last and not is_ancestor(last, head()):
        return None, "its last recorded head %s is not in this branch's history" % last[:12]
    return ledger, None


def save(path, ledger):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    tmp = path + ".tmp"
    with open(tmp, "w") as fh:
        json.dump(ledger, fh, indent=2, sort_keys=True)
        fh.write("\n")
    os.replace(tmp, path)


def set_aside(path):
    if os.path.exists(path):
        os.replace(path, "%s.lost-%s" % (path, now().replace(":", "")))


def read_doc(path):
    """Returns what path holds. A file that cannot be read or parsed is
    refused."""
    try:
        with open(path) as fh:
            return json.load(fh)
    except (OSError, ValueError) as err:
        raise Refused("%s: %s" % (path, err))


def read_json(path, key):
    """Returns what path holds under key, of whatever type. A file that cannot
    be read or parsed is refused; what it holds is judged by shaped()."""
    doc = read_doc(path)
    return doc.get(key) if isinstance(doc, dict) else None


NONE = type(None)
# The fields a record reads from each document's items, and the types each may
# hold. fingerprint is required; every other field may be absent.
FINDING_FIELDS = {"fingerprint": (str,), "severity": (str, NONE), "category": (str, NONE),
                  "path": (str, NONE), "start_line": (int, NONE), "origin": (str, NONE)}
DECISION_FIELDS = {"fingerprint": (str,), "decision": (str, NONE), "outcome": (str, NONE),
                   "escalation": (str, NONE), "evidence": (list, NONE), "reason": (str, NONE),
                   "improbable": (bool, NONE), "improbable_because": (str, NONE),
                   "harm": (str, NONE), "commit": (str, NONE), "test": (str, NONE),
                   "fix_files": (list, NONE), "issue": (str, NONE)}
VERDICT_FIELDS = {"fingerprint": (str,), "verdict": (str, NONE), "reason": (str, NONE)}
CHECK_FIX_FIELDS = {"fingerprint": (str,), "outcome": (str, NONE), "commit": (str, NONE),
                    "test": (str, NONE), "fix_files": (list, NONE)}


def shaped(items, name, fields, errors):
    """Appends to errors every way items is not a list of objects whose
    fields hold the types fields names, and returns whether it is. A document
    of the wrong shape is a violation of the step, not a crash: the record
    marks the step unreliable as for any other violation."""
    if not isinstance(items, list):
        errors.append("the %s are a %s, not a list" % (name, type(items).__name__))
        return False
    ok = True
    for n, item in enumerate(items):
        where = "%s %d" % (name, n)
        if not isinstance(item, dict):
            errors.append("%s is a %s, not an object" % (where, type(item).__name__))
            ok = False
            continue
        for key, kinds in fields.items():
            try:
                value = require(item, key, kinds, where, optional=key != "fingerprint")
                if key == "evidence" and value is not None:
                    require_strings(item, key, where)
            except ValueError as err:
                errors.append(str(err))
                ok = False
    return ok


def commits_between(before, after):
    out = git("rev-list", "--reverse", "%s..%s" % (before, after))
    return out.split() if out else []


def touched(commit):
    out = git("diff-tree", "--no-commit-id", "--name-only", "-r", "--root", commit)
    return set(out.splitlines())


def resolve_commit(ref):
    return git("rev-parse", "--verify", "--quiet", "%s^{commit}" % ref, check=False)


def lines_at_head(path):
    proc = subprocess.run(["git", "show", "HEAD:" + path], capture_output=True)
    if proc.returncode != 0:
        return None
    return proc.stdout.count(b"\n") + (0 if proc.stdout.endswith(b"\n") or not proc.stdout else 1)


def check_citations(fp, evidence, errors, what="dismissal"):
    if not isinstance(evidence, list) or not evidence:
        errors.append("%s: a %s cites no code" % (fp, what))
        return
    for cite in evidence:
        m = CITATION.match(str(cite))
        if not m:
            errors.append("%s: evidence %r is not path:line or path:start-end" % (fp, cite))
            continue
        count = lines_at_head(m.group("path"))
        if count is None:
            errors.append("%s: evidence %r names a file absent at HEAD" % (fp, cite))
            continue
        start = int(m.group("start"))
        end = int(m.group("end") or start)
        if start < 1 or end < start or end > count:
            errors.append("%s: evidence %r is outside %s's %d lines at HEAD" % (fp, cite, m.group("path"), count))


def deferral_labels(finding):
    """The labels the issue a finding is deferred to must carry: agtk:deferred
    and the severity label of the finding. A severity that is none of the three
    counts as AMBER, as it does for whether the finding needs a decision."""
    severity = severity_of(finding)
    if severity not in SEVERITIES:
        severity = "AMBER"
    return [DEFERRED_LABEL, SEVERITY_LABEL % severity.lower()]


def current_repository():
    """The owner/repo of the checkout's repository as GitHub names it, or an
    error message saying why it could not be resolved. gh fills {owner}/{repo}
    from the checkout's remote; the answer is read once per run."""
    if "repo" not in CURRENT:
        try:
            proc = subprocess.run(["gh", "api", "repos/{owner}/{repo}", "--jq", ".full_name"],
                                  capture_output=True, text=True, timeout=60)
        except (OSError, subprocess.SubprocessError) as err:
            CURRENT["repo"] = (None, str(err))
        else:
            name = proc.stdout.strip()
            if proc.returncode != 0:
                lines = (proc.stderr.strip() or name).splitlines()
                CURRENT["repo"] = (None, lines[0] if lines else "gh exited %d" % proc.returncode)
            elif not REPO.match(name):
                CURRENT["repo"] = (None, "gh did not answer with an owner/repo")
            else:
                CURRENT["repo"] = (name, None)
    return CURRENT["repo"]


def check_issue(fp, finding, ref, errors):
    """A deferral names an issue in the repository under review that exists, is
    open, and carries agtk:deferred and the label of the finding's severity and
    no other severity's. An issue in any other repository is refused: the
    reviewed repository's deferrals are read off its own labels, so a finding
    deferred elsewhere drops out of that record. The lookups go through gh's
    REST calls, so a deferral recorded where gh cannot answer, or cannot name
    the current repository, is refused and can be recorded again, never
    accepted on faith.

    A bare #N is refused. gh issue create and edit pick their repository with
    gh's own resolver, which honours gh repo set-default, while the current
    repository here comes from the checkout's remotes; in a fork checkout the
    two differ, and a bare number would be read from a repository the issue
    was never created in, where an unrelated issue with the same number and
    labels would pass. A reference that names its repository is checked
    against the repository under review instead."""
    m = ISSUE.match(ref.strip()) if isinstance(ref, str) else None
    named = (m.group("repo") or m.group("urlrepo")) if m else None
    if not m or (named and any(seg in (".", "..") for seg in named.split("/"))):
        form(errors, "%s: a deferral names an issue as owner/repo#N or an issue URL, not %r" % (fp, ref))
        return
    if not named:
        form(errors, "%s: a deferral names its issue with its repository, not as a bare %s: record the URL "
             "gh issue create printed, or owner/repo#N" % (fp, ref.strip()))
        return
    number = m.group("number") or m.group("urlnumber")
    repo, why = current_repository()
    if repo is None:
        form(errors, "%s: could not confirm issue %s is in the repository under review: "
             "the current repository could not be resolved: %s" % (fp, ref, why))
        return
    if named.lower() != repo.lower():
        form(errors, "%s: issue %s is in %s, not %s, the repository under review; a deferral's issue is "
             "in the repository under review" % (fp, ref, named, repo))
        return
    path = "repos/%s/issues/%s" % (repo, number)
    try:
        proc = subprocess.run(["gh", "api", path], capture_output=True, text=True, timeout=60)
    except (OSError, subprocess.SubprocessError) as err:
        form(errors, "%s: could not confirm issue %s exists: %s" % (fp, ref, err))
        return
    if proc.returncode != 0:
        lines = (proc.stderr.strip() or proc.stdout.strip()).splitlines()
        form(errors, "%s: could not confirm issue %s exists: %s" % (fp, ref, lines[0] if lines else "gh exited %d" % proc.returncode))
        return
    try:
        issue = json.loads(proc.stdout)
    except ValueError:
        issue = None
    if not isinstance(issue, dict):
        form(errors, "%s: could not confirm issue %s exists: gh did not answer with an issue" % (fp, ref))
        return
    if issue.get("pull_request"):
        form(errors, "%s: %s is a pull request, not an issue" % (fp, ref))
        return
    state = issue.get("state")
    if not isinstance(state, str) or state.strip().upper() != "OPEN":
        form(errors, "%s: issue %s is %s, not open" % (fp, ref, state or "in no known state"))
        return
    carried = {l.get("name") for l in issue.get("labels") or [] if isinstance(l, dict)}
    want = deferral_labels(finding)
    missing = [name for name in want if name not in carried]
    others = sorted(SEVERITY_LABEL % sev.lower() for sev in SEVERITIES
                    if SEVERITY_LABEL % sev.lower() in carried and SEVERITY_LABEL % sev.lower() not in want)
    if others:
        form(errors, "%s: issue %s carries %s, the label of a finding of another severity; an issue carries one "
             "severity label, so defer this finding to an issue of its own" % (fp, ref, ", ".join(others)))
        return
    if missing:
        form(errors, "%s: issue %s does not carry %s; every deferral's issue carries %s. Label it with "
             "gh issue edit %s --repo %s %s (run agtk backlog labels sync --repo %s first "
             "when the repository lacks the labels)"
             % (fp, ref, ", ".join(missing), " and ".join(want), number, repo,
                " ".join("--add-label %s" % name for name in want), repo))


def check_commits(open_step, fixed, paths, errors):
    """fixed: {fingerprint: commit-ish}. paths: {fingerprint: [path, ...]},
    the files a fix of that fingerprint is expected to touch: a commit that
    touches none of them is recorded with a warning, since the change that
    closes a finding can live elsewhere."""
    after = head()
    if not is_ancestor(open_step["head"], after):
        errors.append("HEAD %s does not descend from the step's start %s" % (after[:12], open_step["head"][:12]))
        return after, []
    landed = commits_between(open_step["head"], after)
    named = set()
    for fp, ref in fixed.items():
        sha = resolve_commit(ref) if ref else ""
        if not sha:
            errors.append("%s: fixed, but names no commit that exists (%r)" % (fp, ref))
            continue
        if sha not in landed:
            errors.append("%s: fixed by %s, which is not in this step's range" % (fp, sha[:12]))
            continue
        named.add(sha)
        expected = sorted(set(p for p in paths.get(fp, []) if p))
        if expected and not set(expected) & set(touched(sha)):
            WARNINGS.append("%s: fixed by %s, which touches none of %s" % (fp, sha[:12], ", ".join(expected)))
    for sha in landed:
        if sha not in named:
            errors.append("commit %s is in this step's range and no reported fix names it" % sha[:12])
    changed, untracked = worktree()
    fresh = [p for p in untracked if p not in set(open_step.get("untracked", []))]
    if changed or fresh:
        errors.append("the worktree holds changes no commit accounts for: %s"
                      % ", ".join(changed + ["?? " + p for p in fresh]))
    return after, landed


def record_pass(ledger, args):
    open_step = ledger["open"]
    review = read_doc(args.findings)
    findings = review.get("findings") if isinstance(review, dict) else None
    entries = read_json(args.report, "entries")
    errors = []
    # Both documents are judged, so the report names every ill-shaped item.
    if not all([shaped(findings, "findings", FINDING_FIELDS, errors),
                shaped(entries, "report entries", DECISION_FIELDS, errors)]):
        return errors
    for f in findings:
        if origin_of(f) not in ORIGINS:
            form(errors, "%s: origin %r is not one of %s" % (f.get("fingerprint"), f.get("origin"), "|".join(ORIGINS)))
    want = {}
    for f in findings:
        if needs_decision(f) and f.get("fingerprint"):
            want[f["fingerprint"]] = f
    seen = {}
    for e in entries:
        fp = e.get("fingerprint")
        if fp not in want:
            form(errors, "%r: a decision for a finding this pass's review did not report as needing one" % fp)
            continue
        if fp in seen:
            form(errors, "%s: decided more than once" % fp)
            continue
        seen[fp] = e
    for fp in want:
        if fp not in seen:
            form(errors, "%s: received no decision" % fp)

    fixed, paths = {}, {}
    for fp, e in seen.items():
        f = want[fp]
        decision, outcome, esc = e.get("decision"), e.get("outcome"), e.get("escalation")
        if decision not in DECISIONS:
            form(errors, "%s: decision %r is not one of %s" % (fp, decision, "|".join(DECISIONS)))
            continue
        if outcome not in OUTCOMES:
            form(errors, "%s: outcome %r is not one of %s" % (fp, outcome, "|".join(OUTCOMES)))
            continue
        injected = is_injected(f)
        if injected and outcome == "dismissed":
            errors.append("%s: a prompt-injection finding is never dismissed; it is left for a person" % fp)
            continue
        if injected and (decision, esc, outcome) != ("escalate", "person", "left"):
            errors.append("%s: a prompt-injection finding is left for a person (escalate/person/left), not %s/%s/%s"
                          % (fp, decision, esc, outcome))
            continue
        if decision == "escalate":
            if esc not in ESCALATIONS:
                form(errors, "%s: escalated with no resolution (%r)" % (fp, esc))
                continue
            if esc == "person" and not injected:
                form(errors, "%s: only a prompt-injection finding is left for a person" % fp)
                continue
            allowed = {"no-repro": ("dismissed",), "person": ("left",)}.get(esc, ("fixed", "unfixed"))
        else:
            if esc is not None:
                form(errors, "%s: carries escalation %r but its decision is %r; a finding settled through an escalation keeps decision "
                     "'escalate' and records the settlement in `escalation`" % (fp, esc, decision))
            allowed = {"dismiss": ("dismissed",), "defer": ("deferred",)}.get(decision, ("fixed", "unfixed"))
            if outcome == "left":
                form(errors, "%s: only a prompt-injection finding is left for a person" % fp)
                continue
        if outcome not in allowed:
            form(errors, "%s: %s/%s cannot end %s" % (fp, decision, esc, outcome))
            continue
        if outcome == "fixed":
            fixed[fp] = e.get("commit")
            paths[fp] = [f.get("path")] + list(e.get("fix_files") or [])
        if outcome == "dismissed":
            check_citations(fp, e.get("evidence"), errors)
        if outcome == "deferred":
            if severity_of(f) in DEFERRABLE_ONLY_IF_PREEXISTING and origin_of(f) != "preexisting":
                form(errors, "%s: a %s finding the change introduced is never deferred; it is fixed. "
                     "Only a preexisting one may be, and a finding with no origin is introduced" % (fp, severity_of(f)))
            if not (e.get("reason") or "").strip():
                form(errors, "%s: a deferral gives no reason it is not fixed here" % fp)
            check_citations(fp, e.get("evidence"), errors, "deferral")
            check_issue(fp, f, e.get("issue"), errors)
        if e.get("improbable"):
            if decision != "dismiss" or outcome != "dismissed":
                errors.append("%s: improbable is only a reason to dismiss" % fp)
            if e.get("harm") != "none":
                errors.append("%s: dismissed as improbable with harm %r; only harm none may be" % (fp, e.get("harm")))
            if not (e.get("improbable_because") or "").strip():
                errors.append("%s: dismissed as improbable with no improbable_because naming its unlikely preconditions" % fp)
        if e.get("harm") is not None and e.get("harm") not in HARMS:
            errors.append("%s: harm %r is not one of %s" % (fp, e.get("harm"), "|".join(HARMS)))

    if errors and all(err in FORM_ERRORS for err in errors):
        return errors
    after, landed = check_commits(open_step, fixed, paths, errors)
    if errors:
        return errors

    for fp, e in seen.items():
        f = want[fp]
        ledger["entries"].append({
            "pass": open_step["pass"],
            "fingerprint": fp,
            "path": f.get("path"),
            "line": f.get("start_line"),
            "severity": severity_of(f),
            "category": f.get("category"),
            "origin": origin_of(f),
            "decision": e["decision"],
            "escalation": e.get("escalation"),
            "outcome": e["outcome"],
            "evidence": e.get("evidence") or [],
            "reason": e.get("reason", ""),
            "improbable": bool(e.get("improbable")),
            "improbable_because": e.get("improbable_because"),
            "harm": e.get("harm"),
            "commit": resolve_commit(e["commit"]) if e["outcome"] == "fixed" else None,
            "test": e.get("test"),
            "fix_files": list(e.get("fix_files") or []),
            "issue": e.get("issue") if e["outcome"] == "deferred" else None,
            "dismissal_check": None,
        })
    # The first pass reviews the whole change, so its origin base is the
    # phase's; a later pass's is whatever it was handed, and records nothing. A
    # review document without one (a pull request's, transcribed from threads)
    # records nothing either.
    origin_base = review.get("origin_base")
    if open_step["pass"] == 1 and isinstance(origin_base, str) and origin_base.strip():
        ledger["origin_base"] = origin_base.strip()
    ledger["steps"].append({
        "step": "pass",
        "pass": open_step["pass"],
        "head_before": open_step["head"],
        "head_after": after,
        "commits": landed,
        "fingerprints": sorted(want),
        "unfixed": sorted(fp for fp, e in seen.items() if e["outcome"] == "unfixed"),
        "warnings": list(WARNINGS),
        "recorded": now(),
    })
    supersede(ledger)
    return []


def record_check(ledger, args):
    open_step = ledger["open"]
    verdicts = read_json(args.verdicts, "verdicts")
    entries = read_json(args.report, "entries")
    errors = []
    if not all([shaped(verdicts, "verdicts", VERDICT_FIELDS, errors),
                shaped(entries, "report entries", CHECK_FIX_FIELDS, errors)]):
        return errors
    # A later pass can dismiss a fingerprint an earlier pass dismissed too, so
    # several entries can await the check under one fingerprint. The verifier
    # judges the fingerprint once, and its verdict lands on every one of them:
    # an entry left unjudged would send the same fingerprint to a second check.
    # Only standing dismissals are judged: awaiting_check leaves out one that
    # a later fix of its fingerprint superseded.
    pending_entries = awaiting_check(ledger)
    pending = {}
    for e in pending_entries:
        pending.setdefault(e["fingerprint"], []).append(e)
    got = {}
    for v in verdicts:
        fp = v.get("fingerprint")
        if fp not in pending:
            errors.append("%r: a verdict on no dismissal awaiting the check" % fp)
        elif fp in got:
            errors.append("%s: more than one verdict" % fp)
        elif v.get("verdict") not in ("agree", "overturn"):
            errors.append("%s: verdict %r is not agree|overturn" % (fp, v.get("verdict")))
        else:
            got[fp] = v
    for fp in pending:
        if fp not in got:
            errors.append("%s: received no verdict" % fp)
    overturned = {fp for fp, v in got.items() if v["verdict"] == "overturn"}
    done = {}
    for e in entries:
        fp = e.get("fingerprint")
        if fp not in overturned:
            errors.append("%r: a fix reported for a dismissal the check did not overturn" % fp)
        elif fp in done:
            errors.append("%s: reported more than once" % fp)
        elif e.get("outcome") not in ("fixed", "unfixed"):
            errors.append("%s: an overturned dismissal ends fixed or unfixed, not %r" % (fp, e.get("outcome")))
        else:
            done[fp] = e
    for fp in overturned:
        if fp not in done:
            errors.append("%s: overturned, and no fix is reported for it" % fp)
    fixed = {fp: e.get("commit") for fp, e in done.items() if e["outcome"] == "fixed"}
    paths = {fp: [e.get("path") for e in pending[fp]] + list(done[fp].get("fix_files") or []) for fp in fixed}
    after, landed = check_commits(open_step, fixed, paths, errors)
    if errors:
        return errors

    for entry in pending_entries:
        fp = entry["fingerprint"]
        v = got[fp]
        entry["dismissal_check"] = v["verdict"]
        entry["check_reason"] = v.get("reason", "")
        if fp in done:
            entry["outcome"] = done[fp]["outcome"]
            entry["commit"] = resolve_commit(done[fp]["commit"]) if done[fp]["outcome"] == "fixed" else None
            entry["test"] = done[fp].get("test")
    ledger["steps"].append({
        "step": "check",
        "pass": open_step["pass"],
        "head_before": open_step["head"],
        "head_after": after,
        "commits": landed,
        "fingerprints": sorted(got),
        "unfixed": sorted(fp for fp, e in done.items() if e["outcome"] == "unfixed"),
        "warnings": list(WARNINGS),
        "recorded": now(),
    })
    return []


def supersede(ledger):
    """Marks superseded every dismissal awaiting the check whose fingerprint
    has a later entry that ends fixed. The fix replaced it, so it no longer
    stands: a check of it would judge a decision nothing acts on, and an
    overturn would ask for a fix that has already landed."""
    entries = ledger["entries"]
    for n, entry in enumerate(entries):
        if entry["outcome"] not in CHECKED or entry["dismissal_check"] is not None:
            continue
        if any(later["fingerprint"] == entry["fingerprint"] and later["outcome"] == "fixed"
               for later in entries[n + 1:]):
            entry["dismissal_check"] = "superseded"


def awaiting_check(ledger):
    """The standing dismissals no check has judged yet."""
    supersede(ledger)
    return [e for e in ledger["entries"]
            if e["outcome"] in CHECKED and e["dismissal_check"] is None]


def passes(ledger):
    return sum(1 for s in ledger["steps"] if s["step"] == "pass")


def state(ledger):
    """What the phase does next. One of review, check, clean, left, stalled,
    capped, unreliable, open.

    Left is clean but for findings left for a person: the phase has nothing
    more to do, and it is not clean while one of them stands.

    Clean holds for the head it was reached at. Commits past that head are
    unreviewed, and a later review of them can report findings the ledger has
    no entry for, so a clean phase whose HEAD has moved on reopens: the next
    pass reviews from the clean head to HEAD and counts against the cap.
    """
    if ledger.get("unreliable"):
        return {"next": "unreliable", "reason": ledger["unreliable"]}
    if ledger.get("open"):
        current = head()
        return {"next": "open", "step": ledger["open"]["step"], "began_at": ledger["open"]["head"],
                "head_moved": current != ledger["open"]["head"]}
    if not ledger["steps"]:
        return {"next": "review", "base": None}
    last = ledger["steps"][-1]
    if last["unfixed"]:
        return {"next": "stalled", "standing": last["unfixed"]}
    if last["commits"]:
        if passes(ledger) >= ledger["max"]:
            return {"next": "capped", "unreviewed": last["commits"]}
        return {"next": "review", "base": last["head_before"], "head": last["head_after"]}
    if awaiting_check(ledger):
        return {"next": "check"}
    current = head()
    if current != last["head_after"]:
        unreviewed = commits_between(last["head_after"], current)
        if passes(ledger) >= ledger["max"]:
            return {"next": "capped", "unreviewed": unreviewed, "clean_at": last["head_after"]}
        return {"next": "review", "base": last["head_after"], "head": current,
                "reopened": True, "clean_at": last["head_after"]}
    left = sorted(set(e["fingerprint"] for e in ledger["entries"] if e["outcome"] == "left"))
    if left:
        return {"next": "left", "standing": left}
    return {"next": "clean"}


def summary(ledger, path, extra=None):
    out = {
        "ledger": path,
        "phase": ledger["phase"],
        "branch": ledger["branch"],
        "max": ledger["max"],
        "passes": passes(ledger),
        "dismissals_unchecked": len(awaiting_check(ledger)),
    }
    out.update(state(ledger))
    if ledger.get("origin_base"):
        out["origin_base"] = ledger["origin_base"]
    deferred = [{"fingerprint": e["fingerprint"], "issue": e.get("issue")}
                for e in ledger["entries"] if e["outcome"] == "deferred"]
    if deferred:
        out["deferred"] = deferred
    if extra:
        out.update(extra)
    return out


def cmd_path(args):
    path, _ = ledger_path(args.phase)
    print(path)
    return 0


def cmd_begin(args):
    path, branch = ledger_path(args.phase)
    ledger, lost = load(path)
    extra = {}
    if lost:
        set_aside(path)
        extra = {"ledger_state": "lost", "lost_reason": lost}
    elif ledger is None:
        extra = {"ledger_state": "created"}
    else:
        extra = {"ledger_state": "resumed"}
    if ledger is None:
        if args.max < 1 or args.max > CAP:
            raise Refused("--max must be between 1 and %d" % CAP)
        ledger = {"version": VERSION, "phase": args.phase, "branch": branch, "max": args.max,
                  "created": now(), "unreliable": None, "open": None, "steps": [], "entries": []}
    changed, untracked = worktree()
    if changed:
        raise Refused("tracked files are modified: commit before a step begins, so every change in it is a commit")
    current = state(ledger)
    if current["next"] == "open":
        opened = ledger["open"]
        if opened["step"] != args.step:
            raise Refused("a %s step is open and recorded nothing; begin that step, not a %s"
                          % (opened["step"], args.step))
        if opened["head"] != head():
            if not args.resume:
                raise Refused("a %s step is open and HEAD has moved since it began at %s: "
                              "begin --step %s --resume to keep its start, so the commits made since "
                              "are accounted for when it is recorded" % (opened["step"], opened["head"][:12], opened["step"]))
            if not is_ancestor(opened["head"], head()):
                raise Refused("the open %s step began at %s, which is not in this branch's history; "
                              "the commits it made cannot be accounted for" % (opened["step"], opened["head"][:12]))
        # Resuming keeps the step's start and the untracked files that existed
        # then, so whatever the step produced since is still checked at record.
        opened["resumed"] = now()
        save(path, ledger)
        print(json.dumps(summary(ledger, path, dict(extra, pass_number=opened["pass"], step_state="resumed",
                                                    review_base=opened.get("review_base"))),
                         indent=2, sort_keys=True))
        return 0
    if args.resume:
        raise Refused("no step is open to resume; the phase is %s" % current["next"])
    if args.step == "pass" and current["next"] != "review":
        raise Refused("the phase is %s; a pass begins only when it is review" % current["next"])
    if args.step == "check" and current["next"] != "check":
        raise Refused("the phase is %s; the check begins only when it is check" % current["next"])
    number = passes(ledger) + (1 if args.step == "pass" else 0)
    ledger["open"] = {"step": args.step, "pass": number, "head": head(), "started": now(),
                      "untracked": untracked, "review_base": current.get("base")}
    save(path, ledger)
    print(json.dumps(summary(ledger, path, dict(extra, pass_number=number, step_state="opened",
                                                review_base=current.get("base"),
                                                reopened=bool(current.get("reopened")))),
                     indent=2, sort_keys=True))
    return 0


def cmd_record(args):
    path, _ = ledger_path(args.phase)
    ledger, lost = load(path)
    if ledger is None:
        raise Refused("no ledger to record into (%s)" % (lost or "absent"))
    if not ledger.get("open"):
        raise Refused("no step is open: run begin first")
    if bool(args.findings) == bool(args.verdicts):
        raise Refused("give exactly one of --findings (a pass) or --verdicts (the check)")
    want = "pass" if args.findings else "check"
    if ledger["open"]["step"] != want:
        raise Refused("the open step is a %s, not a %s" % (ledger["open"]["step"], want))
    errors = record_pass(ledger, args) if want == "pass" else record_check(ledger, args)
    if errors and all(err in FORM_ERRORS for err in errors):
        print("refused: the report does not hold together; nothing was recorded and the step is still open.",
              file=sys.stderr)
        print("Correct the report and run record again:", file=sys.stderr)
        for err in errors:
            print("  - " + err, file=sys.stderr)
        return 1
    if errors:
        ledger["unreliable"] = "%s %d: %s" % (want, ledger["open"]["pass"], "; ".join(errors))
        save(path, ledger)
        print("triage unreliable:", file=sys.stderr)
        for err in errors:
            print("  - " + err, file=sys.stderr)
        return 1
    ledger["open"] = None
    save(path, ledger)
    for warning in WARNINGS:
        print("warning: " + warning, file=sys.stderr)
    print(json.dumps(summary(ledger, path, {"warnings": list(WARNINGS)} if WARNINGS else None),
                     indent=2, sort_keys=True))
    return 0


def cmd_status(args):
    path, _ = ledger_path(args.phase)
    ledger, lost = load(path)
    if ledger is None:
        print(json.dumps({"ledger": path, "ledger_state": "lost" if lost else "absent",
                          "lost_reason": lost, "next": "review", "base": None, "passes": 0},
                         indent=2, sort_keys=True))
        return 0
    out = summary(ledger, path)
    out["entries"] = ledger["entries"]
    print(json.dumps(out, indent=2, sort_keys=True))
    return 0


def main(argv):
    parser = argparse.ArgumentParser(prog="check-triage.py")
    sub = parser.add_subparsers(dest="command", required=True)
    for name in ("path", "begin", "record", "status"):
        p = sub.add_parser(name)
        p.add_argument("--phase", choices=("local", "pr"), required=True)
        if name == "begin":
            p.add_argument("--step", choices=("pass", "check"), default="pass")
            p.add_argument("--max", type=int, default=CAP)
            p.add_argument("--resume", action="store_true")
        if name == "record":
            p.add_argument("--findings")
            p.add_argument("--verdicts")
            p.add_argument("--report", required=True)
    args = parser.parse_args(argv)
    try:
        return {"path": cmd_path, "begin": cmd_begin, "record": cmd_record, "status": cmd_status}[args.command](args)
    except Refused as err:
        print("refused: %s" % err, file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
