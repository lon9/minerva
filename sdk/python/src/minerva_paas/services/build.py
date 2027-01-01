"""1:1 wrapper over Build.

Written once from sdk/typescript/src/services/build.ts; requests and responses are the protobuf
messages of the generated clients under gen/paas/."""

from __future__ import annotations

from collections.abc import AsyncGenerator
from contextlib import aclosing

import minerva_paas.gen.paas.build.v1.build_connect as build_connect
import minerva_paas.gen.paas.build.v1.build_pb2 as build_pb2

from ..client import Client
from ..follow import follow_again
from ..poll import poll_until
from ..status import is_settled
from .util import list_all


class BuildClient:
    """1:1 wrapper over Build (request and response are the generated protobuf messages)."""

    def __init__(self, client: Client) -> None:
        self._svc = client.service(build_connect.BuildServiceClient)

    async def create_source_upload(self, req: build_pb2.CreateSourceUploadRequest) -> build_pb2.SourceUpload:
        return await self._svc.create_source_upload(req)

    async def trigger_build(self, req: build_pb2.TriggerBuildRequest) -> build_pb2.Build:
        return await self._svc.trigger_build(req)

    async def get_build(self, req: build_pb2.GetBuildRequest) -> build_pb2.Build:
        return await self._svc.get_build(req)

    async def cancel_build(self, req: build_pb2.CancelBuildRequest) -> build_pb2.Build:
        return await self._svc.cancel_build(req)

    def list_builds(self, req: build_pb2.ListBuildsRequest) -> AsyncGenerator[build_pb2.Build, None]:
        return list_all(req, self._svc.list_builds, lambda res: res.builds, lambda res: res.next_page_token)

    async def get_build_logs(self, req: build_pb2.GetBuildLogsRequest) -> str:
        res = await self._svc.get_build_logs(req)
        return res.content

    async def follow_build_logs(self, req: build_pb2.FollowBuildLogsRequest) -> AsyncGenerator[str, None]:
        """Streams log chunks until the build ends; leaving the loop (``aclose()``) closes the stream.

        A stream the server ends before the build does is followed again, yielding only new text.
        """
        received = 0

        async def open_stream() -> AsyncGenerator[str, None]:
            nonlocal received
            skip = received  # every stream starts at the beginning of the log
            async for chunk in self._svc.follow_build_logs(req):
                seen = min(skip, len(chunk.content))
                skip -= seen
                if seen and seen == len(chunk.content):
                    continue
                received += len(chunk.content) - seen
                yield chunk.content[seen:]

        async with aclosing(follow_again(open_stream)) as pieces:
            async for piece in pieces:
                yield piece

    async def wait_build(
        self,
        req: build_pb2.GetBuildRequest,
        *,
        interval: float | None = None,
        timeout: float | None = None,  # noqa: ASYNC109
    ) -> build_pb2.Build:
        """Waits until the build settles (Available/Failed/Stopped) and returns it, also when it Failed."""
        return await poll_until(
            lambda: self.get_build(req), lambda b: is_settled(b.status), interval=interval, timeout=timeout
        )
