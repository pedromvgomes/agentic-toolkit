#!/usr/bin/env python3
import json, sys, time
p = json.load(sys.stdin)
keep = {k: p.get(k) for k in ("hook_event_name", "session_id", "agent_id", "agent_type", "tool_name", "source", "prompt") if k in p}
if p.get("tool_name") == "Skill": keep["tool_input"] = p.get("tool_input")
if "prompt" in keep: keep["prompt"] = str(keep["prompt"])[:40]
keep["t"] = round(time.time() % 1000, 1); keep["keys"] = sorted(p)
open("hooks.log", "a").write(json.dumps(keep) + "\n")
