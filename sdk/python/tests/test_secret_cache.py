"""The Secret value cache against the shared fixture (docs/design/sdk-common-behavior.md section 10)."""

from __future__ import annotations

import asyncio
import json
from pathlib import Path
from typing import Any, cast

import pytest
from connectrpc.code import Code
from connectrpc.errors import ConnectError

from minerva_paas import Client
from minerva_paas.gen.paas.secret.v1 import secret_pb2
from minerva_paas.services import SecretClient
from minerva_paas.services.secret import MAX_SECRET_CACHE_ENTRIES

FIXTURE = json.loads((Path(__file__).parents[2] / "testdata" / "secretcache.json").read_text())


class FakeService:
    def __init__(self) -> None:
        self.answer: dict[str, str] = {}
        self.calls = 0
        self.adds = 0

    async def access_secret_version(self, req: Any) -> secret_pb2.AccessSecretVersionResponse:
        self.calls += 1
        if "error" in self.answer:
            raise ConnectError(Code.UNAVAILABLE, self.answer["error"])
        return secret_pb2.AccessSecretVersionResponse(data=self.answer["value"].encode(), version=1)

    async def add_secret_version(self, req: Any) -> secret_pb2.SecretVersion:
        self.adds += 1
        raise ConnectError(Code.UNAVAILABLE, "try again")


class FakeClient:
    def __init__(self, service: FakeService) -> None:
        self._service = service

    def service(self, cls: type) -> FakeService:
        return self._service


def _read(project: str, name: str, version: int) -> secret_pb2.AccessSecretVersionRequest:
    return secret_pb2.AccessSecretVersionRequest(project_id=project, secret_name=name, version=version)


@pytest.mark.parametrize("case", FIXTURE["cases"], ids=lambda c: c["name"])
async def test_cache_golden(case: dict[str, Any]) -> None:
    service = FakeService()
    now = [0.0]
    secrets = SecretClient(
        cast(Client, FakeClient(service)), cache_ttl=case["ttlMs"] / 1000, clock=lambda: now[0]
    )
    elapsed_ms = 0
    for step in case["steps"]:
        elapsed_ms += step["advanceMs"]
        now[0] = elapsed_ms / 1000
        service.answer = step["server"]
        req = _read(step["project"], step["name"], step["version"])
        if step["expect"].get("error"):
            with pytest.raises(ConnectError):
                await secrets.access_secret_version(req)
        else:
            res = await secrets.access_secret_version(req)
            assert res.data.decode() == step["expect"]["value"]
        assert service.calls == step["calls"]


async def test_caller_cannot_change_the_cache() -> None:
    service = FakeService()
    service.answer = {"value": "abc"}
    secrets = SecretClient(cast(Client, FakeClient(service)))
    req = _read("p", "a", 0)

    (await secrets.access_secret_version(req)).data = b"x"
    (await secrets.access_secret_version(req)).data = b"y"

    assert (await secrets.access_secret_version(req)).data == b"abc"
    assert service.calls == 1


async def test_add_secret_version_is_not_retried() -> None:
    service = FakeService()
    secrets = SecretClient(cast(Client, FakeClient(service)))

    with pytest.raises(ConnectError):
        await secrets.add_secret_version(secret_pb2.AddSecretVersionRequest(project_id="p"))

    assert service.adds == 1


async def test_the_cache_drops_expired_values_and_holds_at_most_its_limit() -> None:
    now = 1000.0
    service = FakeService()
    service.answer = {"value": "v"}
    secrets = SecretClient(cast(Client, FakeClient(service)), clock=lambda: now)

    async def read(name: str) -> None:
        await secrets.access_secret_version(secret_pb2.AccessSecretVersionRequest(secret_name=name))

    await read("expired")
    now += 120
    for i in range(MAX_SECRET_CACHE_ENTRIES + 1):
        await read(f"s{i}")

    assert len(secrets._cache) == MAX_SECRET_CACHE_ENTRIES
    assert ("", "expired", 0) not in secrets._cache
    assert ("", "s0", 0) not in secrets._cache


async def test_an_expired_value_is_dropped_without_another_store() -> None:
    service = FakeService()
    service.answer = {"value": "abc"}
    secrets = SecretClient(cast(Client, FakeClient(service)), cache_ttl=0.02)

    await secrets.access_secret_version(_read("p", "a", 0))
    await asyncio.sleep(0.2)

    assert not secrets._cache
