"""Workload Identity exchange (docs/design/sdk-common-behavior.md section 5)."""

from __future__ import annotations

import asyncio
import json
import threading
import time
from pathlib import Path
from typing import Any

import httpx
from connectrpc.code import Code
from connectrpc.errors import ConnectError

from .oauth import MAX_BODY_BYTES, OAUTH_HTTP_TIMEOUT, Clock

DEFAULT_WORKLOAD_IDENTITY_TOKEN_PATH = "/var/run/secrets/minerva/workload-identity/token"

_PROCEDURE = "paas.iam.v1.IamWorkloadIdentityService/ExchangeWorkloadIdentityToken"
_REFRESH_MARGIN = 60.0
_RETRY_INTERVAL = 10.0
_LOCK_POLL = 0.01


class ProjectedTokenNotRotatedError(ConnectError):
    """The cached access token expired and the projected token on disk is the one already exchanged.
    Code ``UNAVAILABLE``; retry shortly."""

    def __init__(self) -> None:
        super().__init__(Code.UNAVAILABLE, "projected token has not been rotated since its last exchange")


class WorkloadIdentity:
    """Exchanges the projected Kubernetes token for a short-lived access token. A projected token's
    ``jti`` can be exchanged once, so the cache is required: the same projected token is never sent twice.

    One instance may be shared by several event loops and threads, as when a threaded server calls
    ``asyncio.run`` for each request."""

    def __init__(
        self,
        base_url: str,
        token_path: Path | str = DEFAULT_WORKLOAD_IDENTITY_TOKEN_PATH,
        *,
        http: httpx.AsyncClient | None = None,
        now: Clock = time.time,
    ) -> None:
        self._base_url = base_url.rstrip("/")
        self._path = Path(token_path)
        self._http, self._now = http, now
        self._token = ""
        self._expires_at = 0.0
        self._exchanged = ""
        self._retry_at = 0.0
        self._lock = threading.Lock()  # an asyncio.Lock belongs to one event loop

    async def token(self) -> str:
        # Polling, unlike a thread blocked in acquire(), leaves nothing behind when the caller is cancelled.
        while not self._lock.acquire(blocking=False):  # noqa: ASYNC110 - held across event loops
            await asyncio.sleep(_LOCK_POLL)
        try:
            return await self._resolve()
        finally:
            self._lock.release()

    async def _resolve(self) -> str:
        now = self._now()
        if self._token and now < self._expires_at - _REFRESH_MARGIN:
            return self._token
        usable = self._token != "" and now < self._expires_at
        if usable and now < self._retry_at:
            return self._token
        try:
            projected = (await asyncio.to_thread(self._path.read_text)).strip()
        except OSError as e:
            raise OSError(f"read projected token: {e}") from e
        if projected == self._exchanged:
            if usable:
                return self._token
            raise ProjectedTokenNotRotatedError
        try:
            token, expires_at = await self._exchange(projected)
        except ConnectError:
            if usable:
                self._retry_at = now + _RETRY_INTERVAL
                return self._token
            raise
        self._token, self._expires_at, self._exchanged = token, expires_at, projected
        return token

    async def _exchange(self, projected: str) -> tuple[str, float]:
        http = self._http or httpx.AsyncClient()
        try:
            res = await http.post(
                f"{self._base_url}/{_PROCEDURE}",
                json={"projectedToken": projected},
                timeout=OAUTH_HTTP_TIMEOUT,
            )
        except httpx.HTTPError as e:
            raise ConnectError(Code.UNAVAILABLE, f"exchange workload identity token: {e}") from e
        finally:
            if self._http is None:
                await http.aclose()
        text = res.text[:MAX_BODY_BYTES]
        if not res.is_success:
            code = (
                Code.UNAVAILABLE if res.status_code >= 500 or res.status_code == 429 else Code.UNAUTHENTICATED
            )
            raise ConnectError(
                code, f"exchange workload identity token: {connect_json_error(res.status_code, text)}"
            )
        try:
            body: Any = json.loads(text)
            token = body["accessToken"]
            seconds = int(body["expiresInSeconds"])
        except (ValueError, KeyError, TypeError):
            raise _malformed() from None
        if not isinstance(token, str) or token == "":
            raise _malformed()
        return token, self._now() + seconds


def _malformed() -> ConnectError:
    return ConnectError(Code.UNAVAILABLE, "exchange workload identity token: malformed response")


def connect_json_error(status: int, text: str) -> str:
    """Renders a Connect error body as ``code: message (http N)``; anything else as ``http N``."""
    try:
        e = json.loads(text)
        if isinstance(e, dict) and e.get("code"):
            return f"{e['code']}: {e.get('message', '')} (http {status})"
    except ValueError:
        pass
    return f"http {status}"
