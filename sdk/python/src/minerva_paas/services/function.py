"""1:1 wrapper over Function.

Written once from sdk/typescript/src/services/function.ts; requests and responses are the protobuf
messages of the generated clients under gen/paas/."""

from __future__ import annotations

from collections.abc import AsyncGenerator

import minerva_paas.gen.paas.function.v1.function_connect as function_connect
import minerva_paas.gen.paas.function.v1.function_pb2 as function_pb2

from ..client import Client
from ..poll import poll_until
from ..status import is_settled
from .util import DEFAULT_CREATE_RETRY, RetryOptions, list_all, retry_unavailable


class FunctionClient:
    """1:1 wrapper over Function (request and response are the generated protobuf messages)."""

    def __init__(self, client: Client, *, create_retry: RetryOptions = DEFAULT_CREATE_RETRY) -> None:
        self._retry = create_retry
        self._svc = client.service(function_connect.FunctionServiceClient)

    async def create_function(self, req: function_pb2.CreateFunctionRequest) -> function_pb2.Function:
        return await retry_unavailable(lambda: self._svc.create_function(req), self._retry)

    async def get_function(self, req: function_pb2.GetFunctionRequest) -> function_pb2.Function:
        return await self._svc.get_function(req)

    def list_functions(
        self, req: function_pb2.ListFunctionsRequest
    ) -> AsyncGenerator[function_pb2.Function, None]:
        return list_all(
            req, self._svc.list_functions, lambda res: res.functions, lambda res: res.next_page_token
        )

    async def update_function(self, req: function_pb2.UpdateFunctionRequest) -> function_pb2.Function:
        return await self._svc.update_function(req)

    async def delete_function(self, req: function_pb2.DeleteFunctionRequest) -> None:
        await self._svc.delete_function(req)

    async def create_function_version(
        self, req: function_pb2.CreateFunctionVersionRequest
    ) -> function_pb2.FunctionVersion:
        return await self._svc.create_function_version(req)

    async def get_function_version(
        self, req: function_pb2.GetFunctionVersionRequest
    ) -> function_pb2.FunctionVersion:
        return await self._svc.get_function_version(req)

    def list_function_versions(
        self, req: function_pb2.ListFunctionVersionsRequest
    ) -> AsyncGenerator[function_pb2.FunctionVersion, None]:
        return list_all(
            req, self._svc.list_function_versions, lambda res: res.versions, lambda res: res.next_page_token
        )

    async def activate_function_version(
        self, req: function_pb2.ActivateFunctionVersionRequest
    ) -> function_pb2.Function:
        return await self._svc.activate_function_version(req)

    async def deploy_function(
        self, req: function_pb2.DeployFunctionRequest
    ) -> function_pb2.DeployFunctionResponse:
        return await self._svc.deploy_function(req)

    async def get_function_source(
        self, req: function_pb2.GetFunctionSourceRequest
    ) -> function_pb2.GetFunctionSourceResponse:
        return await self._svc.get_function_source(req)

    async def invoke_function(
        self, req: function_pb2.InvokeFunctionRequest
    ) -> function_pb2.InvokeFunctionResponse:
        return await self._svc.invoke_function(req)

    async def wait_function_version(
        self,
        req: function_pb2.ListFunctionVersionsRequest,
        build_id: str,
        *,
        interval: float | None = None,
        timeout: float | None = None,  # noqa: ASYNC109 - seconds, as in poll_until
    ) -> function_pb2.FunctionVersion | None:
        """Waits until the version built by ``build_id`` settles (Available/Failed/Stopped/Deleted) and
        returns it. The version does not exist until the build creates it, so "not listed yet" keeps
        waiting."""

        async def find() -> function_pb2.FunctionVersion | None:
            async for v in self.list_function_versions(req):
                if v.build_id == build_id:
                    return v
            return None

        return await poll_until(
            find, lambda v: v is not None and is_settled(v.status), interval=interval, timeout=timeout
        )
