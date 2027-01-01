"""1:1 wrapper over Config.

Written once from sdk/typescript/src/services/config.ts; requests and responses are the protobuf
messages of the generated clients under gen/paas/."""

from __future__ import annotations

from collections.abc import AsyncGenerator

import minerva_paas.gen.paas.config.v1.config_connect as config_connect
import minerva_paas.gen.paas.config.v1.config_pb2 as config_pb2

from ..client import Client
from .util import list_all


class ConfigClient:
    """1:1 wrapper over Config. Secret values are write-only: responses carry key names only."""

    def __init__(self, client: Client) -> None:
        self._svc = client.service(config_connect.ConfigServiceClient)

    async def create_config_revision(
        self, req: config_pb2.CreateConfigRevisionRequest
    ) -> config_pb2.ConfigRevision:
        return await self._svc.create_config_revision(req)

    async def get_config_revision(
        self, req: config_pb2.GetConfigRevisionRequest
    ) -> config_pb2.ConfigRevision:
        return await self._svc.get_config_revision(req)

    def list_config_revisions(
        self, req: config_pb2.ListConfigRevisionsRequest
    ) -> AsyncGenerator[config_pb2.ConfigRevision, None]:
        return list_all(
            req,
            self._svc.list_config_revisions,
            lambda res: res.config_revisions,
            lambda res: res.next_page_token,
        )

    async def delete_config_revision(self, req: config_pb2.DeleteConfigRevisionRequest) -> None:
        """Fails with FAILED_PRECONDITION while a Release still references the revision."""
        await self._svc.delete_config_revision(req)
