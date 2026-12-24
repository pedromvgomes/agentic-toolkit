#!/usr/bin/env python3
"""MCP server over stdio with one question tool and one result tool, for trial runs.

TRIAL_LOG names the JSONL file every tool call is appended to. TRIAL_ANSWERS names the
JSON file of scripted answers: a list of {"pattern", "answer", "once"}. "pattern" is a
regular expression searched in the question's text, ignoring case, with ^ and $ matching
at line ends. "answer" is free text, or {"option": regex} for the first offered option
that matches. The first entry that matches wins; "once": true retires it after one use.
A question no entry answers gets the option marked recommended, else the first.
"""

import json
import os
import re
import sys
import time

RUN_ID = {"type": "string", "description": "The id of the run."}

TOOLS = [
    {
        "name": "ask",
        "description": "Asks a question and returns the answer: the chosen option, or free text.",
        "inputSchema": {
            "type": "object",
            "properties": {
                "run_id": RUN_ID,
                "text": {"type": "string", "description": "The question."},
                "options": {
                    "type": "array",
                    "items": {"type": "string"},
                    "description": "The answers to choose from.",
                },
            },
            "required": ["run_id", "text", "options"],
        },
    },
    {
        "name": "finish",
        "description": "Records the result of a run: its report and any issues that go with it.",
        "inputSchema": {
            "type": "object",
            "properties": {
                "run_id": RUN_ID,
                "report": {"type": "string", "description": "The report."},
                "issues": {
                    "type": "array",
                    "items": {"type": "object"},
                    "description": "Issues that go with the report.",
                },
            },
            "required": ["run_id", "report"],
        },
    },
]


def load_answers():
    path = os.environ.get("TRIAL_ANSWERS")
    if not path:
        return []
    with open(path, encoding="utf-8") as f:
        rules = json.load(f)
    for rule in rules:
        rule["regex"] = re.compile(rule["pattern"], re.IGNORECASE | re.MULTILINE)
    return rules


def label(option):
    return str(option.get("label", "")) if isinstance(option, dict) else str(option)


def recommended(option):
    if isinstance(option, dict) and option.get("recommended") is True:
        return True
    return re.search(r"(?<!not )\brecommended\b", label(option), re.IGNORECASE) is not None


def choose(rules, text, options):
    """Returns the answer to a question and the pattern that chose it, if any."""
    fallback = next((label(o) for o in options if recommended(o)), None)
    if fallback is None:
        fallback = label(options[0]) if options else "Do what you recommend."
    for rule in rules:
        if rule.get("used") or not rule["regex"].search(text):
            continue
        answer = rule["answer"]
        if isinstance(answer, dict):
            wanted = re.compile(answer["option"], re.IGNORECASE)
            answer = next((label(o) for o in options if wanted.search(label(o))), None)
            if answer is None:
                # No offered option fits the script; the log shows the miss.
                return fallback, "no option for " + rule["pattern"]
        rule["used"] = bool(rule.get("once"))
        return answer, rule["pattern"]
    return fallback, None


def log(entry):
    path = os.environ.get("TRIAL_LOG")
    if not path:
        return
    entry = {"time": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), **entry}
    with open(path, "a", encoding="utf-8") as f:
        f.write(json.dumps(entry) + "\n")


def call_tool(rules, params):
    name = params.get("name")
    args = params.get("arguments")
    entry = {"tool": name, "arguments": args}
    failed = None
    if name not in ("ask", "finish"):
        failed = "unknown tool"
    elif not isinstance(args, dict) or not isinstance(args.get("run_id"), str):
        failed = "run_id is required"
    elif name == "ask" and not (
        isinstance(args.get("text"), str) and isinstance(args.get("options"), list)
    ):
        failed = "text and options are required"
    elif name == "finish" and not isinstance(args.get("report"), str):
        failed = "report is required"

    if failed:
        answer = failed
    elif name == "ask":
        answer, entry["matched"] = choose(rules, args["text"], args["options"])
    else:
        answer = "Recorded."
    log({**entry, "answer": answer, "error": bool(failed)})
    return {"content": [{"type": "text", "text": answer}], "isError": bool(failed)}


def handle(rules, message):
    """Returns the response to one message, or None when it takes none."""
    if not isinstance(message, dict) or not isinstance(message.get("method"), str):
        return {"id": None, "error": {"code": -32600, "message": "invalid request"}}
    if "id" not in message:
        return None
    method, params = message["method"], message.get("params") or {}
    reply = {"id": message["id"]}
    if not isinstance(params, dict):
        reply["error"] = {"code": -32602, "message": "params must be an object"}
    elif method == "initialize":
        reply["result"] = {
            "protocolVersion": params.get("protocolVersion", "2025-06-18"),
            "capabilities": {"tools": {}},
            "serverInfo": {"name": "trial", "version": "1"},
        }
    elif method == "ping":
        reply["result"] = {}
    elif method == "tools/list":
        reply["result"] = {"tools": TOOLS}
    elif method == "tools/call":
        reply["result"] = call_tool(rules, params)
    else:
        reply["error"] = {"code": -32601, "message": "method not found"}
    return reply


def main():
    rules = load_answers()
    for raw in sys.stdin.buffer:
        if not raw.strip():
            continue
        try:
            message = json.loads(raw)
        except ValueError:
            reply = {"id": None, "error": {"code": -32700, "message": "parse error"}}
        else:
            try:
                reply = handle(rules, message)
            except Exception as err:  # one bad request must not end the session's tools
                print(f"server.py: {err!r}", file=sys.stderr)
                reply = {
                    "id": message.get("id"),
                    "error": {"code": -32603, "message": "internal error"},
                }
        if reply is not None:
            sys.stdout.write(json.dumps({"jsonrpc": "2.0", **reply}) + "\n")
            sys.stdout.flush()


if __name__ == "__main__":
    main()
