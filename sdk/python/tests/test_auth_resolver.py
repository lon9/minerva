"""Resolver specifics beyond the golden fixtures: serialisation, expiry parsing, error mapping."""

import asyncio
import json
from pathlib import Path

import httpx
import pytest
from connectrpc.code import Code
from connectrpc.errors import ConnectError

from minerva_paas.auth import Credentials, Resolver, Store


def refresh_client(calls: list[dict[str, str]], token: str = "new") -> httpx.AsyncClient:
    from urllib.parse import parse_qs

    async def handler(request: httpx.Request) -> httpx.Response:
        calls.append({k: v[0] for k, v in parse_qs(request.content.decode()).items()})
        await asyncio.sleep(0.01)
        return httpx.Response(200, json={"access_token": token, "refresh_token": "r2", "expires_in": 3600})

    return httpx.AsyncClient(transport=httpx.MockTransport(handler))


def make(tmp_path: Path, creds: Credentials, http: httpx.AsyncClient) -> Resolver:
    store = Store(tmp_path / "c.json")
    store.save("p", creds)
    return Resolver(
        store=store, profile="p", token_url="https://h/token", device_flow_client_id="cli", env={}, http=http
    )


async def test_concurrent_resolvers_refresh_once(tmp_path: Path) -> None:
    calls: list[dict[str, str]] = []
    async with refresh_client(calls) as http:
        a = make(tmp_path, Credentials(refresh_token="r1"), http)
        b = Resolver(
            store=a._store,
            profile="p",
            token_url="https://h/token",
            device_flow_client_id="cli",
            env={},
            http=http,
        )  # noqa: SLF001
        got = await asyncio.gather(a.token(), b.token(), a.token())
    assert list(got) == ["new"] * 3
    assert len(calls) == 1
    assert calls[0] == {"grant_type": "refresh_token", "refresh_token": "r1", "client_id": "cli"}


async def test_nanosecond_rfc3339_expiry_written_by_go_is_understood(tmp_path: Path) -> None:
    async with refresh_client([]) as http:
        r = make(
            tmp_path,
            Credentials(access_token="saved", refresh_token="r", expiry="2999-01-01T00:00:00.123456789Z"),
            http,
        )
        assert await r.token() == "saved"


async def test_garbage_expiry_counts_as_expired(tmp_path: Path) -> None:
    calls: list[dict[str, str]] = []
    async with refresh_client(calls) as http:
        r = make(tmp_path, Credentials(access_token="saved", refresh_token="r", expiry="soon"), http)
        assert await r.token() == "new"
    assert len(calls) == 1


async def test_refreshed_expiry_is_saved_as_rfc3339(tmp_path: Path) -> None:
    async with refresh_client([]) as http:
        r = make(tmp_path, Credentials(refresh_token="r1"), http)
        await r.token()
    saved = json.loads((tmp_path / "c.json").read_text())["p"]
    assert saved["refresh_token"] == "r2"
    assert saved["expiry"].endswith("Z")


async def test_user_without_refresh_token_is_unauthenticated(tmp_path: Path) -> None:
    async with refresh_client([]) as http:
        r = make(tmp_path, Credentials(access_token="old", expiry="1970-01-01T00:00:00Z"), http)
        try:
            await r.token()
        except ConnectError as e:
            assert e.code == Code.UNAUTHENTICATED
            assert "no refresh_token" in e.message
        else:
            raise AssertionError("expected an error")


async def test_an_unwritable_store_is_reported_before_the_refresh_token_is_spent(tmp_path: Path) -> None:
    calls: list[dict[str, str]] = []
    async with refresh_client(calls) as http:
        r = make(tmp_path, Credentials(refresh_token="r1"), http)
        tmp_path.chmod(0o555)
        try:
            with pytest.raises(ConnectError, match="lock credentials file"):
                await r.token()
        finally:
            tmp_path.chmod(0o755)
    assert calls == []
