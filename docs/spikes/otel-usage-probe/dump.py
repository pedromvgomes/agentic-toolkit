#!/usr/bin/env python3
"""Flatten a receiver jsonl into one line per log event / metric datapoint."""
import json, sys

def val(v):
    for k in ("stringValue", "intValue", "doubleValue", "boolValue"):
        if k in v: return v[k]
    return v
def attrs(l): return {a["key"]: val(a["value"]) for a in l or []}

for line in open(sys.argv[1]):
    r = json.loads(line)
    b = r.get("body")
    if not b: print("NONJSON", r["path"], r["ct"], r["len"]); continue
    for rl in b.get("resourceLogs", []):
        res = attrs(rl["resource"].get("attributes"))
        for sl in rl["scopeLogs"]:
            for lr in sl["logRecords"]:
                a = attrs(lr.get("attributes"))
                print("EVENT", a.get("event.name"), json.dumps(a, sort_keys=True), "RES", json.dumps(res, sort_keys=True))
    for rm in b.get("resourceMetrics", []):
        res = attrs(rm["resource"].get("attributes"))
        for sm in rm["scopeMetrics"]:
            for m in sm["metrics"]:
                d = m.get("sum") or m.get("gauge") or {}
                for dp in d.get("dataPoints", []):
                    print("METRIC", m["name"], dp.get("asInt", dp.get("asDouble")), json.dumps(attrs(dp.get("attributes")), sort_keys=True))
