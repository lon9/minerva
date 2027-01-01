"""The credentials.json lock: between processes, and after an owner that died."""

import asyncio
import json
import subprocess
import sys
import threading
import time
from collections.abc import Iterator
from concurrent.futures import ThreadPoolExecutor
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import parse_qs

import pytest
from connectrpc.errors import ConnectError

from minerva_paas.auth import Credentials, Resolver, Store
from minerva_paas.auth.filelock import LOCK_SUFFIX, file_lock, retry_while_open


class RotatingEndpoint(ThreadingHTTPServer):
    """Behaves like Hydra: every refresh rotates the token, and a used one revokes the whole login."""

    def __init__(self) -> None:
        super().__init__(("127.0.0.1", 0), _Handler)
        self.lock = threading.Lock()
        self.current, self.refreshes, self.revoked = "refresh-0", 0, False


class _Handler(BaseHTTPRequestHandler):
    server: RotatingEndpoint

    def do_POST(self) -> None:
        form = parse_qs(self.rfile.read(int(self.headers["Content-Length"])).decode())
        s = self.server
        with s.lock:
            time.sleep(0.05)
            if s.revoked or form["refresh_token"][0] != s.current:
                s.revoked = True
                status, body = 400, {"error": "invalid_grant"}
            else:
                s.refreshes += 1
                s.current = f"refresh-{s.refreshes}"
                status = 200
                body = {
                    "access_token": f"access-{s.refreshes}",
                    "refresh_token": s.current,
                    "expires_in": "600",
                }
        payload = json.dumps(body).replace('"600"', "600").encode()
        self.send_response(status)
        self.send_header("Content-Length", str(len(payload)))
        self.end_headers()
        self.wfile.write(payload)

    def log_message(self, format: str, *args: object) -> None:
        pass


@pytest.fixture
def endpoint() -> Iterator[RotatingEndpoint]:
    server = RotatingEndpoint()
    threading.Thread(target=server.serve_forever, daemon=True).start()
    yield server
    server.shutdown()
    server.server_close()


REFRESH = """
import asyncio, sys
from minerva_paas.auth import Resolver, Store
print(asyncio.run(Resolver(store=Store(sys.argv[1]), profile="p", token_url=sys.argv[2], env={}).token()))
"""


def test_separate_processes_refresh_once(tmp_path: Path, endpoint: RotatingEndpoint) -> None:
    path = tmp_path / "credentials.json"
    Store(path).save("p", Credentials(refresh_token="refresh-0"))
    url = f"http://127.0.0.1:{endpoint.server_port}/token"

    processes = [
        subprocess.Popen(
            [sys.executable, "-c", REFRESH, str(path), url],
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
        )
        for _ in range(6)
    ]
    results = [p.communicate(timeout=60) for p in processes]

    assert [out.strip() for out, _ in results] == ["access-1"] * 6, results
    assert (endpoint.refreshes, endpoint.revoked) == (1, False)


def test_concurrent_writers_keep_each_others_profiles(tmp_path: Path) -> None:
    path = tmp_path / "credentials.json"

    with ThreadPoolExecutor(10) as pool:
        list(pool.map(lambda i: Store(path).save(f"p{i}", Credentials(refresh_token="r")), range(10)))

    assert len(json.loads(path.read_text())) == 10
    assert [p.name for p in tmp_path.iterdir()] == ["credentials.json"]


def test_a_lock_whose_owner_died_is_taken_over_once_stale(tmp_path: Path) -> None:
    lock = tmp_path / "lock"
    lock.write_text("dead")
    start = time.monotonic()

    with file_lock(lock, stale=0.2):
        waited = time.monotonic() - start

    assert waited >= 0.2
    assert list(tmp_path.iterdir()) == []


def test_a_live_owner_is_waited_for_however_long_it_takes(tmp_path: Path) -> None:
    lock = tmp_path / "lock"

    with file_lock(lock, stale=0.2), pytest.raises(ConnectError), file_lock(lock, stale=0.2, wait_timeout=1):
        pass


def test_releasing_leaves_a_lock_that_someone_else_took(tmp_path: Path) -> None:
    lock = tmp_path / "lock"

    with file_lock(lock):
        lock.write_text("someone else")

    assert lock.read_text() == "someone else"


async def test_a_cancelled_refresh_does_not_keep_the_lock(tmp_path: Path) -> None:
    path = tmp_path / "credentials.json"
    Store(path).save("p", Credentials(refresh_token="r"))
    lock = tmp_path / ("credentials.json" + LOCK_SUFFIX)
    lock.write_text("another process")
    resolver = Resolver(store=Store(path), profile="p", token_url="http://127.0.0.1:1/", env={})
    refresh = asyncio.ensure_future(resolver._refresh(Store(path), "p"))  # noqa: SLF001
    await asyncio.sleep(0.2)

    refresh.cancel()
    with pytest.raises(asyncio.CancelledError):
        await refresh
    lock.unlink()
    await asyncio.sleep(0.2)

    assert not lock.exists()


def test_windows_waits_for_other_processes_to_close_a_file() -> None:
    errors: list[OSError] = [PermissionError(), PermissionError()]

    def replace() -> str:
        if errors:
            raise errors.pop()
        return "done"

    assert retry_while_open(replace, windows=True) == "done"

    errors.append(PermissionError())
    with pytest.raises(PermissionError):
        retry_while_open(replace, windows=False)
