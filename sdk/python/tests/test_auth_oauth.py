"""Client Credentials grant, device flow and the shared OAuth HTTP helper."""

import json
from urllib.parse import parse_qs

import httpx
import pytest
from connectrpc.code import Code
from connectrpc.errors import ConnectError

from minerva_paas.auth import (
    GATEWAY_AUDIENCE,
    DeviceFlowConfig,
    ServiceAccountConfig,
    ServiceAccountTokenSource,
    get_service_account_token,
    start_device_login,
    wait_for_device_login,
)


class Fake:
    """Replays canned responses (the last one repeats) and records form bodies."""

    def __init__(self, *responses: httpx.Response | Exception) -> None:
        self.responses = list(responses)
        self.forms: list[dict[str, str]] = []

    def client(self) -> httpx.AsyncClient:
        def handler(request: httpx.Request) -> httpx.Response:
            self.forms.append({k: v[0] for k, v in parse_qs(request.content.decode()).items()})
            r = self.responses[min(len(self.forms) - 1, len(self.responses) - 1)]
            if isinstance(r, Exception):
                raise r
            return r

        return httpx.AsyncClient(transport=httpx.MockTransport(handler))


def ok(**body: object) -> httpx.Response:
    return httpx.Response(200, json=body)


CFG = ServiceAccountConfig(client_id="id", client_secret="sec", token_url="https://h/token")


async def test_client_credentials_sends_gateway_audience_by_default() -> None:
    fake = Fake(ok(access_token="t", expires_in=60))
    async with fake.client() as http:
        tok = await get_service_account_token(CFG, http=http, now=lambda: 1000.0)
    assert tok.access_token == "t"
    assert tok.expires_at == 1060.0
    assert fake.forms[0] == {
        "grant_type": "client_credentials",
        "client_id": "id",
        "client_secret": "sec",
        "audience": GATEWAY_AUDIENCE,
    }


async def test_client_credentials_sends_scopes_and_custom_audience() -> None:
    fake = Fake(ok(access_token="t"))
    cfg = ServiceAccountConfig("id", "sec", "https://h/token", scopes=["a", "b"], audience="aud")
    async with fake.client() as http:
        tok = await get_service_account_token(cfg, http=http)
    assert tok.expires_at is None
    assert fake.forms[0]["scope"] == "a b"
    assert fake.forms[0]["audience"] == "aud"


@pytest.mark.parametrize(
    ("response", "code"),
    [
        (
            httpx.Response(401, json={"error": "invalid_client", "error_description": "no"}),
            Code.UNAUTHENTICATED,
        ),
        (httpx.Response(400, text="not json"), Code.UNAUTHENTICATED),
        (httpx.Response(503, text="down"), Code.UNAVAILABLE),
        (httpx.Response(429, text="slow"), Code.UNAVAILABLE),
        (httpx.Response(200, text="not json"), Code.UNAVAILABLE),
        (httpx.Response(200, json=[1]), Code.UNAVAILABLE),
        (httpx.Response(200, json={"expires_in": 3}), Code.UNAUTHENTICATED),
    ],
)
async def test_token_endpoint_failures_map_to_codes(response: httpx.Response, code: Code) -> None:
    async with Fake(response).client() as http:
        with pytest.raises(ConnectError) as e:
            await get_service_account_token(CFG, http=http)
    assert e.value.code == code


async def test_network_error_is_unavailable() -> None:
    async with Fake(httpx.ConnectError("boom")).client() as http:
        with pytest.raises(ConnectError) as e:
            await get_service_account_token(CFG, http=http)
    assert e.value.code == Code.UNAVAILABLE


async def test_source_caches_until_near_expiry() -> None:
    fake = Fake(ok(access_token="a", expires_in=100), ok(access_token="b", expires_in=100))
    clock = [0.0]
    async with fake.client() as http:
        src = ServiceAccountTokenSource(CFG, http=http, now=lambda: clock[0])
        assert await src.token() == "a"
        clock[0] = 89.0  # 11 s left, outside the 10 s margin
        assert await src.token() == "a"
        clock[0] = 91.0  # inside the margin
        assert await src.token() == "b"
    assert len(fake.forms) == 2


async def test_source_shares_one_request_between_concurrent_callers() -> None:
    import asyncio

    fake = Fake(ok(access_token="a", expires_in=100))
    async with fake.client() as http:
        src = ServiceAccountTokenSource(CFG, http=http)
        got = await asyncio.gather(*(src.token() for _ in range(5)))
    assert got == ["a"] * 5
    assert len(fake.forms) == 1


DEVICE = DeviceFlowConfig(
    client_id="cli", device_auth_url="https://h/device", token_url="https://h/token", scopes=["openid"]
)


async def test_start_device_login_parses_the_authorization() -> None:
    fake = Fake(ok(device_code="d", user_code="U-1", verification_uri="https://v", interval=3, expires_in=60))
    async with fake.client() as http:
        auth = await start_device_login(DEVICE, http=http, now=lambda: 10.0)
    assert (auth.device_code, auth.user_code, auth.verification_uri) == ("d", "U-1", "https://v")
    assert auth.interval == 3.0
    assert auth.expires_at == 70.0
    assert fake.forms[0] == {"client_id": "cli", "scope": "openid"}


async def test_start_device_login_rejects_malformed_response() -> None:
    async with Fake(ok(device_code="d")).client() as http:
        with pytest.raises(ConnectError) as e:
            await start_device_login(DEVICE, http=http)
    assert e.value.code == Code.UNAVAILABLE


async def test_wait_for_device_login_polls_until_approved() -> None:
    pending = httpx.Response(400, json={"error": "authorization_pending"})
    slow = httpx.Response(400, json={"error": "slow_down"})
    fake = Fake(pending, slow, ok(access_token="t", refresh_token="r", expires_in=60))
    slept: list[float] = []

    async def sleep(s: float) -> None:
        slept.append(s)

    from minerva_paas.auth import DeviceAuthorization

    auth = DeviceAuthorization("d", "U", "https://v", None, expires_at=1e12, interval=2.0)
    async with fake.client() as http:
        tok = await wait_for_device_login(DEVICE, auth, http=http, sleep=sleep)
    assert (tok.access_token, tok.refresh_token) == ("t", "r")
    assert slept == [2.0, 2.0, 7.0]  # slow_down adds 5 s
    assert fake.forms[0]["grant_type"] == "urn:ietf:params:oauth:grant-type:device_code"


async def test_wait_for_device_login_fails_on_denial_and_expiry() -> None:
    from minerva_paas.auth import DeviceAuthorization

    async def sleep(s: float) -> None:
        return

    auth = DeviceAuthorization("d", "U", "https://v", None, expires_at=1e12, interval=1.0)
    async with Fake(httpx.Response(400, json={"error": "access_denied"})).client() as http:
        with pytest.raises(ConnectError) as e:
            await wait_for_device_login(DEVICE, auth, http=http, sleep=sleep)
    assert e.value.code == Code.UNAUTHENTICATED

    expired = DeviceAuthorization("d", "U", "https://v", None, expires_at=1.0, interval=1.0)
    async with Fake(ok()).client() as http:
        with pytest.raises(ConnectError) as e2:
            await wait_for_device_login(DEVICE, expired, http=http, sleep=sleep, now=lambda: 5.0)
    assert e2.value.code == Code.DEADLINE_EXCEEDED


def test_json_helper_is_available() -> None:
    assert json.loads("{}") == {}
