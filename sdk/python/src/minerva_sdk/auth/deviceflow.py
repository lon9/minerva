"""RFC 8628 device authorization flow (docs/design/sdk-common-behavior.md)."""

from __future__ import annotations

import asyncio
import re
import time
from collections.abc import Awaitable, Callable
from dataclasses import dataclass

import httpx
from connectrpc.code import Code
from connectrpc.errors import ConnectError

from .oauth import Clock, OAuthToken, parse_token, post_form

_DEFAULT_INTERVAL = 5.0
_DEFAULT_EXPIRES_IN = 300.0
_SLOW_DOWN_STEP = 5.0
_PENDING = re.compile(r"token endpoint: (authorization_pending|slow_down)")


@dataclass(frozen=True)
class DeviceFlowConfig:
    #: Public OAuth2 client registered for the CLI (no secret).
    client_id: str
    device_auth_url: str
    token_url: str
    #: Typically ``openid offline_access``.
    scopes: list[str] | None = None


@dataclass(frozen=True)
class DeviceAuthorization:
    device_code: str
    user_code: str
    verification_uri: str
    verification_uri_complete: str | None
    #: Epoch seconds.
    expires_at: float
    #: Seconds between polls.
    interval: float


async def start_device_login(
    cfg: DeviceFlowConfig, *, http: httpx.AsyncClient | None = None, now: Clock = time.time
) -> DeviceAuthorization:
    """Step 1: ask for a device code; show ``user_code``/``verification_uri`` to the user."""
    form = {"client_id": cfg.client_id}
    if cfg.scopes:
        form["scope"] = " ".join(cfg.scopes)
    b = await post_form(http, cfg.device_auth_url, form)
    verification = b.get("verification_uri", b.get("verification_url"))
    if (
        not isinstance(b.get("device_code"), str)
        or not isinstance(b.get("user_code"), str)
        or not isinstance(verification, str)
    ):
        raise ConnectError(Code.UNAVAILABLE, "device authorization: malformed response")
    expires_in = b.get("expires_in")
    interval = b.get("interval")
    complete = b.get("verification_uri_complete")
    return DeviceAuthorization(
        device_code=b["device_code"],
        user_code=b["user_code"],
        verification_uri=verification,
        verification_uri_complete=complete if isinstance(complete, str) else None,
        expires_at=now() + (expires_in if isinstance(expires_in, int | float) else _DEFAULT_EXPIRES_IN),
        interval=float(interval) if isinstance(interval, int | float) and interval > 0 else _DEFAULT_INTERVAL,
    )


async def wait_for_device_login(
    cfg: DeviceFlowConfig,
    auth: DeviceAuthorization,
    *,
    http: httpx.AsyncClient | None = None,
    now: Clock = time.time,
    sleep: Callable[[float], Awaitable[None]] = asyncio.sleep,
) -> OAuthToken:
    """Step 3: poll the token endpoint until the user approves, denies, or the code expires.
    Cancel the task to give up."""
    interval = auth.interval
    while True:
        if now() >= auth.expires_at:
            raise ConnectError(Code.DEADLINE_EXCEEDED, "device code expired")
        await sleep(interval)
        try:
            body = await post_form(
                http,
                cfg.token_url,
                {
                    "grant_type": "urn:ietf:params:oauth:grant-type:device_code",
                    "device_code": auth.device_code,
                    "client_id": cfg.client_id,
                },
            )
            return parse_token(body, now)
        except ConnectError as e:
            m = _PENDING.search(e.message)
            if m is None:
                raise
            if m.group(1) == "slow_down":
                interval += _SLOW_DOWN_STEP
