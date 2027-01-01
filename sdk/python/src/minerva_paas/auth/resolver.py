"""Credential resolution in the fixed order of docs/design/sdk-common-behavior.md section 1."""

from __future__ import annotations

import asyncio
import os
import threading
import time
from collections.abc import AsyncIterator, Mapping
from contextlib import asynccontextmanager, suppress
from datetime import UTC, datetime
from pathlib import Path

import httpx
from connectrpc.code import Code
from connectrpc.errors import ConnectError

from .clientcredentials import EXPIRY_DELTA, ServiceAccountConfig, ServiceAccountTokenSource
from .credentials import Credentials, Store
from .oauth import Clock, parse_token, post_form
from .workloadidentity import DEFAULT_WORKLOAD_IDENTITY_TOKEN_PATH, WorkloadIdentity

ENV_SERVICE_ACCOUNT_CLIENT_ID = "MINERVA_SERVICE_ACCOUNT_CLIENT_ID"
ENV_SERVICE_ACCOUNT_CLIENT_SECRET = "MINERVA_SERVICE_ACCOUNT_CLIENT_SECRET"

# Refreshes are serialised per event loop + store file + profile across Resolver instances.
_refreshes: dict[tuple[int, str, str], asyncio.Task[str]] = {}


class Resolver:
    """A ``TokenSource``: explicit ServiceAccount, env vars, Workload Identity (token file present),
    saved ServiceAccount, saved User refresh_token."""

    def __init__(
        self,
        *,
        profile: str | None = None,
        store: Store | None = None,
        service_account: ServiceAccountConfig | None = None,
        token_url: str = "",
        device_flow_client_id: str = "",
        gateway_url: str = "",
        workload_identity_token_path: Path | str = DEFAULT_WORKLOAD_IDENTITY_TOKEN_PATH,
        env: Mapping[str, str] | None = None,
        http: httpx.AsyncClient | None = None,
        now: Clock = time.time,
    ) -> None:
        self._profile, self._store = profile, store
        self._explicit = service_account
        self._token_url, self._client_id, self._gateway_url = token_url, device_flow_client_id, gateway_url
        self._wi_path = Path(workload_identity_token_path)
        self._env = os.environ if env is None else env
        self._http, self._now = http, now
        self._sa: tuple[tuple[object, ...], ServiceAccountTokenSource] | None = None
        self._wi: WorkloadIdentity | None = None

    async def token(self) -> str:
        if self._explicit is not None:
            return await self._sa_token(self._explicit)
        sa_id = self._env.get(ENV_SERVICE_ACCOUNT_CLIENT_ID)
        sa_secret = self._env.get(ENV_SERVICE_ACCOUNT_CLIENT_SECRET)
        if sa_id and sa_secret:
            return await self._sa_token(self._from_token_url(sa_id, sa_secret))
        if self._gateway_url and self._wi_path.exists():
            self._wi = self._wi or WorkloadIdentity(
                self._gateway_url, self._wi_path, http=self._http, now=self._now
            )
            return await self._wi.token()
        if self._store is not None and self._profile:
            try:
                saved = await asyncio.to_thread(self._store.load, self._profile)
            except Exception as e:
                raise ConnectError(
                    Code.UNAUTHENTICATED,
                    f'no saved credentials for profile "{self._profile}"; '
                    f"run `minerva auth login`: {_msg(e)}",
                ) from e
            if saved.service_account_client_id:
                return await self._sa_token(
                    self._from_token_url(
                        saved.service_account_client_id, saved.service_account_client_secret or ""
                    )
                )
            return await self._user_token(self._store, self._profile)
        raise ConnectError(
            Code.UNAUTHENTICATED,
            "no credentials configured; run `minerva auth login` or set "
            f"{ENV_SERVICE_ACCOUNT_CLIENT_ID}/{ENV_SERVICE_ACCOUNT_CLIENT_SECRET}",
        )

    def _from_token_url(self, client_id: str, client_secret: str) -> ServiceAccountConfig:
        return ServiceAccountConfig(client_id, client_secret, self._token_url)

    async def _sa_token(self, cfg: ServiceAccountConfig) -> str:
        key = (cfg.client_id, cfg.client_secret, cfg.token_url, cfg.audience, tuple(cfg.scopes))
        if self._sa is None or self._sa[0] != key:
            self._sa = (key, ServiceAccountTokenSource(cfg, http=self._http, now=self._now))
        return await self._sa[1].token()

    async def _user_token(self, store: Store, profile: str) -> str:
        creds = await asyncio.to_thread(store.load, profile)
        if self._valid(creds):
            return creds.access_token or ""
        key = (id(asyncio.get_running_loop()), str(store.path), profile)
        task = _refreshes.get(key)
        if task is None:
            task = asyncio.ensure_future(self._refresh_and_forget(key, store, profile))
            _refreshes[key] = task
        return await asyncio.shield(task)

    async def _refresh_and_forget(self, key: tuple[int, str, str], store: Store, profile: str) -> str:
        try:
            return await self._refresh(store, profile)
        finally:
            _refreshes.pop(key, None)

    def _valid(self, c: Credentials) -> bool:
        if not c.access_token or not c.expiry:
            return False
        try:
            return self._now() < datetime.fromisoformat(c.expiry).timestamp() - EXPIRY_DELTA
        except ValueError:
            return False

    async def _refresh(self, store: Store, profile: str) -> str:
        """Runs once per profile at a time, with other processes kept out by the store's lock: Hydra
        revokes the whole login when a refresh token is presented twice."""
        try:
            async with _locked(store):
                return await self._refresh_locked(store, profile)
        except OSError as e:  # the refresh token was not spent: nothing could be written
            raise ConnectError(Code.UNAUTHENTICATED, f"lock credentials file: {e}") from e

    async def _refresh_locked(self, store: Store, profile: str) -> str:
        """Re-reads the store so a refresh that just finished, here or in another process, is reused."""
        fresh = await asyncio.to_thread(store.load, profile)
        if self._valid(fresh):
            return fresh.access_token or ""
        if not fresh.refresh_token:
            raise ConnectError(
                Code.UNAUTHENTICATED, f'profile "{profile}" has no refresh_token; run `minerva auth login`'
            )
        try:
            body = await post_form(
                self._http,
                self._token_url,
                {
                    "grant_type": "refresh_token",
                    "refresh_token": fresh.refresh_token,
                    "client_id": self._client_id,
                },
            )
            tok = parse_token(body, self._now)
        except ConnectError as e:
            raise ConnectError(e.code, f"refresh user access token: {e.message}") from e
        expiry = (
            None
            if tok.expires_at is None
            else datetime.fromtimestamp(tok.expires_at, UTC)
            .isoformat(timespec="milliseconds")
            .replace("+00:00", "Z")
        )
        try:
            await asyncio.to_thread(
                store.save_locked,
                profile,
                Credentials(
                    refresh_token=tok.refresh_token or fresh.refresh_token,  # Hydra may not rotate
                    access_token=tok.access_token,
                    expiry=expiry,
                ),
            )
        except Exception as e:
            raise ConnectError(Code.UNAUTHENTICATED, f"persist refreshed credentials: {_msg(e)}") from e
        return tok.access_token


@asynccontextmanager
async def _locked(store: Store) -> AsyncIterator[None]:
    """``store.locked()`` around awaits. A thread of its own holds the lock, so a cancelled caller
    releases it at whatever point it was cancelled."""
    loop = asyncio.get_running_loop()
    acquired: asyncio.Future[None] = loop.create_future()
    done = threading.Event()

    def report(error: Exception | None) -> None:
        if acquired.done():
            return
        if error is None:
            acquired.set_result(None)
        else:
            acquired.set_exception(error)

    def hold() -> None:
        try:
            with store.locked(cancelled=done):
                loop.call_soon_threadsafe(report, None)
                done.wait()
        except Exception as e:
            with suppress(RuntimeError):  # the loop is closed: nobody waits any more
                loop.call_soon_threadsafe(report, e)

    holder = threading.Thread(target=hold, daemon=True)
    holder.start()
    try:
        await acquired
        yield
    finally:
        done.set()
        await asyncio.to_thread(holder.join)


def _msg(e: Exception) -> str:
    return e.message if isinstance(e, ConnectError) else str(e)
