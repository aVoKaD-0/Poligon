"""Loopback-only HTTP JSON v1 service. Only Runner may execute the requested tools."""
import argparse
from dataclasses import dataclass
import hmac
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import math
import os
from pathlib import Path
import socket
import threading
import time

from jsonschema import Draft202012Validator

from booking import InvalidStep, Session

ROOT = Path(__file__).resolve().parent
MAX_BODY = 256 * 1024
MAX_SESSIONS, MAX_TURNS, TTL = 256, 8, 900
ROUTES = {"/buggy": "buggy", "/fixed": "fixed", "/probe": "probe"}


def schema(name):
    raw = (ROOT / "contracts" / f"agent.{name}.schema.json").read_bytes()
    return Draft202012Validator(json.loads(raw))


REQUEST, RESPONSE = schema("request"), schema("reply")


def unique(pairs):
    result = dict(pairs)
    if len(result) != len(pairs):
        raise ValueError()
    return result


def finite(s):
    v = float(s)
    if not math.isfinite(v):
        raise ValueError()
    return v


def parse(raw):
    obj = json.loads(raw.decode("utf-8"), object_pairs_hook=unique, parse_constant=finite, parse_float=finite)
    json.dumps(obj, ensure_ascii=False).encode()
    if not REQUEST.is_valid(obj) or type(obj["schema_version"]) is not int:
        raise ValueError()
    if not obj["session_id"].strip() or len(obj["session_id"]) > 256:
        raise ValueError()
    return obj


@dataclass
class Entry:
    session: Session | None
    expires: float
    turns: int = 0


class Registry:
    def __init__(self):
        self.items = {}
        self.lock = threading.Lock()

    def handle(self, variant, obj):
        action, sid = obj["action"], obj["session_id"]
        key = variant, sid
        reply = dict(schema_version=1, session_id=sid, action=action)
        with self.lock:
            now = time.monotonic()
            for old in [k for k, v in self.items.items() if v.expires <= now]:
                del self.items[old]
            entry = self.items.get(key)
            if action == "open":
                if entry is None:
                    if len(self.items) >= MAX_SESSIONS:
                        return 429, {"error": "session_limit"}
                    self.items[key] = Entry(Session(variant), now + TTL)
                elif entry.session is None:
                    return 409, {"error": "session_closed"}
            elif entry is None:
                return 404, {"error": "unknown_session"}
            elif action == "close":
                entry.session = None  # drop all booking data, retain a short-lived tombstone
            else:
                if entry.session is None:
                    return 409, {"error": "session_closed"}
                if entry.turns >= MAX_TURNS:
                    return 429, {"error": "turn_limit"}
                try:
                    reply["reply"] = entry.session.exchange(obj["input"])
                except InvalidStep:
                    return 409, {"error": "unexpected_exchange"}
                entry.turns += 1
        if not RESPONSE.is_valid(reply):
            return 500, {"error": "invalid_reply"}
        return 200, reply


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass  # never log user messages, headers or URLs

    def send_json(self, status, data):
        raw = json.dumps(data, ensure_ascii=False, allow_nan=False).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw)))
        self.send_header("Cache-Control", "no-store")
        self.end_headers()
        self.wfile.write(raw)

    def do_GET(self):
        if self.path == "/healthz":
            return self.send_json(200, {"status": "ok"})
        self.send_json(404, {"error": "not_found"})

    def do_POST(self):
        variant = ROUTES.get(self.path)
        if not variant:
            return self.send_json(404, {"error": "not_found"})
        if self.server.token:
            values = self.headers.get_all("Authorization", [])
            if len(values) != 1 or not hmac.compare_digest(values[0].encode(), self.server.token):
                return self.send_json(401, {"error": "unauthorized"})
        if self.headers.get_content_type() != "application/json":
            return self.send_json(415, {"error": "json_required"})
        lengths = self.headers.get_all("Content-Length", [])
        if ("Transfer-Encoding" in self.headers or len(lengths) != 1 or not lengths[0].isascii()
                or not lengths[0].isdecimal() or len(lengths[0]) > 9):
            return self.send_json(400, {"error": "invalid_length"})
        size = int(lengths[0])
        if size > MAX_BODY:
            self.send_json(413, {"error": "request_too_large"})
            # Windows may reset the socket before delivering 413 if input is still queued.
            # Half-close, then discard at most one extra request in small chunks.
            try:
                self.connection.shutdown(socket.SHUT_WR)
                self.connection.settimeout(0.2)
                remaining = min(size, MAX_BODY * 2)
                while remaining:
                    chunk = self.rfile.read(min(remaining, 16384))
                    if not chunk:
                        break
                    remaining -= len(chunk)
            except OSError:
                pass
            return
        try:
            raw = self.rfile.read(size)
            if len(raw) != size:
                raise ValueError()
            request = parse(raw)
        except (ValueError, RecursionError, OverflowError):
            return self.send_json(400, {"error": "invalid_request"})
        self.send_json(*self.server.registry.handle(variant, request))


class AgentServer(ThreadingHTTPServer):
    def __init__(self, port, token=""):
        if token and (not token.isascii() or not token.isprintable() or " " in token):
            raise ValueError("Invalid AGENT_TOKEN")
        self.token = ("Bearer " + token).encode() if token else None
        self.registry = Registry()
        super().__init__(("127.0.0.1", port), Handler)

    def get_request(self):
        sock, address = super().get_request()
        sock.settimeout(5)
        return sock, address


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--port", type=int, default=8097)
    args = parser.parse_args()
    with AgentServer(args.port, os.environ.get("AGENT_TOKEN", "")) as server:
        print(f"Local training agents on http://127.0.0.1:{server.server_port} /buggy /fixed /probe", flush=True)
        try:
            server.serve_forever()
        except KeyboardInterrupt:
            pass
