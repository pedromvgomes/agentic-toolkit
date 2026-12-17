#!/usr/bin/env python3
"""Throwaway OTLP receiver on 127.0.0.1. Appends every POST (path, content type, body) to a
jsonl file. JSON bodies are stored parsed; any other encoding is stored base64 and its size.

Usage: receiver.py PORT OUTFILE
"""
import base64, json, sys, time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

port, out = int(sys.argv[1]), sys.argv[2]


class H(BaseHTTPRequestHandler):
    def do_POST(self):
        n = int(self.headers.get("content-length") or 0)
        body = self.rfile.read(n)
        if self.headers.get("content-encoding") == "gzip":
            import gzip
            body = gzip.decompress(body)
        ct = self.headers.get("content-type", "")
        rec = {"t": time.time(), "path": self.path, "ct": ct, "len": len(body)}
        if "json" in ct:
            rec["body"] = json.loads(body)
        else:
            rec["b64"] = base64.b64encode(body).decode()
        with open(out, "a") as f:
            f.write(json.dumps(rec) + "\n")
        self.send_response(200)
        self.send_header("content-type", ct or "application/json")
        self.end_headers()
        self.wfile.write(b"{}")

    def log_message(self, *a):
        pass


ThreadingHTTPServer(("127.0.0.1", port), H).serve_forever()
