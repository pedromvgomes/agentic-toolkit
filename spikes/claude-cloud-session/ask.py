"""Stand-in for `agtk-factory ask`: checks a JSON message, then waits for the maintainer's answer.

Usage: python3 ask.py <run id> <file with the JSON message>
Exit code 0: the answer is on stdout. 2: the message is wrong. 75: no answer yet, run it again.
"""
import hashlib, json, os, subprocess, sys, time

BRANCH = "claude/project-thread-kc5aeb"
WAIT_SECONDS = int(os.environ.get("ASK_WAIT", "570"))
HERE = os.path.dirname(os.path.abspath(__file__))


def log(kind, **more):
    row = {"at": time.strftime("%H:%M:%S", time.gmtime()), "kind": kind, **more}
    with open(os.path.join(HERE, "ask.log"), "a") as f:
        f.write(json.dumps(row) + "\n")


def problem(out):
    if not isinstance(out, dict) or out.get("status") not in ("question", "plan"):
        return "status must be question or plan"
    p = out.get("progress")
    if not isinstance(p, dict) or not {"step", "settled", "left_estimate"} <= set(p):
        return "progress needs step, settled and left_estimate"
    if out["status"] == "plan":
        return None if out.get("plan") else "plan is empty"
    q = out.get("question")
    if not isinstance(q, dict) or not q.get("text") or not isinstance(q.get("options"), list):
        return "question needs text and options"
    if not all(isinstance(o, dict) and o.get("label") and o.get("description") for o in q["options"]):
        return "every option needs a label and a description"


def main():
    run, path = sys.argv[1], sys.argv[2]
    try:
        out = json.load(open(path))
        bad = problem(out)
    except (OSError, ValueError) as e:
        bad = "cannot read the message as JSON: %s" % e
    if bad:
        log("refused", why=bad)
        print("Not accepted: " + bad)
        return 2
    state_path = os.path.join(HERE, "ask.json")
    state = json.load(open(state_path)) if os.path.exists(state_path) else {"n": 0, "id": ""}
    key = hashlib.sha1(json.dumps(out.get("question") or out["plan"], sort_keys=True).encode()).hexdigest()
    if key != state["id"]:
        state = {"n": state["n"] + 1, "id": key, "since": time.time()}
        json.dump(state, open(state_path, "w"))
    n, start = state["n"], time.time()
    log("asked", n=n, status=out["status"])
    file = "refs/ask/answers:spikes/claude-cloud-session/answers-%s/%d.txt" % (run, n)
    while True:
        ref = "+refs/heads/%s:refs/ask/answers" % BRANCH
        got = subprocess.run(["git", "fetch", "-q", "origin", ref], capture_output=True, text=True)
        if got.returncode:
            log("fetch failed", why=got.stderr[:120])
        answer = subprocess.run(["git", "show", file], capture_output=True, text=True)
        waited = int(time.time() - state["since"])
        if answer.returncode == 0:
            log("answered", n=n, waited=waited)
            print("The maintainer answered: " + answer.stdout.strip())
            return 0
        if time.time() - start > WAIT_SECONDS:
            log("still waiting", n=n, waited=waited)
            print("No answer yet after %d seconds. Run the same command again." % waited)
            return 75
        time.sleep(min(15, WAIT_SECONDS))


sys.exit(main())
