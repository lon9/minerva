"""Reopening a log stream the server ended on purpose.

A server ends a follow with the access token that opened it (ADR-0139) and at its maximum
duration, both with ``DEADLINE_EXCEEDED``.
"""

from __future__ import annotations

import asyncio
import time
from collections.abc import AsyncGenerator, AsyncIterator, Callable
from contextlib import aclosing

from connectrpc.code import Code
from connectrpc.errors import ConnectError

RETRY_DELAY = 1.0
# A stream that ends sooner than this with nothing new made no progress.
SHORT_STREAM = 5.0
MAX_STALLS = 3


async def follow_again[T](open_stream: Callable[[], AsyncIterator[T]]) -> AsyncGenerator[T, None]:
    """Reads ``open_stream()`` and opens it again while the server ends it.

    ``open_stream`` yields only what has not been received yet.
    """
    stalls = 0
    while True:
        started = time.monotonic()
        received = False
        try:
            async with aclosing(open_stream()) as stream:  # type: ignore[type-var]
                async for item in stream:
                    received = True
                    yield item
            return
        except ConnectError as e:
            if e.code != Code.DEADLINE_EXCEEDED:
                raise
            if received or time.monotonic() - started >= SHORT_STREAM:
                stalls = 0
            else:
                stalls += 1
                if stalls >= MAX_STALLS:
                    raise
        await asyncio.sleep(RETRY_DELAY)
