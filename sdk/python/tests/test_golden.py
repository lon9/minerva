"""Golden fixtures shared with the other SDK languages (sdk/testdata)."""

import json
from contextlib import aclosing
from datetime import UTC, datetime, timedelta
from pathlib import Path
from typing import Any
from urllib.parse import parse_qs

import httpx
import pytest
from connectrpc.code import Code
from connectrpc.errors import ConnectError

from minerva_paas import Page, paginate, poll_until
from minerva_paas.auth import Resolver, ServiceAccountConfig, Store

TESTDATA = Path(__file__).resolve().parents[2] / "testdata"


def cases(name: str) -> list[Any]:
    data = json.loads((TESTDATA / f"{name}.json").read_text())
    return [pytest.param(c, id=c["name"]) for c in data["cases"]]


@pytest.mark.parametrize("tc", cases("paging"))
async def test_paging(tc: dict[str, Any]) -> None:
    # Arrange
    fetched: list[str] = []

    async def fetch_page(token: str) -> Page[str]:
        fetched.append(token)
        p = tc["pages"][token]
        if "error" in p:
            raise RuntimeError(p["error"])
        return Page(p.get("items", []), p.get("next", ""))

    # Act
    items: list[str] = []
    failed = False
    gen = aclosing(paginate(fetch_page))
    try:
        async with gen as pages:
            async for item in pages:
                items.append(item)
                if tc.get("takeLimit") and len(items) == tc["takeLimit"]:
                    break
    except RuntimeError:
        failed = True

    # Assert
    assert {"items": items, "fetched": fetched, "error": failed} == tc["expect"]


@pytest.mark.parametrize("tc", cases("poll"))
async def test_poll(tc: dict[str, Any]) -> None:
    # Arrange
    gets = 0

    async def get() -> str:
        nonlocal gets
        step = tc["steps"][gets]
        gets += 1
        if "code" in step:
            raise ConnectError(Code[step["code"].upper()], step["error"])
        if "error" in step:
            raise RuntimeError(step["error"])
        return str(step["value"])

    # Act
    value: str | None = None
    failed = False
    try:
        value = await poll_until(get, lambda v: v in tc["doneValues"], interval=tc["intervalMs"] / 1000)
    except (ConnectError, RuntimeError):
        failed = True

    # Assert
    assert failed == tc["expect"]["error"]
    assert gets == tc["expect"]["gets"]
    if tc["expect"]["value"] is not None:
        assert value == tc["expect"]["value"]


EXCHANGE_PATH = "/paas.iam.v1.IamWorkloadIdentityService/ExchangeWorkloadIdentityToken"


def _resolve_relative_expiry(store: dict[str, Any]) -> dict[str, Any]:
    """A fixture expiry of "+<n>s" means n seconds from now."""

    def resolve(entry: dict[str, Any]) -> dict[str, Any]:
        expiry = str(entry.get("expiry", ""))
        if not expiry.startswith("+"):
            return entry
        at = datetime.now(UTC) + timedelta(seconds=float(expiry[1:-1]))
        return {**entry, "expiry": at.isoformat()}

    return {profile: resolve(entry) for profile, entry in store.items()}


@pytest.mark.parametrize("tc", cases("resolver"))
async def test_resolver(tc: dict[str, Any], tmp_path: Path) -> None:
    # Arrange
    requests: list[tuple[str, dict[str, str]]] = []
    counts: dict[str, int] = {}

    def handler(request: httpx.Request) -> httpx.Response:
        path = request.url.path
        if path == EXCHANGE_PATH:
            form: dict[str, str] = {}
            queue = tc.get("responses", {}).get("exchange", [])
        else:
            form = {k: v[0] for k, v in parse_qs(request.content.decode()).items()}
            queue = tc.get("responses", {}).get("token", [])
        requests.append((path, form))
        if not queue:
            raise AssertionError(f"unexpected request to {path}")
        n = counts.get(path, 0)
        counts[path] = n + 1
        r = queue[min(n, len(queue) - 1)]
        return httpx.Response(r.get("status", 200), json=r.get("json", {}))

    store_path = tmp_path / "credentials.json"
    if tc.get("store"):
        store_path.write_text(json.dumps(_resolve_relative_expiry(tc["store"])))
        store_path.chmod(0o600)
    token_file = tmp_path / "absent"
    if tc.get("wiTokenFile"):
        token_file = tmp_path / "wi-token"
        token_file.write_text("proj")
    explicit = tc.get("explicit")
    async with httpx.AsyncClient(transport=httpx.MockTransport(handler)) as http:
        resolver = Resolver(
            env=tc.get("env", {}),
            profile=tc.get("profile"),
            store=Store(store_path) if tc.get("store") else None,
            service_account=explicit
            and ServiceAccountConfig(explicit["clientId"], explicit["clientSecret"], "https://h/token"),
            token_url="https://h/token",
            device_flow_client_id="cli",
            gateway_url="https://gw",
            workload_identity_token_path=token_file,
            http=http,
        )

        # Act
        token: str | None = None
        error: str | None = None
        try:
            token = await resolver.token()
        except ConnectError as e:
            error = e.message

    # Assert
    expect = tc["expect"]
    if expect.get("error"):
        assert error is not None, f"expected an error, got token {token!r}"
        assert expect["errorContains"] in error
    else:
        assert error is None
        assert token == expect["token"]
    if "requests" in expect:
        assert [p for p, _ in requests] == [r["path"] for r in expect["requests"]]
        for (_, form), want in zip(requests, expect["requests"], strict=True):
            assert form.items() >= want.get("form", {}).items()
    for profile, fields in expect.get("store", {}).items():
        saved = json.loads(store_path.read_text())[profile]
        assert saved.items() >= fields.items()
