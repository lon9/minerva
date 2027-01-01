"""Entry point of the SDK: a Connect client factory with bearer auth and a default deadline."""

from __future__ import annotations

import asyncio
from collections.abc import Awaitable, Callable
from typing import Any, Protocol, TypeVar, cast

from connectrpc.code import Code
from connectrpc.errors import ConnectError
from connectrpc.interceptor import Interceptor
from connectrpc.request import RequestContext

from .endpoint import parse_endpoint

# Deadline given to a unary call that has none (docs/design/sdk-common-behavior.md section 6).
DEFAULT_CALL_TIMEOUT = 30.0

C = TypeVar("C")


class TokenSource(Protocol):
    """Resolves a valid bearer access token on demand; called once per RPC (per stream open)."""

    async def token(self) -> str: ...


class _Deadline:
    """Bounds a unary call that has no deadline of its own. Streams are never bounded."""

    def __init__(self, seconds: float) -> None:
        self._seconds = seconds

    async def intercept_unary(
        self,
        call_next: Callable[[Any, RequestContext[Any, Any]], Awaitable[Any]],
        request: Any,
        ctx: RequestContext[Any, Any],
    ) -> Any:
        if ctx.timeout_ms() is not None:
            return await call_next(request, ctx)
        bound = asyncio.timeout(self._seconds)
        try:
            async with bound:
                return await call_next(request, ctx)
        except (TimeoutError, ConnectError) as e:
            # The client library reports our own abort as CANCELED; the deadline is DEADLINE_EXCEEDED.
            if bound.expired():
                raise ConnectError(Code.DEADLINE_EXCEEDED, f"call exceeded {self._seconds}s") from e
            raise


class _Bearer:
    """Adds ``authorization: Bearer <token>`` once per RPC; a token failure is an RPC error (section 6)."""

    def __init__(self, token: str | None, source: TokenSource | None) -> None:
        self._token = token
        self._source = source

    async def on_start(self, ctx: RequestContext[Any, Any]) -> None:
        token = self._token if self._source is None else await self._resolve(self._source)
        if token:
            ctx.request_headers()["authorization"] = f"Bearer {token}"

    async def on_end(self, token: None, ctx: RequestContext[Any, Any], error: Exception | None) -> None:
        return

    @staticmethod
    async def _resolve(source: TokenSource) -> str:
        try:
            return await source.token()
        except ConnectError as e:
            # Already-coded errors (e.g. unavailable) keep their code.
            raise ConnectError(e.code, f"resolve credentials: {e.message}") from e
        except Exception as e:  # noqa: BLE001 - anything else means the credential was not usable
            raise ConnectError(Code.UNAUTHENTICATED, f"resolve credentials: {e}") from e


class _Deferred:
    """Builds a generated client on its first use.

    The HTTP client inside it does not survive a fork, and a server may import the application and then fork
    the process that serves (gunicorn, so the Functions Framework too): a client built during the import
    would never get an answer there.
    """

    def __init__(self, build: Callable[[], Any]) -> None:
        self._build = build
        self._built: Any = None

    def __getattr__(self, name: str) -> Any:
        if self._built is None:
            self._built = self._build()
        return getattr(self._built, name)


class Client:
    """Builds typed service clients that share the endpoint, bearer auth and default deadline."""

    def __init__(
        self,
        endpoint: str,
        *,
        token: str | None = None,
        token_source: TokenSource | None = None,
        call_timeout: float = DEFAULT_CALL_TIMEOUT,
    ) -> None:
        """``token`` is a fixed bearer token and is ignored when ``token_source`` is set."""
        self._address = parse_endpoint(endpoint).base_url
        self._interceptors: list[Interceptor] = [_Deadline(call_timeout), _Bearer(token, token_source)]
        self._clients: list[Any] = []

    def service(self, client_class: type[C]) -> C:
        """Builds a generated ``XxxServiceClient`` (see ``minerva_paas.gen.paas``)."""

        def build() -> C:
            client = client_class(self._address, interceptors=self._interceptors)  # type: ignore[call-arg]
            self._clients.append(client)
            return client

        return cast(C, _Deferred(build))

    async def aclose(self) -> None:
        for client in self._clients:
            await client.close()
        self._clients.clear()

    async def __aenter__(self) -> Client:
        return self

    async def __aexit__(self, *exc: object) -> None:
        await self.aclose()
