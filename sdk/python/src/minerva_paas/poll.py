"""Wait until a condition holds (docs/design/sdk-common-behavior.md section 8)."""

from __future__ import annotations

import asyncio
from collections.abc import Awaitable, Callable
from typing import Any

from connectrpc.code import Code
from connectrpc.errors import ConnectError

from minerva_paas.gen.paas.common.v1.status_pb2 import ResourcePhase, ResourceStatus

from .status import is_blocked

DEFAULT_POLL_INTERVAL = 2.0
# A rate limit is not transient: waiting on would spend more of it.
_TRANSIENT = frozenset({Code.UNAVAILABLE, Code.DEADLINE_EXCEEDED})


async def poll_until_gone(
    get: Callable[[], Awaitable[Any]],
    *,
    interval: float | None = None,
    timeout: float | None = None,  # noqa: ASYNC109
) -> None:
    """Waits for a deletion: returns once ``get`` answers ``NOT_FOUND`` or a DELETED status, and
    fails when the deletion is blocked on a person. Any other failure propagates.
    """

    async def read() -> Any:
        try:
            return (await get()).status
        except ConnectError as e:
            if e.code != Code.NOT_FOUND:
                raise
            return ResourceStatus(phase=ResourcePhase.RESOURCE_PHASE_DELETED)

    last = await poll_until(
        read,
        lambda s: s.phase == ResourcePhase.RESOURCE_PHASE_DELETED or is_blocked(s),
        interval=interval,
        timeout=timeout,
    )
    if is_blocked(last):
        raise ConnectError(Code.FAILED_PRECONDITION, f"the deletion is blocked ({last.reason})")


async def poll_until[T](
    get: Callable[[], Awaitable[T]],
    done: Callable[[T], bool],
    *,
    interval: float | None = None,
    timeout: float | None = None,  # noqa: ASYNC109 - a deadline in seconds is the documented API
) -> T:
    """Calls ``get`` until ``done`` accepts its value, waiting ``interval`` seconds between calls
    (2 s by default, also for non-positive values).

    A ``get`` that fails with ``UNAVAILABLE`` or ``DEADLINE_EXCEEDED`` is read again until the wait ends
    (so without ``timeout`` an outage of any length is waited out). Any other failure propagates
    immediately. Cancelling the task raises ``CancelledError`` as usual;
    ``timeout`` (seconds) ends the wait with a ``DEADLINE_EXCEEDED`` ConnectError.
    """
    wait = interval if interval is not None and interval > 0 else DEFAULT_POLL_INTERVAL
    failed: ConnectError | None = None
    try:
        async with asyncio.timeout(timeout) as scope:
            while True:
                try:
                    value = await get()
                except ConnectError as e:
                    if scope.expired():
                        raise TimeoutError from e
                    if e.code not in _TRANSIENT:
                        raise
                    failed = e
                else:
                    if done(value):
                        return value
                    failed = None
                await asyncio.sleep(wait)
    except TimeoutError as e:
        detail = f"; the last read failed: {failed.message}" if failed else ""
        raise ConnectError(Code.DEADLINE_EXCEEDED, f"wait exceeded {timeout}s{detail}") from (failed or e)
