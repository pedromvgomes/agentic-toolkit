#!/usr/bin/env python3
"""Runs one real `claude -p` in a temporary home against a stub model API and a stub ingest
service, after `agtk monitor init` and a render of the usage stack, and reports whether the
session's first model request reached the ingest as a row. Nothing but `claude` itself and the
built `agtk` runs, and every proxy variable names a dead port so only loopback is reachable.

Usage: python3 -I probe.py
"""
import base64, gzip, hashlib, json, os, shutil, signal, socket, subprocess, sys, tempfile, threading, time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

repo = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", "..", ".."))
lock = threading.Lock()
model_requests, ingested = [], []


class Quiet(BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass

    def body(self):
        raw = self.rfile.read(int(self.headers.get("content-length") or 0))
        return gzip.decompress(raw) if self.headers.get("content-encoding") == "gzip" else raw

    def reply(self, content_type, data, headers=()):
        self.send_response(200)
        for k, v in (("content-type", content_type), ("content-length", str(len(data))), *headers):
            self.send_header(k, v)
        self.end_headers()
        self.wfile.write(data)


class Model(Quiet):
    """Answers every Messages request with one short text turn, under its own request-id."""

    def do_POST(self):
        req = json.loads(self.body() or b"{}")
        if not self.path.startswith("/v1/messages") or "count_tokens" in self.path:
            return self.reply("application/json", b'{"input_tokens":1}')
        with lock:
            rid = "req_stub_%d" % (len(model_requests) + 1)
            model_requests.append(rid)
        usage = {"input_tokens": 11, "output_tokens": 1,
                 "cache_read_input_tokens": 0, "cache_creation_input_tokens": 0}
        msg = {"id": "msg_" + rid, "type": "message", "role": "assistant", "model": req.get("model"),
               "content": [], "stop_reason": None, "stop_sequence": None, "usage": usage}
        if not req.get("stream"):
            msg.update(content=[{"type": "text", "text": "ok"}], stop_reason="end_turn")
            return self.reply("application/json", json.dumps(msg).encode(), [("request-id", rid)])
        events = [
            {"type": "message_start", "message": msg},
            {"type": "content_block_start", "index": 0, "content_block": {"type": "text", "text": ""}},
            {"type": "content_block_delta", "index": 0, "delta": {"type": "text_delta", "text": "ok"}},
            {"type": "content_block_stop", "index": 0},
            {"type": "message_delta", "delta": {"stop_reason": "end_turn", "stop_sequence": None},
             "usage": {"output_tokens": 2}},
            {"type": "message_stop"},
        ]
        sse = "".join("event: %s\ndata: %s\n\n" % (e["type"], json.dumps(e)) for e in events)
        self.reply("text/event-stream", sse.encode(), [("request-id", rid)])


class Ingest(Quiet):
    def do_POST(self):
        rows = json.loads(self.body())["rows"]
        with lock:
            ingested.extend(rows)
        self.reply("application/json", json.dumps({"schema_version": 1, "accepted": len(rows),
                   "rejected": [], "token": {"state": "active", "expires_at": None}}).encode())


def serve(handler):
    srv = ThreadingHTTPServer(("127.0.0.1", 0), handler)
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    return "http://127.0.0.1:%d" % srv.server_address[1]


def free_port():
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def b64(data):
    return base64.urlsafe_b64encode(data).decode().rstrip("=")


def write(path, text):
    os.makedirs(os.path.dirname(path), mode=0o700, exist_ok=True)
    with open(path, "w") as f:
        f.write(text)


tmp = tempfile.mkdtemp(prefix="usage-stack-probe-")
home, project = os.path.join(tmp, "home"), os.path.join(tmp, "project")
agtk = os.path.join(home, ".local", "bin", "agtk")
os.makedirs(project)
subprocess.run(["go", "build", "-o", agtk, "./cmd/agtk"], cwd=os.path.join(repo, "source", "toolkit"), check=True)

body = "agtk_v1.%s.k1.%s" % (b64(serve(Ingest).encode()), b64(os.urandom(32)))
token = body + "." + base64.b32encode(hashlib.sha256(body.encode()).digest()).decode().lower()[:6]
port = free_port()
write(os.path.join(home, ".config", "agentic-toolkit", "config.yaml"),
      "usage:\n  collector_port: %d\nauto_update:\n  enabled: false\n" % port)

dead = "http://127.0.0.1:9"
env = {
    "HOME": home, "PATH": os.path.dirname(agtk) + os.pathsep + os.environ["PATH"],
    "AGTK_USAGE_TOKEN": token,
    "ANTHROPIC_BASE_URL": serve(Model), "ANTHROPIC_API_KEY": "sk-ant-dummy",
    "DISABLE_AUTOUPDATER": "1",
    "HTTP_PROXY": dead, "HTTPS_PROXY": dead, "http_proxy": dead, "https_proxy": dead,
    "NO_PROXY": "127.0.0.1,localhost", "no_proxy": "127.0.0.1,localhost",
}


def run(*argv, **kw):
    p = subprocess.run(argv, cwd=project, env=env, capture_output=True, text=True,
                       stdin=subprocess.DEVNULL, timeout=120, **kw)
    print("$ %s\nexit %d\n%s%s" % (" ".join(argv[:2]).replace(tmp, "$TMP"), p.returncode, p.stdout, p.stderr))
    return p


try:
    run("git", "init", "-q")
    run("git", "remote", "add", "origin", "https://github.com/acme/widget.git")
    run("claude", "--version")
    run(agtk, "monitor", "init")
    run(agtk, "--source", repo, "--stack", "usage", "sync", "--cache", os.path.join(tmp, "cache"))
    run("claude", "-p", "reply with the single word ok")
    deadline = time.time() + 20
    while time.time() < deadline and not (model_requests and any(r["request_id"] == model_requests[0] for r in ingested)):
        time.sleep(0.2)
    run(agtk, "monitor", "status")
finally:
    run(agtk, "monitor", "stop")

print("model requests:", model_requests)
for r in ingested:
    print("row:", {k: r[k] for k in ("request_id", "input_tokens", "output_tokens", "model", "repo",
                                     "project", "monitoring_environment", "harness_version")})
first = bool(model_requests) and any(r["request_id"] == model_requests[0] for r in ingested)
print("first request became a row:", first)
shutil.rmtree(tmp, ignore_errors=True)
sys.exit(0 if first else 1)
