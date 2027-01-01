"""Helpers shared by the service wrappers."""

from __future__ import annotations

import asyncio
from collections.abc import AsyncGenerator, Awaitable, Callable, Sequence
from dataclasses import dataclass

from connectrpc.code import Code
from connectrpc.errors import ConnectError
from google.protobuf.message import Message

from ..paging import Page, paginate


@dataclass(frozen=True)
class RetryOptions:
    """``attempts`` counts the first call too (>= 1)."""

    attempts: int = 5
    backoff: float = 1.0  # seconds


def list_all[Req: Message, Res, Item](
    req: Req,
    fetch: Callable[[Req], Awaitable[Res]],
    items: Callable[[Res], Sequence[Item]],
    next_token: Callable[[Res], str],
) -> AsyncGenerator[Item, None]:
    """Lazily iterates a ``page_token`` List RPC (section 7). ``req`` is copied, never modified."""

    async def fetch_page(page_token: str) -> Page[Item]:
        r = type(req)()
        r.CopyFrom(req)
        r.page_token = page_token  # type: ignore[attr-defined]  # every List request has one
        res = await fetch(r)
        return Page(items(res), next_token(res))

    return paginate(fetch_page)


async def retry_unavailable[T](call: Callable[[], Awaitable[T]], options: RetryOptions) -> T:
    """Re-runs ``call`` while the server answers UNAVAILABLE, then re-raises the last error.

    Create RPCs use it because an Environment's Namespace may not exist yet (same defaults as sdk/go).
    """
    total = max(options.attempts, 1)
    attempt = 1
    while True:
        try:
            return await call()
        except ConnectError as e:
            if attempt >= total or e.code != Code.UNAVAILABLE:
                raise
        attempt += 1
        await asyncio.sleep(options.backoff)


# The first Create in an Environment answers UNAVAILABLE until the Orchestrator has made the
# Namespace (a few seconds), so Create calls retry (same defaults as sdk/go).
DEFAULT_CREATE_RETRY = RetryOptions(attempts=5, backoff=1.0)
