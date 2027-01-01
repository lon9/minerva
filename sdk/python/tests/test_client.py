"""Client against a real Connect server (uvicorn), so headers, deadlines and errors go over HTTP."""

import asyncio
from collections.abc import AsyncIterator

import pytest
import uvicorn
from connectrpc.code import Code
from connectrpc.errors import ConnectError
from connectrpc.request import RequestContext

from minerva_paas import Client
from minerva_paas.gen.paas.project.v1.project_connect import (
    ProjectService,
    ProjectServiceASGIApplication,
    ProjectServiceClient,
)
from minerva_paas.gen.paas.project.v1.project_pb2 import GetProjectRequest, Project


class FakeProjects(ProjectService):
    def __init__(self) -> None:
        self.auth: list[str | None] = []
        self.delay = 0.0

    async def get_project(
        self, request: GetProjectRequest, ctx: RequestContext[GetProjectRequest, Project]
    ) -> Project:
        self.auth.append(ctx.request_headers().get("authorization"))
        if self.delay:
            await asyncio.sleep(self.delay)
        if request.project_id == "denied":
            raise ConnectError(Code.UNAUTHENTICATED, "bad token")
        return Project(project_id=request.project_id)


@pytest.fixture
async def server() -> AsyncIterator[tuple[str, FakeProjects]]:
    svc = FakeProjects()
    app = ProjectServiceASGIApplication(svc)
    config = uvicorn.Config(app, host="127.0.0.1", port=0, log_level="error")
    srv = uvicorn.Server(config)
    task = asyncio.create_task(srv.serve())
    while not srv.started:  # noqa: ASYNC110 - uvicorn exposes no startup event
        await asyncio.sleep(0.01)
    port = srv.servers[0].sockets[0].getsockname()[1]
    yield f"127.0.0.1:{port}", svc
    srv.should_exit = True
    await task


class StaticSource:
    def __init__(self, token: str = "", error: Exception | None = None) -> None:
        self._token, self._error = token, error

    async def token(self) -> str:
        if self._error:
            raise self._error
        return self._token


async def test_sends_fixed_bearer_token(server: tuple[str, FakeProjects]) -> None:
    endpoint, svc = server
    async with Client(endpoint, token="fixed") as c:
        got = await c.service(ProjectServiceClient).get_project(GetProjectRequest(project_id="p1"))
    assert got.project_id == "p1"
    assert svc.auth == ["Bearer fixed"]


async def test_token_source_wins_over_fixed_token(server: tuple[str, FakeProjects]) -> None:
    endpoint, svc = server
    async with Client(endpoint, token="fixed", token_source=StaticSource("dyn")) as c:
        await c.service(ProjectServiceClient).get_project(GetProjectRequest(project_id="p"))
    assert svc.auth == ["Bearer dyn"]


async def test_server_unauthenticated_is_mapped(server: tuple[str, FakeProjects]) -> None:
    endpoint, _ = server
    async with Client(endpoint, token="x") as c:
        with pytest.raises(ConnectError) as e:
            await c.service(ProjectServiceClient).get_project(GetProjectRequest(project_id="denied"))
    assert e.value.code == Code.UNAUTHENTICATED


async def test_token_failure_is_unauthenticated_and_sends_nothing(server: tuple[str, FakeProjects]) -> None:
    endpoint, svc = server
    async with Client(endpoint, token_source=StaticSource(error=RuntimeError("no credentials"))) as c:
        with pytest.raises(ConnectError) as e:
            await c.service(ProjectServiceClient).get_project(GetProjectRequest(project_id="p"))
    assert e.value.code == Code.UNAUTHENTICATED
    assert "no credentials" in e.value.message
    assert svc.auth == []


async def test_token_failure_with_code_keeps_its_code(server: tuple[str, FakeProjects]) -> None:
    endpoint, _ = server
    source = StaticSource(error=ConnectError(Code.UNAVAILABLE, "token endpoint 503"))
    async with Client(endpoint, token_source=source) as c:
        with pytest.raises(ConnectError) as e:
            await c.service(ProjectServiceClient).get_project(GetProjectRequest(project_id="p"))
    assert e.value.code == Code.UNAVAILABLE


async def test_default_deadline_is_deadline_exceeded(server: tuple[str, FakeProjects]) -> None:
    endpoint, svc = server
    svc.delay = 1.0
    async with Client(endpoint, token="t", call_timeout=0.1) as c:
        with pytest.raises(ConnectError) as e:
            await c.service(ProjectServiceClient).get_project(GetProjectRequest(project_id="p"))
    assert e.value.code == Code.DEADLINE_EXCEEDED


async def test_explicit_call_timeout_is_not_overridden(server: tuple[str, FakeProjects]) -> None:
    endpoint, svc = server
    svc.delay = 0.3
    async with Client(endpoint, token="t", call_timeout=0.05) as c:
        got = await c.service(ProjectServiceClient).get_project(
            GetProjectRequest(project_id="p"), timeout_ms=5000
        )
    assert got.project_id == "p"
