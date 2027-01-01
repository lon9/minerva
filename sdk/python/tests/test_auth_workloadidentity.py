"""Workload Identity exchange (docs/design/sdk-common-behavior.md section 5)."""

import json
from pathlib import Path

import httpx
import pytest
from connectrpc.code import Code
from connectrpc.errors import ConnectError

from minerva_paas.auth import ProjectedTokenNotRotatedError, WorkloadIdentity

PATH = "/paas.iam.v1.IamWorkloadIdentityService/ExchangeWorkloadIdentityToken"


class Fake:
    def __init__(self, *responses: httpx.Response | Exception) -> None:
        self.responses = list(responses)
        self.bodies: list[dict[str, str]] = []

    def client(self) -> httpx.AsyncClient:
        def handler(request: httpx.Request) -> httpx.Response:
            assert request.url.path == PATH
            assert request.headers["content-type"] == "application/json"
            self.bodies.append(json.loads(request.content))
            r = self.responses[min(len(self.bodies) - 1, len(self.responses) - 1)]
            if isinstance(r, Exception):
                raise r
            return r

        return httpx.AsyncClient(transport=httpx.MockTransport(handler))


def exchange(token: str = "at", seconds: int = 300) -> httpx.Response:
    return httpx.Response(200, json={"accessToken": token, "expiresInSeconds": seconds})


@pytest.fixture
def token_file(tmp_path: Path) -> Path:
    p = tmp_path / "token"
    p.write_text("proj-1\n")
    return p


async def test_exchanges_the_trimmed_projected_token_and_caches(token_file: Path) -> None:
    fake = Fake(exchange())
    clock = [0.0]
    async with fake.client() as http:
        wi = WorkloadIdentity("https://gw/", token_file, http=http, now=lambda: clock[0])
        assert await wi.token() == "at"
        clock[0] = 200.0  # more than 60 s left
        assert await wi.token() == "at"
    assert fake.bodies == [{"projectedToken": "proj-1"}]


async def test_never_sends_the_same_projected_token_twice(token_file: Path) -> None:
    fake = Fake(exchange(seconds=100))
    clock = [0.0]
    async with fake.client() as http:
        wi = WorkloadIdentity("https://gw", token_file, http=http, now=lambda: clock[0])
        await wi.token()
        clock[0] = 50.0  # within the refresh margin, still valid: cache is returned
        assert await wi.token() == "at"
        clock[0] = 101.0  # expired and the file was not rotated
        with pytest.raises(ProjectedTokenNotRotatedError) as e:
            await wi.token()
    assert e.value.code == Code.UNAVAILABLE
    assert len(fake.bodies) == 1


async def test_rotated_projected_token_is_exchanged_again(token_file: Path) -> None:
    fake = Fake(exchange("a", 100), exchange("b", 100))
    clock = [0.0]
    async with fake.client() as http:
        wi = WorkloadIdentity("https://gw", token_file, http=http, now=lambda: clock[0])
        assert await wi.token() == "a"
        token_file.write_text("proj-2")
        clock[0] = 50.0
        assert await wi.token() == "b"
    assert [b["projectedToken"] for b in fake.bodies] == ["proj-1", "proj-2"]


async def test_failed_refresh_serves_the_valid_cache_and_backs_off(token_file: Path) -> None:
    fake = Fake(exchange("a", 100), httpx.Response(503, text="down"))
    clock = [0.0]
    async with fake.client() as http:
        wi = WorkloadIdentity("https://gw", token_file, http=http, now=lambda: clock[0])
        await wi.token()
        token_file.write_text("proj-2")
        clock[0] = 50.0
        assert await wi.token() == "a"  # exchange failed, cache still valid
        clock[0] = 55.0
        assert await wi.token() == "a"  # inside the 10 s back-off: no new request
    assert len(fake.bodies) == 2


@pytest.mark.parametrize(
    ("response", "code", "text"),
    [
        (
            httpx.Response(401, json={"code": "unauthenticated", "message": "bad"}),
            Code.UNAUTHENTICATED,
            "unauthenticated: bad (http 401)",
        ),
        (httpx.Response(500, text="oops"), Code.UNAVAILABLE, "http 500"),
        (httpx.Response(200, text="nope"), Code.UNAVAILABLE, "malformed response"),
        (
            httpx.Response(200, json={"accessToken": "", "expiresInSeconds": 1}),
            Code.UNAVAILABLE,
            "malformed response",
        ),
        (
            httpx.Response(200, json={"accessToken": "x", "expiresInSeconds": "soon"}),
            Code.UNAVAILABLE,
            "malformed response",
        ),
    ],
)
async def test_exchange_failures(token_file: Path, response: httpx.Response, code: Code, text: str) -> None:
    async with Fake(response).client() as http:
        wi = WorkloadIdentity("https://gw", token_file, http=http)
        with pytest.raises(ConnectError) as e:
            await wi.token()
    assert e.value.code == code
    assert text in e.value.message


async def test_network_error_is_unavailable_and_missing_file_is_reported(
    tmp_path: Path, token_file: Path
) -> None:
    async with Fake(httpx.ConnectError("boom")).client() as http:
        with pytest.raises(ConnectError) as e:
            await WorkloadIdentity("https://gw", token_file, http=http).token()
        assert e.value.code == Code.UNAVAILABLE
        with pytest.raises(OSError, match="read projected token"):
            await WorkloadIdentity("https://gw", tmp_path / "absent", http=http).token()
