"""1:1 wrapper over Storage.

Written once from sdk/typescript/src/services/storage.ts; requests and responses are the protobuf
messages of the generated clients under gen/paas/."""

from __future__ import annotations

from collections.abc import AsyncGenerator

import minerva_paas.gen.paas.common.v1.limits_pb2 as limits_pb2
import minerva_paas.gen.paas.storage.v1.storage_connect as storage_connect
import minerva_paas.gen.paas.storage.v1.storage_pb2 as storage_pb2

from ..client import Client
from ..poll import poll_until
from ..status import is_blocked, is_settled
from .util import list_all


class StorageClient:
    """1:1 wrapper over Storage (request and response are the generated protobuf messages)."""

    def __init__(self, client: Client) -> None:
        self._svc = client.service(storage_connect.StorageServiceClient)

    async def create_bucket(self, req: storage_pb2.CreateBucketRequest) -> storage_pb2.Bucket:
        return await self._svc.create_bucket(req)

    async def get_bucket(self, req: storage_pb2.GetBucketRequest) -> storage_pb2.Bucket:
        return await self._svc.get_bucket(req)

    async def wait_bucket(
        self,
        req: storage_pb2.GetBucketRequest,
        *,
        interval: float | None = None,
        timeout: float | None = None,  # noqa: ASYNC109
    ) -> storage_pb2.Bucket:
        """Waits until the Bucket settles or is blocked."""
        return await poll_until(
            lambda: self.get_bucket(req),
            lambda r: is_settled(r.status) or is_blocked(r.status),
            interval=interval,
            timeout=timeout,
        )

    def list_buckets(self, req: storage_pb2.ListBucketsRequest) -> AsyncGenerator[storage_pb2.Bucket, None]:
        return list_all(req, self._svc.list_buckets, lambda res: res.buckets, lambda res: res.next_page_token)

    async def update_bucket(self, req: storage_pb2.UpdateBucketRequest) -> storage_pb2.Bucket:
        return await self._svc.update_bucket(req)

    async def delete_bucket(self, req: storage_pb2.DeleteBucketRequest) -> storage_pb2.Bucket:
        res = await self._svc.delete_bucket(req)
        return res.bucket

    async def restore_bucket(self, req: storage_pb2.RestoreBucketRequest) -> storage_pb2.Bucket:
        return await self._svc.restore_bucket(req)

    async def get_storage_credentials(
        self, req: storage_pb2.GetStorageCredentialsRequest
    ) -> storage_pb2.GetStorageCredentialsResponse:
        return await self._svc.get_storage_credentials(req)

    async def put_object(self, req: storage_pb2.PutObjectRequest) -> storage_pb2.ObjectInfo:
        res = await self._svc.put_object(req)
        return res.object

    async def get_object(self, req: storage_pb2.GetObjectRequest) -> storage_pb2.GetObjectResponse:
        return await self._svc.get_object(req)

    def list_objects(
        self, req: storage_pb2.ListObjectsRequest
    ) -> AsyncGenerator[storage_pb2.ObjectInfo, None]:
        return list_all(req, self._svc.list_objects, lambda res: res.objects, lambda res: res.next_page_token)

    async def get_limits(self, req: storage_pb2.GetLimitsRequest) -> list[limits_pb2.ResourceLimit]:
        res = await self._svc.get_limits(req)
        return list(res.limits)
