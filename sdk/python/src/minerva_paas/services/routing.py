"""1:1 wrapper over Routing.

Written once from sdk/typescript/src/services/routing.ts; requests and responses are the protobuf
messages of the generated clients under gen/paas/."""

from __future__ import annotations

from collections.abc import AsyncGenerator

import minerva_paas.gen.paas.common.v1.limits_pb2 as limits_pb2
import minerva_paas.gen.paas.routing.v1.routing_connect as routing_connect
import minerva_paas.gen.paas.routing.v1.routing_pb2 as routing_pb2

from ..client import Client
from ..poll import poll_until
from ..status import is_blocked, is_settled
from .util import list_all


class RoutingClient:
    """1:1 wrapper over Routing (request and response are the generated protobuf messages)."""

    def __init__(self, client: Client) -> None:
        self._svc = client.service(routing_connect.RoutingServiceClient)

    async def create_custom_domain(
        self, req: routing_pb2.CreateCustomDomainRequest
    ) -> routing_pb2.CustomDomain:
        return await self._svc.create_custom_domain(req)

    async def get_custom_domain(self, req: routing_pb2.GetCustomDomainRequest) -> routing_pb2.CustomDomain:
        return await self._svc.get_custom_domain(req)

    async def wait_custom_domain(
        self,
        req: routing_pb2.GetCustomDomainRequest,
        *,
        interval: float | None = None,
        timeout: float | None = None,  # noqa: ASYNC109
    ) -> routing_pb2.CustomDomain:
        """Waits until the domain settles. It stays in progress until its DNS records are published."""
        return await poll_until(
            lambda: self.get_custom_domain(req),
            lambda r: is_settled(r.status) or is_blocked(r.status),
            interval=interval,
            timeout=timeout,
        )

    def list_custom_domains(
        self, req: routing_pb2.ListCustomDomainsRequest
    ) -> AsyncGenerator[routing_pb2.CustomDomain, None]:
        return list_all(
            req,
            self._svc.list_custom_domains,
            lambda res: res.custom_domains,
            lambda res: res.next_page_token,
        )

    async def update_custom_domain(
        self, req: routing_pb2.UpdateCustomDomainRequest
    ) -> routing_pb2.CustomDomain:
        return await self._svc.update_custom_domain(req)

    async def verify_custom_domain(
        self, req: routing_pb2.VerifyCustomDomainRequest
    ) -> routing_pb2.CustomDomain:
        return await self._svc.verify_custom_domain(req)

    async def delete_custom_domain(
        self, req: routing_pb2.DeleteCustomDomainRequest
    ) -> routing_pb2.CustomDomain:
        res = await self._svc.delete_custom_domain(req)
        return res.custom_domain

    async def get_limits(self, req: routing_pb2.GetLimitsRequest) -> list[limits_pb2.ResourceLimit]:
        res = await self._svc.get_limits(req)
        return list(res.limits)
