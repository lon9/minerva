"""1:1 wrapper over SecretService, plus an in-memory cache of accessed values
(docs/design/sdk-common-behavior.md section 10)."""

from __future__ import annotations

import asyncio
import time
from collections.abc import AsyncGenerator, Callable

import minerva_paas.gen.paas.secret.v1.secret_connect as secret_connect
import minerva_paas.gen.paas.secret.v1.secret_pb2 as secret_pb2

from ..client import Client
from .util import list_all

DEFAULT_SECRET_CACHE_TTL = 60.0
"""Seconds a value is served from memory by default."""

MAX_SECRET_CACHE_ENTRIES = 1000
"""The most values one client keeps in memory."""


def _copy(res: secret_pb2.AccessSecretVersionResponse) -> secret_pb2.AccessSecretVersionResponse:
    out = secret_pb2.AccessSecretVersionResponse()
    out.CopyFrom(res)
    return out


class SecretClient:
    """1:1 wrapper over SecretService (request and response are the generated protobuf messages).

    ``access_secret_version`` serves a value from memory for ``cache_ttl`` seconds, so a rotation
    or a revoked permission takes up to that long to be seen; ``cache_ttl=0`` turns that off.
    ``add_secret_version`` is not idempotent and is never retried.

    The cache ignores who read a value: use one client per principal, or ``cache_ttl=0`` when the
    credentials differ from call to call.
    """

    def __init__(
        self,
        client: Client,
        *,
        cache_ttl: float = DEFAULT_SECRET_CACHE_TTL,
        clock: Callable[[], float] = time.monotonic,
    ) -> None:
        self._svc = client.service(secret_connect.SecretServiceClient)
        self._ttl = cache_ttl
        self._clock = clock
        self._cache: dict[tuple[str, str, int], tuple[float, secret_pb2.AccessSecretVersionResponse]] = {}
        self._sweeper: asyncio.TimerHandle | None = None

    async def create_secret(self, req: secret_pb2.CreateSecretRequest) -> secret_pb2.Secret:
        return await self._svc.create_secret(req)

    async def get_secret(self, req: secret_pb2.GetSecretRequest) -> secret_pb2.Secret:
        return await self._svc.get_secret(req)

    def list_secrets(self, req: secret_pb2.ListSecretsRequest) -> AsyncGenerator[secret_pb2.Secret, None]:
        return list_all(req, self._svc.list_secrets, lambda res: res.secrets, lambda res: res.next_page_token)

    async def update_secret(self, req: secret_pb2.UpdateSecretRequest) -> secret_pb2.Secret:
        return await self._svc.update_secret(req)

    async def delete_secret(self, req: secret_pb2.DeleteSecretRequest) -> secret_pb2.Secret:
        res = await self._svc.delete_secret(req)
        return res.secret

    async def restore_secret(self, req: secret_pb2.RestoreSecretRequest) -> secret_pb2.Secret:
        return await self._svc.restore_secret(req)

    async def add_secret_version(self, req: secret_pb2.AddSecretVersionRequest) -> secret_pb2.SecretVersion:
        return await self._svc.add_secret_version(req)

    def list_secret_versions(
        self, req: secret_pb2.ListSecretVersionsRequest
    ) -> AsyncGenerator[secret_pb2.SecretVersion, None]:
        return list_all(
            req, self._svc.list_secret_versions, lambda res: res.versions, lambda res: res.next_page_token
        )

    async def enable_secret_version(
        self, req: secret_pb2.EnableSecretVersionRequest
    ) -> secret_pb2.SecretVersion:
        return await self._svc.enable_secret_version(req)

    async def disable_secret_version(
        self, req: secret_pb2.DisableSecretVersionRequest
    ) -> secret_pb2.SecretVersion:
        return await self._svc.disable_secret_version(req)

    async def destroy_secret_version(
        self, req: secret_pb2.DestroySecretVersionRequest
    ) -> secret_pb2.SecretVersion:
        return await self._svc.destroy_secret_version(req)

    async def access_secret_version(
        self, req: secret_pb2.AccessSecretVersionRequest
    ) -> secret_pb2.AccessSecretVersionResponse:
        """Returns the value of the secret called ``req.secret_name`` (version 0 is the latest enabled)."""
        if self._ttl <= 0:
            return await self._svc.access_secret_version(req)
        key = (req.project_id, req.secret_name, req.version)
        # The lifetime counts from the start of the fetch, never from its end.
        start = self._clock()
        hit = self._cache.get(key)
        if hit is not None and start < hit[0]:
            return _copy(hit[1])
        self._cache.pop(key, None)
        res = await self._svc.access_secret_version(req)
        self._store(key, start + self._ttl, _copy(res))
        return res

    def _store(
        self, key: tuple[str, str, int], expires: float, res: secret_pb2.AccessSecretVersionResponse
    ) -> None:
        """Stores a value, dropping the expired ones and, when the cache is full, the one stored
        longest ago."""
        self._drop_expired()
        self._cache.pop(key, None)
        if len(self._cache) >= MAX_SECRET_CACHE_ENTRIES:
            del self._cache[next(iter(self._cache))]
        self._cache[key] = (expires, res)
        self._arm()

    def _drop_expired(self) -> None:
        now = self._clock()
        for k in [k for k, (until, _) in self._cache.items() if now >= until]:
            del self._cache[k]

    def _arm(self) -> None:
        """Keeps one timer on the event loop, so an expired value does not stay in memory."""
        if self._sweeper is not None:
            self._sweeper.cancel()
            self._sweeper = None
        if self._cache:
            delay = min(until for until, _ in self._cache.values()) - self._clock()
            self._sweeper = asyncio.get_running_loop().call_later(max(delay, 0.0), self._sweep)

    def _sweep(self) -> None:
        self._drop_expired()
        self._arm()
