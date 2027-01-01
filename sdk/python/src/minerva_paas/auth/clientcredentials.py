"""Client Credentials grant (docs/design/sdk-common-behavior.md section 2)."""

from __future__ import annotations

import asyncio
import time
from dataclasses import dataclass, field

import httpx

from .oauth import Clock, OAuthToken, parse_token, post_form

#: Audience the gateway requires of every access token.
GATEWAY_AUDIENCE = "minerva-gateway"

#: Tokens are renewed this many seconds before expiry (same margin as golang.org/x/oauth2).
EXPIRY_DELTA = 10.0


@dataclass(frozen=True)
class ServiceAccountConfig:
    client_id: str
    client_secret: str
    token_url: str
    scopes: list[str] = field(default_factory=list)
    #: Token ``aud``; defaults to GATEWAY_AUDIENCE.
    audience: str = ""


async def get_service_account_token(
    cfg: ServiceAccountConfig, *, http: httpx.AsyncClient | None = None, now: Clock = time.time
) -> OAuthToken:
    form = {
        "grant_type": "client_credentials",
        "client_id": cfg.client_id,
        "client_secret": cfg.client_secret,
        "audience": cfg.audience or GATEWAY_AUDIENCE,
    }
    if cfg.scopes:
        form["scope"] = " ".join(cfg.scopes)
    return parse_token(await post_form(http, cfg.token_url, form), now)


class ServiceAccountTokenSource:
    """Caches a token until shortly before it expires; concurrent callers on one event loop share
    one request."""

    def __init__(
        self, cfg: ServiceAccountConfig, *, http: httpx.AsyncClient | None = None, now: Clock = time.time
    ) -> None:
        self._cfg, self._http, self._now = cfg, http, now
        self._cached: OAuthToken | None = None
        self._inflight: dict[asyncio.AbstractEventLoop, asyncio.Task[OAuthToken]] = {}

    async def token(self) -> str:
        c = self._cached
        if c is not None and (c.expires_at is None or self._now() < c.expires_at - EXPIRY_DELTA):
            return c.access_token
        loop = asyncio.get_running_loop()
        request = self._inflight.get(loop)
        if request is None:
            request = self._inflight[loop] = loop.create_task(self._fetch(loop))
        # shield: one caller's cancellation must not cancel the request the others wait for.
        return (await asyncio.shield(request)).access_token

    async def _fetch(self, loop: asyncio.AbstractEventLoop) -> OAuthToken:
        try:
            self._cached = await get_service_account_token(self._cfg, http=self._http, now=self._now)
            return self._cached
        finally:
            self._inflight.pop(loop, None)
