"""Measurement-only stdio MCP server in front of the Kind mcp-adapter.

usage: relay.py TOKENFILE CALLSFILE

It relays every message, elicitation included, adds the access token (renewing
it, since one lasts 10 minutes and a run can be longer) and records each tool
call with its arguments and result.
"""

import json
import sys
import threading
import time
import urllib.error
import urllib.request
from typing import Any, Iterator

import kind

# Results are kept to judge the run; the largest (a log query) fits well inside.
MAX_RESULT_CHARS = 65536
RENEW_AFTER_SECONDS = 480
CALL_TIMEOUT_SECONDS = 300


class Relay:
    def __init__(self, token_file: str, calls_file: str) -> None:
        self.token_file = token_file
        self.calls_file = calls_file
        self.session: str | None = None
        self.token_lock = threading.Lock()
        self.out_lock = threading.Lock()
        self.log_lock = threading.Lock()

    def access_token(self) -> str:
        with self.token_lock:
            with open(self.token_file) as f:
                token = json.load(f)
            if time.time() - token["issued_at"] > RENEW_AFTER_SECONDS:
                token = kind.refresh(token)
                kind.write_token(self.token_file, token)
            return token["access_token"]

    def upstream(self, message: dict[str, Any]) -> Iterator[dict[str, Any]]:
        """POST one message, yielding every message the adapter streams back."""
        headers = {
            "Authorization": "Bearer " + self.access_token(),
            "Content-Type": "application/json",
            "Accept": "application/json, text/event-stream",
            "Host": kind.MCP_HOST,
        }
        if self.session:
            headers["Mcp-Session-Id"] = self.session
        request = urllib.request.Request(kind.MCP_URL, json.dumps(message).encode(), headers)
        with urllib.request.urlopen(request, timeout=CALL_TIMEOUT_SECONDS) as res:
            self.session = res.headers.get("Mcp-Session-Id") or self.session
            if "event-stream" not in res.headers.get("Content-Type", ""):
                body = res.read()
                if body.strip():
                    yield json.loads(body)
                return
            for line in res:
                if line.startswith(b"data:"):
                    yield json.loads(line[5:])

    def emit(self, message: dict[str, Any]) -> None:
        with self.out_lock:
            sys.stdout.write(json.dumps(message, ensure_ascii=False) + "\n")
            sys.stdout.flush()

    def record(self, message: dict[str, Any], text: str, is_error: bool) -> None:
        params = message.get("params") or {}
        entry = {
            "at": time.strftime("%Y-%m-%dT%H:%M:%S"),
            "tool": params.get("name"),
            "arguments": params.get("arguments") or {},
            "text": text[:MAX_RESULT_CHARS],
            "isError": is_error,
        }
        with self.log_lock, open(self.calls_file, "a") as f:
            f.write(json.dumps(entry, ensure_ascii=False) + "\n")

    def handle(self, message: dict[str, Any]) -> None:
        method, ident = message.get("method"), message.get("id")
        try:
            for reply in self.upstream(message):
                # A server request can reuse the id, so match on having no method.
                if method == "tools/call" and reply.get("id") == ident and "method" not in reply:
                    result = reply.get("result") or {}
                    failed = bool(reply.get("error") or result.get("isError"))
                    self.record(message, json.dumps(reply, ensure_ascii=False), failed)
                self.emit(reply)
        except (urllib.error.URLError, OSError, KeyError, ValueError, RuntimeError) as err:
            if method == "tools/call":
                self.record(message, f"relay: {err!r}", True)
            if ident is not None and method:
                self.emit({"jsonrpc": "2.0", "id": ident, "error": {"code": -32603, "message": f"relay: {err}"}})


def main(token_file: str, calls_file: str) -> None:
    relay = Relay(token_file, calls_file)
    for line in sys.stdin:
        incoming = json.loads(line)
        # The session id comes with initialize, so the handshake stays in order.
        if incoming.get("method") in ("initialize", "notifications/initialized"):
            relay.handle(incoming)
        else:
            threading.Thread(target=relay.handle, args=(incoming,), daemon=True).start()


if __name__ == "__main__":
    main(*sys.argv[1:3])
