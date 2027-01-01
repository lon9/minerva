"""OAuth2 HTTP helper shared by the grants (docs/design/sdk-common-behavior.md section 6)."""

from __future__ import annotations

import json
import time
from collections.abc import Callable
from dataclasses import dataclass
from typing import Any

import httpx
from connectrpc.code import Code
from connectrpc.errors import ConnectError

OAUTH_HTTP_TIMEOUT = 10.0
MAX_BODY_BYTES = 1 << 20

Clock = Callable[[], float]


@dataclass(frozen=True)
class OAuthToken:
    """Token endpoint response (RFC 6749 section 5.1), already validated."""

    access_token: str
    refresh_token: str | None = None
    #: Epoch seconds, or None when the server gave no ``expires_in``.
    expires_at: float | None = None


async def post_form(http: httpx.AsyncClient | None, url: str, form: dict[str, str]) -> dict[str, Any]:
    """POSTs a form and returns the JSON object. Network errors, 5xx and 429 are ``UNAVAILABLE``;
    any other rejection is ``UNAUTHENTICATED``."""
    if http is None:
        async with httpx.AsyncClient() as own:
            return await post_form(own, url, form)
    try:
        res = await http.post(
            url, data=form, headers={"Accept": "application/json"}, timeout=OAUTH_HTTP_TIMEOUT
        )
    except httpx.HTTPError as e:
        raise ConnectError(Code.UNAVAILABLE, f"token endpoint unreachable: {e}") from e
    text = res.text[:MAX_BODY_BYTES]
    if not res.is_success:
        code = Code.UNAVAILABLE if res.status_code >= 500 or res.status_code == 429 else Code.UNAUTHENTICATED
        raise ConnectError(code, f"token endpoint: {_oauth_error_text(text)} (http {res.status_code})")
    try:
        body = json.loads(text)
    except ValueError:
        body = None
    if not isinstance(body, dict):
        raise ConnectError(Code.UNAVAILABLE, "token endpoint: malformed response")
    return body


def parse_token(body: dict[str, Any], now: Clock = time.time) -> OAuthToken:
    access = body.get("access_token")
    if not isinstance(access, str) or access == "":
        raise ConnectError(Code.UNAUTHENTICATED, "token endpoint: response has no access_token")
    refresh = body.get("refresh_token")
    expires_in = body.get("expires_in")
    return OAuthToken(
        access_token=access,
        refresh_token=refresh if isinstance(refresh, str) and refresh != "" else None,
        expires_at=now() + expires_in
        if isinstance(expires_in, int | float) and not isinstance(expires_in, bool) and expires_in > 0
        else None,
    )


def _oauth_error_text(text: str) -> str:
    try:
        e = json.loads(text)
    except ValueError:
        return "request rejected"
    if isinstance(e, dict) and e.get("error"):
        desc = e.get("error_description")
        return f"{e['error']}: {desc}" if desc else str(e["error"])
    return "request rejected"
