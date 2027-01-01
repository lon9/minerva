"""1:1 wrapper over Iam.

Written once from sdk/typescript/src/services/iam.ts; requests and responses are the protobuf
messages of the generated clients under gen/paas/."""

from __future__ import annotations

from collections.abc import AsyncGenerator

import minerva_paas.gen.paas.iam.v1.common_pb2 as common_pb2
import minerva_paas.gen.paas.iam.v1.iam_admin_connect as iam_admin_connect
import minerva_paas.gen.paas.iam.v1.iam_admin_pb2 as iam_admin_pb2
import minerva_paas.gen.paas.iam.v1.iam_authz_connect as iam_authz_connect
import minerva_paas.gen.paas.iam.v1.iam_authz_pb2 as iam_authz_pb2

from ..client import Client
from .util import list_all


class IamClient:
    """1:1 wrapper over Iam (request and response are the generated protobuf messages)."""

    def __init__(self, client: Client) -> None:
        self._admin = client.service(iam_admin_connect.IamAdminServiceClient)
        self._authz = client.service(iam_authz_connect.IamAuthzServiceClient)

    async def get_current_user(self) -> common_pb2.User:
        return await self._admin.get_current_user(iam_admin_pb2.GetCurrentUserRequest())

    def list_users(self, req: iam_admin_pb2.ListUsersRequest) -> AsyncGenerator[common_pb2.User, None]:
        return list_all(req, self._admin.list_users, lambda res: res.users, lambda res: res.next_page_token)

    async def list_mcp_clients(self) -> list[iam_admin_pb2.McpClient]:
        res = await self._admin.list_mcp_clients(iam_admin_pb2.ListMcpClientsRequest())
        return list(res.mcp_clients)

    async def delete_mcp_client(self, req: iam_admin_pb2.DeleteMcpClientRequest) -> None:
        """Stops and removes one of the caller's MCP clients: calls with the tokens it already has
        are refused within seconds, and the Tasks it created are closed, which deletes what they
        own."""
        await self._admin.delete_mcp_client(req)

    async def list_permissions(self) -> list[iam_admin_pb2.Permission]:
        res = await self._admin.list_permissions(iam_admin_pb2.ListPermissionsRequest())
        return list(res.permissions)

    async def create_service_account(
        self, req: iam_admin_pb2.CreateServiceAccountRequest
    ) -> iam_admin_pb2.CreateServiceAccountResponse:
        return await self._admin.create_service_account(req)

    async def get_service_account(
        self, req: iam_admin_pb2.GetServiceAccountRequest
    ) -> common_pb2.ServiceAccount:
        return await self._admin.get_service_account(req)

    def list_service_accounts(
        self, req: iam_admin_pb2.ListServiceAccountsRequest
    ) -> AsyncGenerator[common_pb2.ServiceAccount, None]:
        return list_all(
            req,
            self._admin.list_service_accounts,
            lambda res: res.service_accounts,
            lambda res: res.next_page_token,
        )

    async def delete_service_account(self, req: iam_admin_pb2.DeleteServiceAccountRequest) -> None:
        await self._admin.delete_service_account(req)

    async def rotate_service_account_key(
        self, req: iam_admin_pb2.RotateServiceAccountKeyRequest
    ) -> iam_admin_pb2.RotateServiceAccountKeyResponse:
        return await self._admin.rotate_service_account_key(req)

    async def create_workload_identity_binding(
        self, req: iam_admin_pb2.CreateWorkloadIdentityBindingRequest
    ) -> iam_admin_pb2.WorkloadIdentityBinding:
        return await self._admin.create_workload_identity_binding(req)

    async def list_workload_identity_bindings(
        self, req: iam_admin_pb2.ListWorkloadIdentityBindingsRequest
    ) -> list[iam_admin_pb2.WorkloadIdentityBinding]:
        res = await self._admin.list_workload_identity_bindings(req)
        return list(res.bindings)

    async def delete_workload_identity_binding(
        self, req: iam_admin_pb2.DeleteWorkloadIdentityBindingRequest
    ) -> None:
        await self._admin.delete_workload_identity_binding(req)

    async def create_group(self, req: iam_admin_pb2.CreateGroupRequest) -> common_pb2.Group:
        return await self._admin.create_group(req)

    async def get_group(self, req: iam_admin_pb2.GetGroupRequest) -> common_pb2.Group:
        return await self._admin.get_group(req)

    def list_groups(self, req: iam_admin_pb2.ListGroupsRequest) -> AsyncGenerator[common_pb2.Group, None]:
        return list_all(req, self._admin.list_groups, lambda res: res.groups, lambda res: res.next_page_token)

    async def delete_group(self, req: iam_admin_pb2.DeleteGroupRequest) -> None:
        await self._admin.delete_group(req)

    async def add_group_member(self, req: iam_admin_pb2.AddGroupMemberRequest) -> None:
        await self._admin.add_group_member(req)

    async def remove_group_member(self, req: iam_admin_pb2.RemoveGroupMemberRequest) -> None:
        await self._admin.remove_group_member(req)

    def list_group_members(
        self, req: iam_admin_pb2.ListGroupMembersRequest
    ) -> AsyncGenerator[common_pb2.Principal, None]:
        return list_all(
            req, self._admin.list_group_members, lambda res: res.members, lambda res: res.next_page_token
        )

    async def create_custom_role(self, req: iam_admin_pb2.CreateCustomRoleRequest) -> common_pb2.Role:
        return await self._admin.create_custom_role(req)

    async def update_custom_role(self, req: iam_admin_pb2.UpdateCustomRoleRequest) -> common_pb2.Role:
        return await self._admin.update_custom_role(req)

    async def delete_custom_role(self, req: iam_admin_pb2.DeleteCustomRoleRequest) -> None:
        await self._admin.delete_custom_role(req)

    async def get_role(self, req: iam_admin_pb2.GetRoleRequest) -> common_pb2.Role:
        return await self._admin.get_role(req)

    def list_roles(self, req: iam_admin_pb2.ListRolesRequest) -> AsyncGenerator[common_pb2.Role, None]:
        return list_all(req, self._admin.list_roles, lambda res: res.roles, lambda res: res.next_page_token)

    async def create_role_binding(
        self, req: iam_admin_pb2.CreateRoleBindingRequest
    ) -> common_pb2.RoleBinding:
        return await self._admin.create_role_binding(req)

    async def delete_role_binding(self, req: iam_admin_pb2.DeleteRoleBindingRequest) -> None:
        await self._admin.delete_role_binding(req)

    def list_role_bindings(
        self, req: iam_admin_pb2.ListRoleBindingsRequest
    ) -> AsyncGenerator[common_pb2.RoleBinding, None]:
        return list_all(
            req,
            self._admin.list_role_bindings,
            lambda res: res.role_bindings,
            lambda res: res.next_page_token,
        )

    async def list_service_account_permissions(
        self, req: iam_admin_pb2.ListServiceAccountPermissionsRequest
    ) -> iam_admin_pb2.ListServiceAccountPermissionsResponse:
        """What a ServiceAccount may do in a Project, Groups included."""
        return await self._admin.list_service_account_permissions(req)

    def list_access_requests(
        self, req: iam_admin_pb2.ListAccessRequestsRequest
    ) -> AsyncGenerator[common_pb2.AccessRequest, None]:
        return list_all(
            req,
            self._admin.list_access_requests,
            lambda res: res.access_requests,
            lambda res: res.next_page_token,
        )

    async def approve_access_request(
        self, req: iam_admin_pb2.ApproveAccessRequestRequest
    ) -> common_pb2.AccessRequest:
        return await self._admin.approve_access_request(req)

    async def reject_access_request(
        self, req: iam_admin_pb2.RejectAccessRequestRequest
    ) -> common_pb2.AccessRequest:
        return await self._admin.reject_access_request(req)

    async def check_permission(self, req: iam_authz_pb2.CheckPermissionRequest) -> bool:
        """True when the principal holds the permission; ``check_permission_detail`` has the deny reason."""
        return (await self._authz.check_permission(req)).allowed

    async def check_permission_detail(
        self, req: iam_authz_pb2.CheckPermissionRequest
    ) -> iam_authz_pb2.CheckPermissionResponse:
        return await self._authz.check_permission(req)

    async def check_permissions(self, req: iam_authz_pb2.CheckPermissionsRequest) -> dict[str, bool]:
        """permission key -> allowed."""
        return dict((await self._authz.check_permissions(req)).allowed)

    async def list_effective_permissions(
        self, req: iam_authz_pb2.ListEffectivePermissionsRequest
    ) -> list[str]:
        return list((await self._authz.list_effective_permissions(req)).permission_keys)
