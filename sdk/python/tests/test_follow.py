"""A follow the server ends is opened again, without yielding anything twice."""

from __future__ import annotations

from collections.abc import AsyncIterator
from typing import Any, cast

import pytest
from connectrpc.code import Code
from connectrpc.errors import ConnectError

import minerva_paas.follow
import minerva_paas.gen.paas.build.v1.build_pb2 as build_pb2
import minerva_paas.gen.paas.workloadobs.v1.workloadobs_pb2 as workloadobs_pb2
from minerva_paas.client import Client
from minerva_paas.services import BuildClient, WorkloadobsClient

CUT = ConnectError(Code.DEADLINE_EXCEEDED, "follow again")


class Streams:
    """A service whose n-th stream yields the n-th script, raising where it says."""

    def __init__(self, *scripts: list[Any]) -> None:
        self.scripts = list(scripts)
        self.requests: list[Any] = []

    def service(self, _: type) -> Streams:
        return self

    def _next(self, req: Any) -> AsyncIterator[Any]:
        self.requests.append(req)
        script = self.scripts[min(len(self.requests), len(self.scripts)) - 1]

        async def stream() -> AsyncIterator[Any]:
            for item in script:
                if isinstance(item, Exception):
                    raise item
                yield item

        return stream()

    follow_build_logs = get_workload_logs = _next


@pytest.fixture(autouse=True)
def no_delay(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setattr(minerva_paas.follow, "RETRY_DELAY", 0.0)


def chunk(content: str) -> build_pb2.FollowBuildLogsResponse:
    return build_pb2.FollowBuildLogsResponse(content=content)


def entry(seconds: int, message: str) -> workloadobs_pb2.LogEntry:
    e = workloadobs_pb2.LogEntry(pod="p", message=message)
    e.time.seconds = seconds
    return e


async def test_a_build_log_resumes_without_repeating_what_was_received() -> None:
    fake = Streams([chunk("one\n"), CUT], [chunk("one\ntwo\n")])
    builds = BuildClient(cast(Client, fake))

    got = [c async for c in builds.follow_build_logs(build_pb2.FollowBuildLogsRequest())]

    assert "".join(got) == "one\ntwo\n"
    assert len(fake.requests) == 2


async def test_gives_up_when_streams_keep_ending_with_nothing_new() -> None:
    fake = Streams([CUT])
    builds = BuildClient(cast(Client, fake))

    with pytest.raises(ConnectError):
        async for _ in builds.follow_build_logs(build_pb2.FollowBuildLogsRequest()):
            pass

    assert len(fake.requests) == 3


async def test_workload_logs_read_the_last_seconds_again_and_repeat_nothing() -> None:
    fake = Streams(
        [entry(100, "a"), entry(120, "x"), entry(140, "b"), CUT],
        # "late" was written before "b" and ingested after it.
        [entry(120, "x"), entry(130, "late"), entry(140, "b"), entry(140, "same time, new"), entry(141, "c")],
    )
    logs = WorkloadobsClient(cast(Client, fake))
    req = workloadobs_pb2.GetWorkloadLogsRequest(follow=True, limit=10)

    got = [e.message async for e in logs.get_workload_logs(req)]

    assert got == ["a", "x", "b", "late", "same time, new", "c"]
    assert fake.requests[1].start_time.seconds == 110
    # The lines written between the two streams are not cut to the first read's limit.
    assert [r.limit for r in fake.requests] == [10, 2**31 - 1]
    assert not req.HasField("start_time"), "the caller's request is left as it was"


async def test_workload_logs_are_not_read_behind_the_first_entry_received() -> None:
    fake = Streams([entry(100, "a"), CUT], [entry(100, "a")])
    logs = WorkloadobsClient(cast(Client, fake))
    req = workloadobs_pb2.GetWorkloadLogsRequest(follow=True, limit=1)

    got = [e.message async for e in logs.get_workload_logs(req)]

    assert got == ["a"]
    assert fake.requests[1].start_time.seconds == 100
