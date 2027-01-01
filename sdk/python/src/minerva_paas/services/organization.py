"""1:1 wrapper over Organization.

Written once from sdk/typescript/src/services/organization.ts; requests and responses are the protobuf
messages of the generated clients under gen/paas/."""

from __future__ import annotations

from collections.abc import AsyncGenerator

import minerva_paas.gen.paas.organization.v1.organization_connect as organization_connect
import minerva_paas.gen.paas.organization.v1.organization_pb2 as organization_pb2

from ..client import Client
from .util import list_all


class OrganizationClient:
    """1:1 wrapper over Organization (request and response are the generated protobuf messages)."""

    def __init__(self, client: Client) -> None:
        self._svc = client.service(organization_connect.OrganizationServiceClient)

    async def create_organization(
        self, req: organization_pb2.CreateOrganizationRequest
    ) -> organization_pb2.Organization:
        return await self._svc.create_organization(req)

    async def get_organization(
        self, req: organization_pb2.GetOrganizationRequest
    ) -> organization_pb2.Organization:
        return await self._svc.get_organization(req)

    def list_organizations(
        self, req: organization_pb2.ListOrganizationsRequest | None = None
    ) -> AsyncGenerator[organization_pb2.Organization, None]:
        return list_all(
            req or organization_pb2.ListOrganizationsRequest(),
            self._svc.list_organizations,
            lambda res: res.organizations,
            lambda res: res.next_page_token,
        )

    async def add_member(self, req: organization_pb2.AddMemberRequest) -> organization_pb2.OrganizationMember:
        return await self._svc.add_member(req)

    async def remove_member(self, req: organization_pb2.RemoveMemberRequest) -> None:
        await self._svc.remove_member(req)

    def list_members(
        self, req: organization_pb2.ListMembersRequest
    ) -> AsyncGenerator[organization_pb2.OrganizationMember, None]:
        return list_all(req, self._svc.list_members, lambda res: res.members, lambda res: res.next_page_token)
