"""1:1 wrapper over Release.

Written once from sdk/typescript/src/services/release.ts; requests and responses are the protobuf
messages of the generated clients under gen/paas/."""

from __future__ import annotations

from collections.abc import AsyncGenerator

import minerva_paas.gen.paas.release.v1.release_connect as release_connect
import minerva_paas.gen.paas.release.v1.release_pb2 as release_pb2

from ..client import Client
from ..poll import poll_until
from ..status import is_blocked, is_settled
from .util import list_all


class ReleaseClient:
    """1:1 wrapper over Release (request and response are the generated protobuf messages)."""

    def __init__(self, client: Client) -> None:
        self._svc = client.service(release_connect.ReleaseServiceClient)

    async def create_release(self, req: release_pb2.CreateReleaseRequest) -> release_pb2.Release:
        return await self._svc.create_release(req)

    async def get_release(self, req: release_pb2.GetReleaseRequest) -> release_pb2.Release:
        return await self._svc.get_release(req)

    def list_releases(
        self, req: release_pb2.ListReleasesRequest
    ) -> AsyncGenerator[release_pb2.Release, None]:
        return list_all(
            req, self._svc.list_releases, lambda res: res.releases, lambda res: res.next_page_token
        )

    async def promote_release(self, req: release_pb2.PromoteReleaseRequest) -> release_pb2.Release:
        return await self._svc.promote_release(req)

    async def rollback_release(self, req: release_pb2.RollbackReleaseRequest) -> release_pb2.Release:
        return await self._svc.rollback_release(req)

    async def wait_release(
        self,
        req: release_pb2.GetReleaseRequest,
        *,
        interval: float | None = None,
        timeout: float | None = None,  # noqa: ASYNC109
    ) -> release_pb2.Release:
        """Waits until the release settles (Available/Failed/Stopped), or is blocked on something only the
        user can fix (NonRootRequired, ImagePullFailed, ...). Call it after ``promote_release``; a Failed
        release is returned, not raised."""
        return await poll_until(
            lambda: self.get_release(req),
            lambda r: is_settled(r.status) or is_blocked(r.status),
            interval=interval,
            timeout=timeout,
        )
