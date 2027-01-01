"""1:1 wrapper over Metering.

Written once from sdk/typescript/src/services/metering.ts; requests and responses are the protobuf
messages of the generated clients under gen/paas/."""

from __future__ import annotations

import minerva_paas.gen.paas.metering.v1.metering_connect as metering_connect
import minerva_paas.gen.paas.metering.v1.metering_pb2 as metering_pb2

from ..client import Client


class MeteringClient:
    """1:1 wrapper over Metering (request and response are the generated protobuf messages)."""

    def __init__(self, client: Client) -> None:
        self._svc = client.service(metering_connect.MeteringServiceClient)

    async def get_project_usage(
        self, req: metering_pb2.GetProjectUsageRequest
    ) -> metering_pb2.GetProjectUsageResponse:
        return await self._svc.get_project_usage(req)

    async def get_organization_project_usage(
        self, req: metering_pb2.GetOrganizationProjectUsageRequest
    ) -> metering_pb2.GetProjectUsageResponse:
        return await self._svc.get_organization_project_usage(req)

    async def list_meters(self, req: metering_pb2.ListMetersRequest) -> list[metering_pb2.Meter]:
        res = await self._svc.list_meters(req)
        return list(res.meters)
