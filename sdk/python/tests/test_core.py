import asyncio
import json
from pathlib import Path

import pytest
from connectrpc.code import Code
from connectrpc.errors import ConnectError

from minerva_paas import Page, is_blocked, is_settled, paginate, poll_until
from minerva_paas.gen.paas.common.v1.status_pb2 import ResourcePhase, ResourceStatus


async def test_poll_times_out_with_deadline_exceeded() -> None:
    async def get() -> int:
        return 0

    with pytest.raises(ConnectError) as e:
        await poll_until(get, lambda v: v == 1, interval=0.01, timeout=0.05)
    assert e.value.code == Code.DEADLINE_EXCEEDED


async def test_poll_uses_default_interval_for_non_positive_values() -> None:
    calls = 0

    async def get() -> int:
        nonlocal calls
        calls += 1
        return calls

    # interval=0 falls back to 2s, so a 0.1s timeout stops after the first get.
    with pytest.raises(ConnectError):
        await poll_until(get, lambda v: False, interval=0, timeout=0.1)
    assert calls == 1


async def test_poll_propagates_cancellation() -> None:
    async def get() -> int:
        return 0

    task = asyncio.create_task(poll_until(get, lambda v: False, interval=0.01))
    await asyncio.sleep(0.03)
    task.cancel()
    with pytest.raises(asyncio.CancelledError):
        await task


async def test_paginate_is_lazy_until_first_item_requested() -> None:
    calls = 0

    async def fetch(token: str) -> Page[int]:
        nonlocal calls
        calls += 1
        return Page([1], "")

    gen = paginate(fetch)
    assert calls == 0
    assert [i async for i in gen] == [1]


@pytest.mark.parametrize("phase", ["AVAILABLE", "FAILED", "STOPPED", "DELETED"])
def test_settled_phases(phase: str) -> None:
    s = ResourceStatus(phase=f"RESOURCE_PHASE_{phase}")
    assert is_settled(s)


def test_in_progress_is_not_settled_and_none_is_not_settled() -> None:
    assert not is_settled(ResourceStatus(phase=ResourcePhase.RESOURCE_PHASE_IN_PROGRESS))
    assert not is_settled(None)


@pytest.mark.parametrize(
    ("phase", "reason", "blocked"),
    [
        (ResourcePhase.RESOURCE_PHASE_IN_PROGRESS, "CrashLoop", True),
        (ResourcePhase.RESOURCE_PHASE_IN_PROGRESS, "ImagePullFailed", True),
        (ResourcePhase.RESOURCE_PHASE_IN_PROGRESS, "Building", False),
        (ResourcePhase.RESOURCE_PHASE_FAILED, "CrashLoop", False),
    ],
)
def test_blocked(phase: ResourcePhase, reason: str, blocked: bool) -> None:
    assert is_blocked(ResourceStatus(phase=phase, reason=reason)) is blocked
    assert not is_blocked(None)


# Golden fixtures shared with the other SDK languages (sdk/testdata/blocked.json).
BLOCKED_CASES = json.loads((Path(__file__).parents[2] / "testdata" / "blocked.json").read_text())["cases"]


@pytest.mark.parametrize("case", BLOCKED_CASES, ids=lambda c: c["name"])
def test_is_blocked_matches_the_shared_fixtures(case: dict[str, object]) -> None:
    phase = f"RESOURCE_PHASE_{case['phase']}"
    assert is_blocked(ResourceStatus(phase=phase, reason=str(case["reason"]))) is case["blocked"]


async def test_poll_names_the_failing_read_when_time_runs_out() -> None:
    async def get() -> int:
        raise ConnectError(Code.UNAVAILABLE, "backend down")

    with pytest.raises(ConnectError) as e:
        await poll_until(get, lambda v: False, interval=0.01, timeout=0.05)
    assert e.value.code == Code.DEADLINE_EXCEEDED
    assert "backend down" in e.value.message
