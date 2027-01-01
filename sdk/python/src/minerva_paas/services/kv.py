"""1:1 wrapper over KVService.

Written once from sdk/typescript/src/services/kv.ts; requests and responses are the protobuf
messages of the generated clients under gen/paas/."""

from __future__ import annotations

from collections.abc import AsyncGenerator

import minerva_paas.gen.paas.kv.v1.kv_connect as kv_connect
import minerva_paas.gen.paas.kv.v1.kv_pb2 as kv_pb2

from ..client import Client
from ..poll import poll_until, poll_until_gone
from ..status import is_settled
from .util import DEFAULT_CREATE_RETRY, RetryOptions, list_all, retry_unavailable


class KvClient:
    """1:1 wrapper over KVService (request and response are the generated protobuf messages)."""

    def __init__(self, client: Client, *, create_retry: RetryOptions = DEFAULT_CREATE_RETRY) -> None:
        self._retry = create_retry
        self._svc = client.service(kv_connect.KVServiceClient)

    async def create_k_v_store(self, req: kv_pb2.CreateKVStoreRequest) -> kv_pb2.KVStore:
        return await retry_unavailable(lambda: self._svc.create_k_v_store(req), self._retry)

    async def get_k_v_store(self, req: kv_pb2.GetKVStoreRequest) -> kv_pb2.KVStore:
        return await self._svc.get_k_v_store(req)

    async def wait_kv_store_deleted(
        self,
        req: kv_pb2.GetKVStoreRequest,
        *,
        interval: float | None = None,
        timeout: float | None = None,  # noqa: ASYNC109
    ) -> None:
        """Waits until it is gone; fails when the deletion is blocked."""
        await poll_until_gone(lambda: self.get_k_v_store(req), interval=interval, timeout=timeout)

    def list_k_v_stores(self, req: kv_pb2.ListKVStoresRequest) -> AsyncGenerator[kv_pb2.KVStore, None]:
        return list_all(
            req, self._svc.list_k_v_stores, lambda res: res.kv_stores, lambda res: res.next_page_token
        )

    async def update_k_v_store(self, req: kv_pb2.UpdateKVStoreRequest) -> kv_pb2.KVStore:
        return await self._svc.update_k_v_store(req)

    async def delete_k_v_store(self, req: kv_pb2.DeleteKVStoreRequest) -> kv_pb2.DeleteKVStoreResponse:
        return await self._svc.delete_k_v_store(req)

    async def stop_k_v_store(self, req: kv_pb2.StopKVStoreRequest) -> kv_pb2.KVStore:
        return await self._svc.stop_k_v_store(req)

    async def start_k_v_store(self, req: kv_pb2.StartKVStoreRequest) -> kv_pb2.KVStore:
        return await self._svc.start_k_v_store(req)

    async def get_connection_info(self, req: kv_pb2.GetConnectionInfoRequest) -> kv_pb2.ConnectionInfo:
        return await self._svc.get_connection_info(req)

    async def read_k_v_credentials(self, req: kv_pb2.ReadKVCredentialsRequest) -> kv_pb2.KVCredentials:
        return await self._svc.read_k_v_credentials(req)

    async def rotate_k_v_credentials(
        self, req: kv_pb2.RotateKVCredentialsRequest
    ) -> kv_pb2.RotateKVCredentialsResponse:
        return await self._svc.rotate_k_v_credentials(req)

    async def wait_kv_store(
        self,
        req: kv_pb2.GetKVStoreRequest,
        *,
        interval: float | None = None,
        timeout: float | None = None,  # noqa: ASYNC109
    ) -> kv_pb2.KVStore:
        """Waits until the KVStore settles (Available/Failed/Stopped/Deleted) and returns it."""
        return await poll_until(
            lambda: self.get_k_v_store(req),
            lambda k: is_settled(k.status),
            interval=interval,
            timeout=timeout,
        )
