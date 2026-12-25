#!/usr/bin/env python3
"""State of a repository code review, kept on a git branch, and its issues.

    review.py [-C <workdir>] <command> ...

`init` and `open` choose <workdir> themselves unless -C names one, and print it;
every other command needs -C. <workdir> holds two worktrees of the reviewed checkout: code/, detached at the
commit under review, and state/, detached on the checkpoint branch. That branch
shares no history with the code and holds the whole state of the review. It is
pushed to the plan's "tracker" repository, where the control issue and the
security findings are filed too; the other findings go to its "publish" one.

  plan.json                  what is reviewed and how
  notes.md                   the repository's review notes at the commit
  findings/<unit>.json       what a unit's reviewer reported, unverified
  verdicts/<unit>/<n>.json   the verdict on finding n (1-based)
  filed/<unit>/<n>.json      the issue filed for finding n, or the open one that covers it
  done/<unit>.json           the unit is verified, filed and recorded
  extras.json                the units the completeness pass added

Every command that writes state commits and pushes it before it returns. An
agent writes its result under <workdir>/draft/, at the path above, and `save`
moves it into the state once it is valid: whatever state/ holds is finished.

  init <plan.json> --checkout <dir>       start a review: branch, control issue
  open <owner/repo#N> --checkout <dir> [--trust-tracker]
                                          get a started review from its control issue
  status                                  print the state as JSON
  notes                                   print the review notes
  unit <unit>                             print a unit's scope and lenses
  finding <unit> <n>                      print one finding
  labels                                  print the labels a verdict may name
  save <path>                             take a findings, verdict, filed or extras draft into the state
  drafts <unit>                           print the confirmed findings not yet filed
  issues                                  print the open issues of people who can write to their repository
  issue <owner/repo#N>                    print one of them in full
  file <unit> <n>                         create the issue for a finding
  done <unit>                             record a unit; refuses while a step is missing
  finish                                  post the summary; refuses while a unit is missing
"""
import fcntl
import functools
import hashlib
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import time
import urllib.parse

SEVERITIES = ["critical", "high", "medium", "low"]
# The lowest risk score, likelihood times consequence, of each severity.
RISK_BANDS = [(20, "critical"), (10, "high"), (5, "medium"), (1, "low")]
CATEGORIES = ["bug", "security", "performance", "docs", "testing", "ci-cd", "conventions", "feature-gap"]
TYPES = ["Bug", "Feature", "Task"]
VERDICTS = ["confirmed", "refuted", "uncertain"]
ID = re.compile(r"[a-z0-9]+(-[a-z0-9]+)*")
REPO = re.compile(r"[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+")
REF = re.compile(r"([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)#([0-9]+)")
LOCATION = re.compile(r"(?P<path>.+?)(?::(?P<from>[0-9]+)(?:-(?P<to>[0-9]+))?)?")
# Nothing a shell reads as more than a word: the branch names the work directory, which stands in commands.
BRANCH = r"[A-Za-z0-9][A-Za-z0-9._/-]*"
CONTROL_MARKER = re.compile(rf"<!-- repo-code-review branch=({BRANCH}) state=([0-9a-f]{{40}}) -->")
# Published text describes the change, never the tool that wrote it. The shapes are those of agtk's own
# guard (internal/guard/footers.go): a line that is a footer, not a sentence that names one.
FOOTER = re.compile(r"^\s*(co-authored-by:|claude-session:)|claude\.ai/code/session_\S|^[^a-z\n]*generated with", re.I | re.M)
# GitHub refuses a body over 65536 characters.
BODY_LIMIT = 65000

# Seconds a command may take. A large fetch needs minutes.
CALL_LIMIT = float(os.environ.get("REPO_CODE_REVIEW_CALL_LIMIT", 900))

# The last commit of state/ the tracker has, kept per worktree.
PUSHED = "refs/worktree/pushed"

HERE = os.path.dirname(os.path.abspath(__file__))
WORK = CODE = STATE = DRAFT = ""


def die(msg):
    sys.exit("review.py: " + msg)


def use(workdir):
    global WORK, CODE, STATE, DRAFT
    WORK = os.path.abspath(workdir)
    CODE, STATE, DRAFT = (os.path.join(WORK, d) for d in ("code", "state", "draft"))


def load(path):
    with open(path, encoding="utf-8") as f:
        return json.load(f)


def dump(path, value):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    # Written beside state/ and renamed in, so a commit running next to this one never takes half a file.
    tmp = os.path.join(WORK, f"tmp-{os.getpid()}")
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump(value, f, indent=1, ensure_ascii=False)
        f.write("\n")
    os.replace(tmp, path)


def call(args, cwd=None, stdin="", limit=None):
    """Runs a command that may neither hang nor ask for a password.

    The output goes to files because a helper that git leaves behind on a timeout keeps a pipe open."""
    limit = limit or CALL_LIMIT
    with tempfile.TemporaryFile("w+") as given, tempfile.TemporaryFile("w+") as out, tempfile.TemporaryFile("w+") as err:
        given.write(stdin)
        given.seek(0)
        try:
            code = subprocess.run(args, cwd=cwd, stdin=given, stdout=out, stderr=err, timeout=limit,
                                  env={**os.environ, "GIT_TERMINAL_PROMPT": "0"}).returncode
        except subprocess.TimeoutExpired:
            return subprocess.CompletedProcess(args, 124, "", f"no answer within {limit:g} seconds")
        out.seek(0)
        err.seek(0)
        return subprocess.CompletedProcess(args, code, out.read(), err.read())


def run(args, cwd=None, stdin=""):
    r = call(args, cwd, stdin)
    if r.returncode != 0:
        die(f"`{' '.join(args[:4])} …` failed: {(r.stderr or r.stdout).strip()}")
    return r.stdout


def git(cwd, *args):
    # The checkpoint branch holds JSON only, so the repository's commit and
    # push hooks have nothing to check there and may not find what they need.
    return run(["git", "-c", "core.hooksPath=/dev/null", *args], cwd=cwd).strip()


def gh(method, path, payload=None):
    args = ["gh", "api", "-X", method, path]
    if payload is None:
        out = run(args)
    else:
        out = run(args + ["--input", "-"], stdin=json.dumps(payload))
    return json.loads(out)


def gh_list(path):
    """Every item of a paginated list."""
    return [x for page in json.loads(run(["gh", "api", "--paginate", "--slurp", path])) for x in page]


def plan():
    return load(os.path.join(STATE, "plan.json"))


def origin_repo(checkout):
    origin = re.search(r"([^/:]+/[^/]+?)(\.git)?/?$", git(checkout, "remote", "get-url", "origin"))
    return origin[1] if origin else ""


def remote_url(checkout, repo):
    """The URL that reaches repo the way the checkout's origin reaches its own.

    Derived at each use and stored nowhere: an origin URL may carry a token."""
    origin = git(checkout, "remote", "get-url", "origin")
    url, n = re.subn(r"[^/:]+/[^/]+?(\.git)?/?$", lambda _: repo, origin)
    if not n:
        die(f"cannot derive a URL for {repo} from origin {origin.split('@')[-1]}")
    return url


class Refused(SystemExit):
    """The tracker's own rules refused a push."""


def push():
    """Pushes state/ to the checkpoint branch, riding out a network failure."""
    p = plan()
    url = remote_url(STATE, p["tracker"])
    err = ""
    for attempt in range(4):
        if attempt:
            time.sleep(2 ** attempt)
        # Every save waits for this one.
        r = call(["git", "-c", "core.hooksPath=/dev/null", "push", "-q", url, f"HEAD:refs/heads/{p['branch']}"], STATE, limit=60)
        err = r.stderr.strip()
        if r.returncode == 0:
            git(STATE, "update-ref", PUSHED, "HEAD")
            return
        if "[remote rejected]" in err:
            # A rule of the repository, such as push protection against secrets. The refused commit must not
            # go along with the next one, which holds the corrected file.
            if call(["git", "rev-parse", "-q", "--verify", PUSHED], STATE).returncode == 0:
                git(STATE, "reset", "-q", "--soft", PUSHED)
            raise Refused(f"review.py: {p['tracker']} refused the push; correct the draft and save it again. {err}")
        if "rejected" in err:
            die(f"the push to {p['branch']} was rejected; another session is ahead of this one. Stop that one, or remove {WORK} and `open` the review again. {err}")
    die("push failed, the checkpoint is committed locally only: " + err)


def commit_state(what):
    # Forced: the user's own ignore rules do not apply to files the helper wrote.
    git(STATE, "add", "-A", "-f")
    if git(STATE, "diff", "--cached", "--name-only"):
        git(STATE, "commit", "-q", "-m", f"chore(code-review): checkpoint {what}")


def checkpoint(what, rel=None, value=None):
    """Commits state/ and pushes, with value written to rel first. Serialised: verifiers run side by side."""
    with open(os.path.join(WORK, "lock"), "w") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        if rel:
            dump(os.path.join(STATE, rel), value)
        commit_state(what)
        try:
            push()
        except Refused:
            # Left in state/, the refused file would count as saved and hold up everybody else's push.
            if rel and call(["git", "cat-file", "-e", "HEAD:" + rel], STATE).returncode == 0:
                git(STATE, "checkout", "-q", "HEAD", "--", rel)
            elif rel:
                git(STATE, "rm", "-q", "-f", "--", rel)
            raise


def check_identity(checkout):
    if "noreply@anthropic.com" in git(checkout, "var", "GIT_COMMITTER_IDENT"):
        die("git's identity is not the user's; run `agtk cloud init` first")


# --- reading the state ---------------------------------------------------

def extras():
    path = os.path.join(STATE, "extras.json")
    return load(path)["units"] if os.path.exists(path) else None


def units():
    return plan()["units"] + (extras() or [])


def issue_ref(filed):
    """How a comment on the control issue names a filed issue."""
    return ("" if filed["repo"] == plan()["tracker"] else filed["repo"]) + f"#{filed['created']}"


def filed_issues():
    """The verdict and the record of every issue filed, the riskiest first."""
    rows = [(numbered("verdicts", u["id"])[n], f)
            for u in units() for n, f in numbered("filed", u["id"]).items() if "created" in f]
    return sorted(rows, key=lambda x: (SEVERITIES.index(x[0]["severity"]), -score(x[0]), x[1]["created"]))


def score(verdict):
    risk = verdict.get("risk")
    return risk["likelihood"] * risk["consequence"] if risk else 0


def unit(uid):
    for u in units():
        if u["id"] == uid:
            return u
    die(f"no unit {uid} in the plan")


def findings(uid):
    path = os.path.join(STATE, "findings", uid + ".json")
    return load(path)["findings"] if os.path.exists(path) else None


def numbered(kind, uid):
    """The records of one kind for a unit, by finding number."""
    d = os.path.join(STATE, kind, uid)
    names = os.listdir(d) if os.path.isdir(d) else []
    return {int(n[:-5]): load(os.path.join(d, n)) for n in names if n.endswith(".json")}


def is_done(name):
    return os.path.exists(os.path.join(STATE, "done", name + ".json"))


# --- validation ----------------------------------------------------------

def need(value, keys, where):
    for k in keys:
        if not isinstance(value.get(k), str) or not value[k].strip():
            die(f'{where}: missing or empty "{k}"')


def one_of(value, key, allowed, where):
    if value.get(key) not in allowed:
        die(f'{where}: "{key}" must be one of {allowed}')


def check_footer(value, where):
    """Refuses a footer in any text of a draft, however deep."""
    if isinstance(value, str) and FOOTER.search(value):
        die(f"{where}: published text credits no tool and links no session")
    for v in value.values() if isinstance(value, dict) else value if isinstance(value, list) else ():
        check_footer(v, where)


def check_locations(value, where):
    locations = value.get("locations")
    if not isinstance(locations, list) or not locations:
        die(f'{where}: "locations" must be a non-empty list of path:line')
    for loc in locations:
        path = LOCATION.fullmatch(loc)["path"]
        # An absolute path would show the user's directories in a published issue.
        inside = not os.path.isabs(path) and os.path.normpath(path).split("/")[0] != ".."
        if not inside or not os.path.exists(os.path.join(CODE, path)):
            die(f"{where}: {path} does not exist at the reviewed commit; paths are relative to the repository root")


def check_risk(value, where):
    """Rates a security finding: its severity is the band its score falls in, never a judgement of its own."""
    risk = value.get("risk")
    if not isinstance(risk, dict):
        die(f'{where}: a security finding needs "risk"')
    for k in ("likelihood", "consequence"):
        if type(risk.get(k)) is not int or not 1 <= risk[k] <= 5:
            die(f'{where}: risk "{k}" must be a whole number from 1 to 5')
    need(risk, ["attacker", "likelihood_reason", "consequence_reason"], where + " risk")
    value["severity"] = next(name for low, name in RISK_BANDS if score(value) >= low)


def check_units(value, where, taken):
    lenses = load(os.path.join(HERE, "lenses.json"))
    if not isinstance(value, list):
        die(f'{where}: "units" must be a list')
    for u in value:
        need(u, ["id", "group", "paths"], where)
        if not ID.fullmatch(u["id"]) or u["id"] == "review":
            die(f'{where}: unit id "{u["id"]}" is not lower-case kebab-case')
        if u["id"] in taken:
            die(f'{where}: unit id "{u["id"]}" is used twice')
        taken.add(u["id"])
        if not u.get("lenses") and not u.get("focus"):
            die(f'{where}: unit {u["id"]} has neither "lenses" nor "focus"')
        for lens in u.get("lenses", []):
            if lens not in lenses:
                die(f"{where}: unknown lens {lens}; use {sorted(lenses)} or a \"focus\"")


# --- starting and resuming -----------------------------------------------

def read_notes():
    """The review notes at the reviewed commit, stack notes included."""
    root = os.path.join(CODE, ".agentic-toolkit")
    stacked = os.path.exists(os.path.join(root, "manifest.yaml"))
    if not stacked and not os.path.isdir(os.path.join(root, "code-review", "notes")):
        return ""
    if not shutil.which("agtk"):
        die("the repository uses agentic-toolkit and agtk is not installed, so its review notes cannot be read")
    # A note a remote stack carries is read through the lockfile, from the source
    # cache alone. A repository may leave its lockfile out of git.
    if stacked:
        if not os.path.exists(os.path.join(root, "lock.yaml")):
            run(["agtk", "lock"], cwd=CODE)
        run(["agtk", "fetch"], cwd=CODE)
    r = call(["agtk", "code-review", "notes"], CODE)
    if r.returncode != 0:
        die("agtk could not print the review notes; `agtk update` if the command is unknown to it: " + r.stderr.strip())
    sys.stderr.write(r.stderr)
    return r.stdout


def add_worktree(checkout, path, commit):
    """Adds a worktree that holds every file, also when the checkout holds only some of its own."""
    git(checkout, "worktree", "add", "-q", "--detach", path, commit)
    if call(["git", "config", "core.sparseCheckout"], path).stdout.strip() == "true":
        git(path, "sparse-checkout", "disable")


def add_code(checkout, commit):
    if subprocess.run(["git", "cat-file", "-e", commit + "^{commit}"], cwd=checkout, capture_output=True).returncode:
        git(checkout, "fetch", "-q", "origin", commit)
    add_worktree(checkout, CODE, commit)


def check_plan(p, checkout):
    """Refuses a plan that must not run here, one just written and one fetched alike."""
    need(p, ["repo", "tracker", "publish", "commit", "branch", "title"], "plan")
    for k in ("repo", "tracker", "publish"):
        if not REPO.fullmatch(p[k]):
            die(f'plan: "{k}" must be owner/name')
    if origin_repo(checkout).lower() != p["repo"].lower():
        die(f"the plan reviews {p['repo']}, which is not the origin of {checkout}")
    check_units(p.get("units"), "plan", set())
    for label in p.get("labels", []):
        need(label, ["name", "when"], "plan label")
    if not re.fullmatch(BRANCH, p["branch"]):
        die('plan: "branch" may hold letters, digits and ._/- only')
    tracker = gh("GET", f"repos/{p['tracker']}")
    if p["branch"] == tracker["default_branch"]:
        die(f"{p['branch']} is the default branch of {p['tracker']}; the state needs a branch of its own")
    # The branch holds unverified security findings, and the tracker the verified ones.
    # An internal repository is open to a whole enterprise.
    if tracker["visibility"] != "private" and not p.get("public_disclosure"):
        die(f"{p['tracker']} is {tracker['visibility']}, so security findings would be too; name a private \"tracker\", "
            'or set "public_disclosure" to true if the user accepts that')
    # Every issue quotes the code. Nothing in a plan waives this, since a fetched one may not be the user's.
    order = ["private", "internal", "public"]
    own = gh("GET", f"repos/{p['repo']}")["visibility"]
    for repo in (p["tracker"], p["publish"]):
        seen = gh("GET", f"repos/{repo}")["visibility"]
        if order.index(seen) > order.index(own):
            die(f"{p['repo']} is {own} and {repo} is {seen}, so issues there would publish its code")


@functools.cache
def can_push(repo):
    """Whether the user can push to repo. GitHub tells nobody else who can write there."""
    return gh("GET", f"repos/{repo}")["permissions"]["push"]


@functools.cache
def can_write(repo, login):
    if login == gh("GET", "user")["login"]:
        return True
    if not can_push(repo):
        return False
    access = gh("GET", f"repos/{repo}/collaborators/{urllib.parse.quote(login)}/permission")
    return access["permission"] in ("admin", "write") and access.get("role_name") not in ("triage", "read", "none")


def check_tracker(tracker, checkout, trusted):
    """Refuses a tracker whose writers may be people the reviewed repository does not trust.

    The state on it decides what runs here and what is published as the user, and no check of its content
    tells a verdict a review wrote from one somebody pushed. So who can write there is what has to be right:
    those of the reviewed repository, those the user let into their own, or the ones the user vouches for."""
    owner = tracker.split("/")[0].lower()
    if trusted or tracker.lower() == origin_repo(checkout).lower() or owner == gh("GET", "user")["login"].lower():
        return
    die(f"everybody who can write to {tracker} could run code here through this review and publish as the user; "
        "pass --trust-tracker once the user confirms they trust them all with that")


def check_author(tracker, issue):
    """Refuses a control issue that somebody without write access opened.

    It names the state this machine fetches."""
    login = issue["user"]["login"]
    if not can_write(tracker, login):
        die(f"{login} opened {tracker}#{issue['number']} and cannot write to {tracker}, so its review is not trusted")


def check_commit(p):
    """Refuses a commit no branch of the reviewed repository holds: every issue links to it there, and
    another checkout fetches it from there."""
    base = f"repos/{p['repo']}"
    first = gh("GET", base)["default_branch"]
    # Branches only: a commit that nothing but a tag reaches is refused too.
    for branch in dict.fromkeys([first, *(b["name"] for b in gh_list(base + "/branches?per_page=100"))]):
        r = call(["gh", "api", f"{base}/compare/{urllib.parse.quote(branch, safe='')}...{p['commit']}?per_page=1"])
        if r.returncode == 0 and json.loads(r.stdout)["status"] in ("behind", "identical"):
            return
    die(f"no branch of {p['repo']} on GitHub holds {p['commit']}; push it to one first")


def place(tracker, branch):
    """The work directory of a review, unless -C named one."""
    if not WORK:
        cache = os.environ.get("XDG_CACHE_HOME") or os.path.expanduser("~/.cache")
        use(os.path.join(cache, "repo-code-review", f"{tracker}/{branch}".replace("/", "-")))


def cmd_init(path, checkout):
    p = load(path)
    need(p, ["repo"], "plan")
    p.setdefault("tracker", p["repo"])
    p.setdefault("publish", p["tracker"])
    p.setdefault("labels", [])
    check_plan(p, checkout)
    place(p["tracker"], p["branch"])
    if os.path.exists(WORK):
        die(f"{WORK} exists; use `open` to resume, or another directory")
    check_identity(checkout)
    p["commit"] = git(checkout, "rev-parse", "--verify", p["commit"] + "^{commit}")
    check_commit(p)
    url = remote_url(checkout, p["tracker"])
    if git(checkout, "ls-remote", url, "refs/heads/" + p["branch"]):
        die(f"the branch {p['branch']} exists on {p['tracker']}; use `open` to resume that review, or another name")
    os.makedirs(WORK, mode=0o700)  # unverified security findings, and code that may be private
    mine = ""
    try:
        add_code(checkout, p["commit"])
        notes = read_notes()
        tree = run(["git", "mktree"], cwd=checkout, stdin="").strip()
        root = git(checkout, "commit-tree", tree, "-m", "chore(code-review): start checkpoint branch")
        add_worktree(checkout, STATE, root)
        dump(os.path.join(STATE, "plan.json"), p)
        with open(os.path.join(STATE, "notes.md"), "w", encoding="utf-8") as f:
            f.write(notes)
        # The branch goes first: a control issue names a branch that exists.
        commit_state("plan")
        mine = git(STATE, "rev-parse", "HEAD")
        checkpoint("plan")
        issue = gh("POST", f"repos/{p['tracker']}/issues",
                   {"title": p["title"], "body": control_body(), "labels": ["code-review"]})
    except BaseException:
        # Without a control issue there is nothing to open, so a second init must find nothing in its way.
        shutil.rmtree(WORK)
        git(checkout, "worktree", "prune")
        # The lease: another review may have taken the name since, and its branch is not ours to delete.
        ref = "refs/heads/" + p["branch"]
        if mine and call(["git", "push", "-q", f"--force-with-lease={ref}:{mine}", url, ":" + ref], checkout).returncode:
            print(f"review.py: {p['tracker']} may hold the branch {p['branch']}, left by this run or taken by another review; "
                  "look for its control issue, or start again with another branch name", file=sys.stderr)
        raise
    p["control"] = issue["number"]
    dump(os.path.join(STATE, "plan.json"), p)
    checkpoint("control issue")
    sync_control()
    print(f"work directory: {WORK}")
    print(f"started {p['tracker']}#{p['control']}")
    print(f"review notes: {len(notes.splitlines())} lines")


def check_fetched(tracker, number, branch, checkout):
    """The plan in state/, once it is known to be this review's and fit to run."""
    p = plan()
    if (p.get("tracker"), p.get("control", number), p.get("branch")) != (tracker, number, branch):
        die(f"{STATE} holds the state of another review")
    check_plan(p, checkout)
    if not re.fullmatch(r"[0-9a-f]{40}", p["commit"]):
        die(f"plan: {p['commit']} is not a commit id")
    check_units(extras() or [], "extras.json", {u["id"] for u in p["units"]})
    return p


def cmd_open(ref, checkout, trusted):
    m = REF.fullmatch(ref) or die("name the control issue as owner/repo#N")
    tracker, number = m[1], int(m[2])
    check_tracker(tracker, checkout, trusted)
    issue = gh("GET", f"repos/{tracker}/issues/{number}")
    marker = CONTROL_MARKER.match(issue["body"] or "")
    if not marker:
        die(f"{ref} is not the control issue of a repository code review")
    check_author(tracker, issue)
    check_identity(checkout)
    branch, sha = marker[1], marker[2]
    place(tracker, branch)
    url = remote_url(checkout, tracker)
    fetched = not os.path.exists(STATE)
    if fetched:
        # A deleted branch is recovered from the commit the issue records:
        # GitHub keeps serving a commit no branch reaches.
        gone = not git(checkout, "ls-remote", url, "refs/heads/" + branch)
        git(checkout, "worktree", "prune")
        git(checkout, "fetch", "-q", url, sha if gone else "refs/heads/" + branch)
        if gone:
            print(f"the branch {branch} was gone; restoring it from {sha[:12]}")
    created, coded = not os.path.exists(WORK), not os.path.exists(CODE)
    os.makedirs(WORK, mode=0o700, exist_ok=True)
    try:
        if fetched:
            add_worktree(checkout, STATE, "FETCH_HEAD")
            git(STATE, "update-ref", PUSHED, "HEAD")
        p = check_fetched(tracker, number, branch, checkout)
        if coded:
            add_code(checkout, p["commit"])
    except BaseException:
        # State this run fetched and refused must not be there for the next command to use.
        if fetched:
            for path in [WORK] if created else [STATE] + [CODE] * coded:
                shutil.rmtree(path, ignore_errors=True)
            git(checkout, "worktree", "prune")
        raise
    p["control"] = number
    dump(os.path.join(STATE, "plan.json"), p)
    checkpoint("plan")
    sync_control()
    print(f"work directory: {WORK}")
    print(f"findings that are not security are filed in {p['publish']}")
    cmd_status()


# --- the control issue ---------------------------------------------------

def control_body():
    p = plan()
    sha = git(STATE, "rev-parse", "HEAD")
    all_done = is_done("review")
    out = [f"<!-- repo-code-review branch={p['branch']} state={sha} -->",
           f"Control issue for a code review of `{p['repo']}` at commit `{p['commit'][:12]}`. "
           "Each verified finding is its own issue, labelled `code-review`.",
           "", f"**Status:** {'complete' if all_done else 'in progress'}", "", "## How it runs", "",
           "The review is split into units, run one after another. A reviewer reads the unit's scope and reports "
           "findings, a second reviewer tries to refute each one, and only the confirmed ones are filed. A completeness "
           "pass then looks for what the units missed and may add more.", "",
           f"Every step is saved to the branch `{p['branch']}` as it finishes. That branch is the state of the review "
           "and is never merged; this description is written from it, so an edit here is overwritten."]
    if p.get("decisions"):
        out += ["", "## Decisions", ""] + [f"- {d}" for d in p["decisions"]]
    security = [(v, f) for v, f in filed_issues() if v["category"] == "security"]
    if security:
        out += ["", "## Security findings, the riskiest first", "",
                "The score is likelihood × consequence, out of 25. Fix them in this order.", "",
                "| Risk | Severity | Issue |", "|---|---|---|"]
        out += [f"| {score(v)} | {v['severity']} | {issue_ref(f)} {cell(v['title'])} |" for v, f in security]
    out += ["", "## Progress"]
    group = None
    for u in units():
        if u["group"] != group:
            group = u["group"]
            out += ["", f"**{group}**", ""]
        fs = findings(u["id"])
        state = ""
        if fs is not None and not is_done(u["id"]):
            state = f" — reviewed, {len(numbered('verdicts', u['id']))} of {len(fs)} findings verified"
        out.append(f"- [{'x' if is_done(u['id']) else ' '}] `{u['id']}` {u['paths']}{state}")
    out += ["", f"- [{'x' if all_done else ' '}] completeness pass and summary", "", "## Resuming", "",
            "Any session on a checkout of the repository can continue from here, whatever happened to the one that "
            "started it:", "", f"> /repo-code-review {p['tracker']}#{p.get('control', 'N')}"]
    return "\n".join(out)[:BODY_LIMIT]


def sync_control():
    p = plan()
    gh("PATCH", f"repos/{p['tracker']}/issues/{p['control']}", {"body": control_body()})


# --- one unit ------------------------------------------------------------

def cmd_status():
    print(json.dumps({
        "total": len(units()),
        "models": plan().get("models", {}),
        "units": [{"id": u["id"], "n": -1 if findings(u["id"]) is None else len(findings(u["id"])),
                   "verified": sorted(numbered("verdicts", u["id"])), "done": is_done(u["id"])} for u in units()],
        "completeness_ran": extras() is not None,
        "finished": is_done("review"),
    }))


def cmd_unit(uid):
    u = unit(uid)
    lenses = load(os.path.join(HERE, "lenses.json"))
    print(f"Unit: {uid}\nScope: {u['paths']}\n")
    for lens in u.get("lenses", []):
        print(f"Lens {lens}: {lenses[lens]}\n")
    if u.get("focus"):
        print(f"Focus: {u['focus']}\n")


def cmd_finding(uid, n):
    fs = findings(uid) or []
    if not 1 <= int(n) <= len(fs):
        die(f"no finding {n} in unit {uid}")
    print(json.dumps(fs[int(n) - 1], indent=1, ensure_ascii=False))


def cmd_save(path):
    path = os.path.abspath(path)
    rel = os.path.relpath(path, DRAFT)
    try:
        value = load(path)
    except (OSError, ValueError) as e:
        die(f"{rel}: not readable JSON: {e}")
    parts = rel.split(os.sep)
    if parts[0] == "findings" and len(parts) == 2:
        unit(parts[1][:-5])
        if not isinstance(value.get("findings"), list):
            die(f'{rel}: "findings" must be a list')
        for i, f in enumerate(value["findings"], 1):
            where = f"{rel} finding {i}"
            need(f, ["title", "description", "evidence"], where)
            one_of(f, "category", CATEGORIES, where)
            one_of(f, "severity", SEVERITIES, where)
            check_locations(f, where)
    elif parts[0] == "verdicts" and len(parts) == 3:
        n = int(parts[2][:-5])
        if not 1 <= n <= len(findings(parts[1]) or []):
            die(f"{rel}: no such finding")
        need(value, ["reason"], rel)
        one_of(value, "verdict", VERDICTS, rel)
        if value["verdict"] == "confirmed":
            need(value, ["title", "summary", "evidence", "impact", "direction"], rel)
            one_of(value, "category", CATEGORIES, rel)
            if value["category"] == "security":
                check_risk(value, rel)
            else:
                value.pop("risk", None)
            one_of(value, "severity", SEVERITIES, rel)
            one_of(value, "issue_type", TYPES, rel)
            check_locations(value, rel)
            allowed = [x["name"] for x in plan()["labels"]]
            for label in value.get("labels", []):
                if label not in allowed:
                    die(f"{rel}: label {label} is not one of {allowed}")
        check_footer(value, rel)
    elif parts[0] == "filed" and len(parts) == 3:
        pending(parts[1], int(parts[2][:-5]))
        need(value, ["existing", "skipped"], rel)
        # "created" is the helper's own word: it alone creates issues.
        if set(value) != {"existing", "skipped"} or not REF.fullmatch(value["existing"]):
            die(f'{rel}: holds only "existing", as owner/repo#N, and "skipped", the reason')
        check_existing(value["existing"], is_private(parts[1], int(parts[2][:-5])), rel)
        check_footer(value, rel)
    elif rel == "extras.json":
        check_units(value.get("units"), rel, {u["id"] for u in plan()["units"]})
    else:
        die(f"{path} is not a findings, verdict, filed or extras draft under {DRAFT}")
    checkpoint(rel, rel, value)
    print("saved " + rel)


def is_private(uid, n):
    """Whether either reviewer called finding n security: a finding cannot be unpublished."""
    return "security" in (numbered("verdicts", uid)[n]["category"], findings(uid)[n - 1]["category"])


def check_existing(ref, security, where):
    """Refuses to drop a finding for an issue that does not cover it.

    Anybody can open an issue on a public repository, and one that reads like a
    weakness would keep it from being filed, so a security finding is only
    covered by an issue of the tracker whose author can write there."""
    p, m = plan(), REF.fullmatch(ref)
    if m[1] not in (p["tracker"], p["publish"], p["repo"]):
        die(f"{where}: {m[1]} is not a repository of this review")
    issue = gh("GET", f"repos/{m[1]}/issues/{m[2]}")
    if "pull_request" in issue or issue["state"] != "open":
        die(f"{where}: {ref} is not an open issue")
    if security and (m[1] != p["tracker"] or not can_write(m[1], issue["user"]["login"])):
        die(f"{where}: a security finding is covered only by an issue in {p['tracker']} whose author can write there; file it")


def to_file(uid):
    filed = numbered("filed", uid)
    return {n: v for n, v in sorted(numbered("verdicts", uid).items())
            if v["verdict"] == "confirmed" and n not in filed}


def cmd_drafts(uid):
    # Security first: a public duplicate must not go out before the private one it repeats.
    drafts = sorted(to_file(uid).items(), key=lambda x: (not is_private(uid, x[0]), x[0]))
    print(json.dumps([{"n": n, "security": is_private(uid, n), "title": v["title"], "locations": v["locations"], "summary": v["summary"]}
                      for n, v in drafts], indent=1, ensure_ascii=False))


def is_trusted(repo, issue):
    """Whether the author of an issue can write to its repository.

    The agent that reads issues sees unpublished security findings and holds the user's credentials, and on a
    public repository anybody can write what it reads. So nobody else's text is printed."""
    return (issue["author_association"] in ("OWNER", "MEMBER", "COLLABORATOR")
            and can_write(repo, issue["user"]["login"]))


def cmd_issue(ref):
    m, p = REF.fullmatch(ref) or die("name the issue as owner/repo#N"), plan()
    if m[1] not in (p["tracker"], p["publish"], p["repo"]):
        die(f"{m[1]} is not a repository of this review")
    issue = gh("GET", f"repos/{m[1]}/issues/{m[2]}")
    if not is_trusted(m[1], issue):
        die(f"the author of {ref} cannot write to {m[1]}")
    print(f"{ref} {issue['title']}\n\n{issue['body'] or ''}")


def cmd_issues():
    p = plan()
    print(f"tracker: {p['tracker']}")
    for repo in dict.fromkeys([p["tracker"], p["publish"], p["repo"]]):
        if not can_push(repo):
            print(f"{repo}: only the user's own issues, since GitHub does not say who else can write there")
        for i in gh_list(f"repos/{repo}/issues?state=open&per_page=100"):
            if "pull_request" in i or (repo == p["tracker"] and i["number"] == p["control"]) or not is_trusted(repo, i):
                continue
            labels = [x["name"] for x in i["labels"]]
            print(f"{repo}#{i['number']} [{', '.join(labels)}] {i['title']}")


def issue_marker(uid, n, v):
    """Names the finding by what it says: its place in the plan can come to hold another one."""
    p = plan()
    # The tracker goes into the digest alone, because a public issue does not name a private one.
    said = json.dumps([p["tracker"], p["control"], v], sort_keys=True)
    return f"<!-- repo-code-review {p['branch']} {uid} {n} {hashlib.sha256(said.encode()).hexdigest()[:16]} -->"


def risk_section(v):
    risk = v.get("risk")
    if not risk:
        return []
    return ["## Risk", "", f"**{score(v)} of 25, {v['severity']}**: likelihood {risk['likelihood']} × consequence "
            f"{risk['consequence']}.", "", "| | Rating | Why |", "|---|---|---|",
            f"| Likelihood of an attack | {risk['likelihood']} of 5 | {cell(risk['likelihood_reason'])} |",
            f"| Consequence | {risk['consequence']} of 5 | {cell(risk['consequence_reason'])} |", "",
            f"**Who can exploit it:** {risk['attacker']}", ""]


def cell(text):
    return " ".join(text.split()).replace("|", "\\|")


def issue_body(uid, n, v, repo):
    p = plan()
    where = []
    for loc in v["locations"]:
        m = LOCATION.fullmatch(loc)
        line = f"#L{m['from']}" if m["from"] else ""
        line += f"-L{m['to']}" if m["to"] else ""
        url = f"https://github.com/{p['repo']}/blob/{p['commit']}/{urllib.parse.quote(m['path'])}{line}"
        where.append(f"- [`{loc}`]({url})")
    # The marker opens the body, so one quoted inside the text is never read as it.
    # An issue filed elsewhere does not name the tracker, which may be private.
    footer = ["", "---", f"Part of the code review in #{p['control']}."] if repo == p["tracker"] else []
    return "\n".join([issue_marker(uid, n, v), "## Summary", "", v["summary"], "", *risk_section(v), "## Where", "", *where, "",
                      "## Evidence", "", v["evidence"], "", "## Impact", "", v["impact"], "",
                      "## Suggested direction", "", v["direction"], *footer])[:BODY_LIMIT]


def record(uid, n, value):
    checkpoint(f"{uid} finding {n}", os.path.join("filed", uid, f"{n}.json"), value)


def pending(uid, n):
    v = to_file(uid).get(n)
    return v or die(f"finding {n} of {uid} is not a confirmed finding waiting to be filed")


def cmd_file(uid, n):
    n = int(n)
    v, p = pending(uid, n), plan()
    repo = p["tracker"] if is_private(uid, n) else p["publish"]
    # A run cut off between creating the issue and recording it finds the issue here. GitHub drops the labels
    # of an author who cannot write to the repository, so the user's own issues are searched as well.
    mine = "creator=" + urllib.parse.quote(gh("GET", "user")["login"])
    # Nothing this review filed is older than its control issue.
    since = gh("GET", f"repos/{p['tracker']}/issues/{p['control']}")["created_at"]
    number = next((i["number"] for by in ("labels=code-review", mine)
                   for i in gh_list(f"repos/{repo}/issues?state=all&{by}&since={since}&per_page=100")
                   if (i["body"] or "").startswith(issue_marker(uid, n, v))), None)
    if number is None:
        labels = ["code-review", "severity:" + v["severity"], v["category"], *v.get("labels", [])]
        if v.get("risk"):
            labels.append(f"risk:{score(v):02}")
        # A tracker of its own may serve the reviews of several repositories.
        if repo != p["repo"]:
            labels.append(f"repo:{p['repo']}"[:50])  # the longest label GitHub takes
        payload = {"title": v["title"], "body": issue_body(uid, n, v, repo), "labels": list(dict.fromkeys(labels))}
        # Issue types exist in organizations only, each choosing its own.
        if repo in p.get("issue_types", []):
            payload["type"] = v["issue_type"]
        number = gh("POST", f"repos/{repo}/issues", payload)["number"]
    record(uid, n, {"created": number, "repo": repo})
    print(f"filed {repo}#{number}")


def cmd_done(uid):
    unit(uid)
    fs, verdicts, filed = findings(uid), numbered("verdicts", uid), numbered("filed", uid)
    if fs is None:
        die(f"unit {uid} is not reviewed")
    created, skipped, rejected = [], [], []
    for n in range(1, len(fs) + 1):
        v, f = verdicts.get(n), filed.get(n)
        if v is None:
            die(f"finding {n} of {uid} has no verdict")
        if v["verdict"] != "confirmed":
            rejected.append(f"- {fs[n - 1]['title']} — **{v['verdict']}**: {v['reason']}")
        elif f is None:
            die(f"finding {n} of {uid} is confirmed and not filed")
        elif "created" in f:
            created.append(f"- {issue_ref(f)} {v['title']}")
        else:
            skipped.append(f"- {v['title']} — {f['existing']}: {f['skipped']}")
    if not is_done(uid):
        body = [f"### Unit `{uid}`", "", f"{len(fs)} reported, {len(created)} filed, {len(skipped)} already tracked, "
                f"{len(rejected)} not confirmed."]
        for name, lines in (("Filed", created), ("Already tracked", skipped), ("Not confirmed", rejected)):
            if lines:
                body += ["", f"**{name}**", *lines]
        p = plan()
        gh("POST", f"repos/{p['tracker']}/issues/{p['control']}/comments", {"body": "\n".join(body)[:BODY_LIMIT]})
        dump(os.path.join(STATE, "done", uid + ".json"), {"unit": uid})
    # Outside the block: a run whose push failed left the record here, and the next one has to push it.
    checkpoint(uid + " done")
    sync_control()
    print("done " + uid)


def cmd_finish():
    left = [u["id"] for u in units() if not is_done(u["id"])]
    if left or extras() is None:
        die("not finished: " + (", ".join(left) or "the completeness pass has not run"))
    rows = filed_issues()
    if not is_done("review"):
        out = ["## Review complete", "", f"{len(rows)} issues filed.", "", "| Severity | Issues |", "|---|---|"]
        out += [f"| {s} | {sum(v['severity'] == s for v, _ in rows)} |" for s in SEVERITIES]
        out += ["", "| Category | Issues |", "|---|---|"]
        out += [f"| {c} | {sum(v['category'] == c for v, _ in rows)} |" for c in CATEGORIES]
        for s in SEVERITIES:
            mine = [f"- {issue_ref(f)} {v['title']}" for v, f in rows if v["severity"] == s]
            if mine:
                out += ["", f"### {s}", "", *mine]
        p = plan()
        gh("POST", f"repos/{p['tracker']}/issues/{p['control']}/comments", {"body": "\n".join(out)[:BODY_LIMIT]})
        dump(os.path.join(STATE, "done", "review.json"), {"issues": len(rows)})
    checkpoint("review done")
    sync_control()
    print(f"finished: {len(rows)} issues")


def main():
    args = sys.argv[1:]
    if args[:1] == ["-C"] and len(args) > 1:
        use(args[1])
        args = args[2:]
    if not args:
        die(__doc__)
    cmd, rest = args[0], args[1:]
    if cmd in ("init", "open"):
        trusted = cmd == "open" and rest[3:] == ["--trust-tracker"]
        if len(rest) != 3 + trusted or rest[1] != "--checkout":
            die(__doc__)
        checkout = os.path.abspath(rest[2])
        return cmd_init(rest[0], checkout) if cmd == "init" else cmd_open(rest[0], checkout, trusted)
    if not WORK:
        die(f"{cmd} needs -C <workdir>")
    if not os.path.isdir(STATE):
        die(f"{WORK} holds no review; run `init` or `open` first")
    if cmd == "notes":
        with open(os.path.join(STATE, "notes.md"), encoding="utf-8") as f:
            return print(f.read() or "This repository has no review notes.")
    if cmd == "labels":
        return print(json.dumps(plan()["labels"], indent=1, ensure_ascii=False))
    commands = {"status": (cmd_status, 0), "unit": (cmd_unit, 1), "finding": (cmd_finding, 2), "save": (cmd_save, 1),
                "drafts": (cmd_drafts, 1), "issues": (cmd_issues, 0), "issue": (cmd_issue, 1), "file": (cmd_file, 2), "done": (cmd_done, 1),
                "finish": (cmd_finish, 0)}
    if cmd not in commands or len(rest) != commands[cmd][1]:
        die(__doc__)
    commands[cmd][0](*rest)


if __name__ == "__main__":
    main()
