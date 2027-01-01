"""1:1 wrapper over Workloadobs.

Written once from sdk/typescript/src/services/workloadobs.ts; requests and responses are the protobuf
messages of the generated clients under gen/paas/."""

from __future__ import annotations

from collections import Counter
from collections.abc import AsyncGenerator, AsyncIterator
from contextlib import aclosing

import minerva_paas.gen.paas.workloadobs.v1.workloadobs_connect as workloadobs_connect
import minerva_paas.gen.paas.workloadobs.v1.workloadobs_pb2 as workloadobs_pb2

from ..client import Client
from ..follow import follow_again

# The limit is for the first read. A later one takes all that was written since; the server caps it.
NO_LIMIT = 2**31 - 1


# How far behind the newest entry a cut follow reads again, for a line written earlier and
# ingested later. It is the server's own lag window.
RESUME_OVERLAP_NANOS = 30 * 10**9
# The least number of remembered entries worth pruning.
PRUNE_POINT = 1024

_Key = tuple[int, str, str, str]


def _key(e: workloadobs_pb2.LogEntry) -> _Key:
    return (e.time.ToNanoseconds(), e.pod, e.container, e.message)


class _RecentEntries:
    """The entries within the overlap of the newest one: reading again from there gets them once
    more."""

    def __init__(self) -> None:
        self._first: int | None = None
        self._newest = 0
        self._kept: list[_Key] = []
        self._prune_at = PRUNE_POINT

    def add(self, e: workloadobs_pb2.LogEntry) -> None:
        key = _key(e)
        if self._first is None:
            self._first, self._newest = key[0], key[0]
        self._newest = max(self._newest, key[0])
        self._kept.append(key)
        if len(self._kept) >= self._prune_at:
            self._prune()
            self._prune_at = max(2 * len(self._kept), PRUNE_POINT)

    def start(self) -> int | None:
        """Where the next stream starts, in nanoseconds: not behind the first entry, so a first
        read cut at its limit does not get older lines later."""
        if self._first is None:
            return None
        return max(self._newest - RESUME_OVERLAP_NANOS, self._first)

    def _prune(self) -> None:
        start = self.start()
        if start is not None:
            self._kept = [k for k in self._kept if k[0] >= start]

    def replayed(self) -> Counter[_Key]:
        """What the next stream is expected to repeat."""
        self._prune()
        return Counter(self._kept)


class WorkloadobsClient:
    """1:1 wrapper over Workloadobs (request and response are the generated protobuf messages)."""

    def __init__(self, client: Client) -> None:
        self._svc = client.service(workloadobs_connect.WorkloadObservabilityServiceClient)

    def get_workload_logs(
        self, req: workloadobs_pb2.GetWorkloadLogsRequest
    ) -> AsyncIterator[workloadobs_pb2.LogEntry]:
        """Log entries, oldest first. With ``follow``, a stream the server ends is followed again
        from 30s before the newest entry, yielding no entry twice."""
        if not req.follow:
            return self._svc.get_workload_logs(req)
        return self._follow(req)

    async def _follow(
        self, req: workloadobs_pb2.GetWorkloadLogsRequest
    ) -> AsyncGenerator[workloadobs_pb2.LogEntry, None]:
        recent = _RecentEntries()
        opened = False

        async def open_stream() -> AsyncGenerator[workloadobs_pb2.LogEntry, None]:
            nonlocal opened
            next_req = req
            if opened:
                next_req = workloadobs_pb2.GetWorkloadLogsRequest()
                next_req.CopyFrom(req)
                next_req.limit = NO_LIMIT
                start = recent.start()
                if start is not None:
                    next_req.start_time.FromNanoseconds(start)
            opened = True
            repeated = recent.replayed()
            async for e in self._svc.get_workload_logs(next_req):
                key = _key(e)
                if repeated[key]:
                    repeated[key] -= 1
                    continue
                recent.add(e)
                yield e

        async with aclosing(follow_again(open_stream)) as entries:
            async for entry in entries:
                yield entry

    async def query_workload_logs(
        self, req: workloadobs_pb2.QueryWorkloadLogsRequest
    ) -> list[workloadobs_pb2.LogEntry]:
        res = await self._svc.query_workload_logs(req)
        return list(res.entries)

    async def get_workload_metrics(
        self, req: workloadobs_pb2.GetWorkloadMetricsRequest
    ) -> list[workloadobs_pb2.MetricPoint]:
        res = await self._svc.get_workload_metrics(req)
        return list(res.points)
