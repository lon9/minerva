"""1:1 wrapper over Registry.

Written once from sdk/typescript/src/services/registry.ts; requests and responses are the protobuf
messages of the generated clients under gen/paas/."""

from __future__ import annotations

from collections.abc import AsyncGenerator

import minerva_paas.gen.paas.registry.v1.registry_connect as registry_connect
import minerva_paas.gen.paas.registry.v1.registry_pb2 as registry_pb2

from ..client import Client
from .util import list_all


class RegistryClient:
    """1:1 wrapper over Registry (request and response are the generated protobuf messages)."""

    def __init__(self, client: Client) -> None:
        self._svc = client.service(registry_connect.RegistryServiceClient)

    def list_repositories(self, req: registry_pb2.ListRepositoriesRequest) -> AsyncGenerator[str, None]:
        return list_all(
            req, self._svc.list_repositories, lambda res: res.repositories, lambda res: res.next_page_token
        )

    def list_tags(self, req: registry_pb2.ListTagsRequest) -> AsyncGenerator[str, None]:
        return list_all(req, self._svc.list_tags, lambda res: res.tags, lambda res: res.next_page_token)

    async def delete_repository(self, req: registry_pb2.DeleteRepositoryRequest) -> int:
        res = await self._svc.delete_repository(req)
        return res.deleted_tag_count

    async def delete_tag(self, req: registry_pb2.DeleteTagRequest) -> None:
        await self._svc.delete_tag(req)
