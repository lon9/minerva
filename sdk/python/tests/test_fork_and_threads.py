"""One Client used the way servers do: made before a fork, or shared by threads that each call asyncio.run."""

import asyncio
import json
import os
import subprocess
import sys
import threading
from collections.abc import Iterator
from concurrent.futures import ThreadPoolExecutor
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

import pytest

from minerva_paas import Client
from minerva_paas.auth import Resolver, ServiceAccountConfig, ServiceAccountTokenSource, WorkloadIdentity
from minerva_paas.client import TokenSource
from minerva_paas.gen.paas.project.v1.project_pb2 import GetProjectRequest, Project
from minerva_paas.services import ProjectClient

THREADS = 8


class Gateway(ThreadingHTTPServer):
    """The token endpoints and GetProject on one origin. Like the real one, it refuses a projected token
    that was already exchanged."""

    request_queue_size = 64

    def __init__(self) -> None:
        super().__init__(("127.0.0.1", 0), Handler)
        self.exchanged: list[str] = []
        self.url = f"http://127.0.0.1:{self.server_port}"


class Handler(BaseHTTPRequestHandler):
    server: Gateway

    def do_POST(self) -> None:
        body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
        if self.path.endswith("/ExchangeWorkloadIdentityToken"):
            projected = json.loads(body)["projectedToken"]
            self.server.exchanged.append(projected)
            if self.server.exchanged.count(projected) > 1:
                self.answer(401, "application/json", b'{"code":"unauthenticated","message":"jti_known"}')
            else:
                threading.Event().wait(0.2)  # long enough for every thread to ask meanwhile
                self.answer(200, "application/json", b'{"accessToken":"access","expiresInSeconds":"3600"}')
        elif self.path == "/oauth2/token":
            threading.Event().wait(0.2)
            self.answer(200, "application/json", b'{"access_token":"access","expires_in":3600}')
        elif self.headers.get("Authorization") != "Bearer access":
            self.answer(401, "application/json", b'{"code":"unauthenticated","message":"no token"}')
        else:
            self.answer(200, "application/proto", Project(project_id="p1").SerializeToString())

    def answer(self, status: int, content_type: str, data: bytes) -> None:
        self.send_response(status)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def log_message(self, *_: object) -> None:
        pass


@pytest.fixture
def gateway() -> Iterator[Gateway]:
    server = Gateway()
    threading.Thread(target=server.serve_forever, daemon=True).start()
    yield server
    server.shutdown()
    server.server_close()


@pytest.fixture
def token_file(tmp_path: Path) -> Path:
    path = tmp_path / "token"
    path.write_text("projected")
    return path


def get_project(projects: ProjectClient) -> str:
    """What a synchronous request handler does."""
    return asyncio.run(projects.get_project(GetProjectRequest(project_id="p1"))).project_id


def call_from_threads(source: TokenSource, url: str) -> list[str]:
    projects = ProjectClient(Client(url, token_source=source, call_timeout=10))
    start = threading.Barrier(THREADS)

    def request(_: int) -> str:
        start.wait()
        return get_project(projects)

    with ThreadPoolExecutor(THREADS) as pool:
        return list(pool.map(request, range(THREADS)))


# Its own interpreter: once any test has sent a request in this one, no forked child can send another.
FORKING_SERVER = """
import asyncio, os, sys
from minerva_paas import Client
from minerva_paas.auth import WorkloadIdentity
from minerva_paas.gen.paas.project.v1.project_pb2 import GetProjectRequest
from minerva_paas.services import ProjectClient

url, token_file = sys.argv[1:]
projects = ProjectClient(Client(url, token_source=WorkloadIdentity(url, token_file), call_timeout=5))
if child := os.fork():
    sys.exit(os.waitstatus_to_exitcode(os.waitpid(child, 0)[1]))
print(asyncio.run(projects.get_project(GetProjectRequest(project_id="p1"))).project_id)
"""


@pytest.mark.skipif(not hasattr(os, "fork"), reason="needs fork")
def test_client_made_before_a_fork_works_in_the_child(gateway: Gateway, token_file: Path) -> None:
    got = subprocess.run(
        [sys.executable, "-c", FORKING_SERVER, gateway.url, str(token_file)],
        env=os.environ | {"PYTHONPATH": os.pathsep.join(sys.path)},
        capture_output=True,
        text=True,
        timeout=30,
    )
    assert got.stdout == "p1\n", got.stderr


def test_workload_identity_is_shared_by_event_loops(gateway: Gateway, token_file: Path) -> None:
    got = call_from_threads(WorkloadIdentity(gateway.url, token_file), gateway.url)
    assert got == ["p1"] * THREADS
    assert gateway.exchanged == ["projected"]


def test_resolver_exchanges_once_for_event_loops(gateway: Gateway, token_file: Path) -> None:
    source = Resolver(gateway_url=gateway.url, workload_identity_token_path=token_file, env={})
    assert call_from_threads(source, gateway.url) == ["p1"] * THREADS
    assert gateway.exchanged == ["projected"]


def test_service_account_is_shared_by_event_loops(gateway: Gateway) -> None:
    source = ServiceAccountTokenSource(ServiceAccountConfig("id", "secret", f"{gateway.url}/oauth2/token"))
    assert call_from_threads(source, gateway.url) == ["p1"] * THREADS


async def test_a_cancelled_wait_leaves_workload_identity_usable(gateway: Gateway, token_file: Path) -> None:
    source = WorkloadIdentity(gateway.url, token_file)
    first = asyncio.create_task(source.token())
    await asyncio.sleep(0.05)
    waiting = asyncio.create_task(source.token())
    await asyncio.sleep(0.05)
    waiting.cancel()
    with pytest.raises(asyncio.CancelledError):
        await waiting
    assert await first == "access"
    assert await source.token() == "access"
