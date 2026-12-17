#!/usr/bin/env python3
"""Compare OTel api_request events with transcript assistant usage, keyed by request_id.

Usage: compare.py RECEIVER_JSONL SESSION_ID [PROJECTS_DIR]
Reads the session transcript and everything under <session id>/subagents/. Transcript
messages are deduplicated by (message.id, requestId), keeping the last record, which is
how streamed partials collapse. Prints counts and per-request differences, never content.
"""
import glob, json, os, sys

jl, sid = sys.argv[1], sys.argv[2]
proj = sys.argv[3] if len(sys.argv) > 3 else os.path.expanduser("~/.claude-personal/projects")
files = glob.glob(f"{proj}/*/{sid}.jsonl") + glob.glob(f"{proj}/*/{sid}/subagents/*.jsonl")

def attrs(l): return {a["key"]: list(a["value"].values())[0] for a in l}
otel = {}
for line in open(jl):
    b = json.loads(line).get("body") or {}
    for rl in b.get("resourceLogs", []):
        for sl in rl["scopeLogs"]:
            for lr in sl["logRecords"]:
                a = attrs(lr["attributes"])
                if a.get("event.name") == "api_request" and a.get("session.id") == sid:
                    otel.setdefault(a["request_id"], []).append(a)

tr = {}
for f in files:
    for line in open(f):
        r = json.loads(line)
        m = r.get("message") or {}
        if r.get("type") == "assistant" and m.get("usage") and r.get("requestId"):
            u = m["usage"]; cc = u.get("cache_creation") or {}
            tr[r["requestId"]] = dict(msg=m.get("id"), model=m.get("model"), side=r.get("isSidechain"),
                in_=u.get("input_tokens", 0), out=u.get("output_tokens", 0),
                cr=u.get("cache_read_input_tokens", 0), cw=u.get("cache_creation_input_tokens", 0))
print(f"otel api_request events: {sum(map(len, otel.values()))}, distinct request_id: {len(otel)}")
print(f"transcript requests: {len(tr)} from {len(files)} files")
print("only in otel:", sorted(set(otel) - set(tr)))
print("only in transcript:", sorted(set(tr) - set(otel)))
tot = dict(otel=[0]*4, tr=[0]*4)
for rid in sorted(set(otel) & set(tr)):
    o = otel[rid][0]; t = tr[rid]
    ov = [int(o["input_tokens"]), int(o["output_tokens"]), int(o["cache_read_tokens"]), int(o["cache_creation_tokens"])]
    tv = [t["in_"], t["out"], t["cr"], t["cw"]]
    tot["otel"] = [a+b for a, b in zip(tot["otel"], ov)]; tot["tr"] = [a+b for a, b in zip(tot["tr"], tv)]
    if ov != tv or len(otel[rid]) > 1: print("DIFF", rid, "otel", ov, "transcript", tv, "dupes", len(otel[rid]))
print("totals [in,out,cache_read,cache_write] otel", tot["otel"], "transcript", tot["tr"])
