import type { Client } from "../client.js";
import { IamAdminService } from "../gen/paas/iam/v1/iam_admin_pb.js";
import { IamAuthzService } from "../gen/paas/iam/v1/iam_authz_pb.js";
import { type In, listAll } from "./util.js";

type ListOf<F extends (...args: never[]) => unknown> = Omit<In<F>, "pageToken">;

/**
 * 1:1 wrapper over the tenant-facing RPCs of IamAdminService and IamAuthzService (the same subset as
 * sdk/go/iam). Operator-only RPCs (operators, trusted system services, identity providers, ...) are left out.
 */
export function iamClient(client: Client) {
  const admin = client.service(IamAdminService);
  const authz = client.service(IamAuthzService);
  return {
    getCurrentUser: () => admin.getCurrentUser({}),
    listUsers: (req: ListOf<typeof admin.listUsers>) =>
      listAll(req, async (r) => {
        const res = await admin.listUsers(r);
        return { items: res.users, nextPageToken: res.nextPageToken };
      }),
    listMcpClients: async () => (await admin.listMcpClients({})).mcpClients,
    /**
     * Stops and removes one of the caller's MCP clients: calls with the tokens it already has are
     * refused within seconds, and the Tasks it created are closed, which deletes what they own.
     */
    deleteMcpClient: async (req: In<typeof admin.deleteMcpClient>): Promise<void> => {
      await admin.deleteMcpClient(req);
    },
    listPermissions: async () => (await admin.listPermissions({})).permissions,

    createServiceAccount: (req: In<typeof admin.createServiceAccount>) => admin.createServiceAccount(req),
    getServiceAccount: (req: In<typeof admin.getServiceAccount>) => admin.getServiceAccount(req),
    listServiceAccounts: (req: ListOf<typeof admin.listServiceAccounts>) =>
      listAll(req, async (r) => {
        const res = await admin.listServiceAccounts(r);
        return { items: res.serviceAccounts, nextPageToken: res.nextPageToken };
      }),
    deleteServiceAccount: async (req: In<typeof admin.deleteServiceAccount>): Promise<void> => {
      await admin.deleteServiceAccount(req);
    },
    rotateServiceAccountKey: (req: In<typeof admin.rotateServiceAccountKey>) => admin.rotateServiceAccountKey(req),

    createWorkloadIdentityBinding: (req: In<typeof admin.createWorkloadIdentityBinding>) =>
      admin.createWorkloadIdentityBinding(req),
    listWorkloadIdentityBindings: async (req: In<typeof admin.listWorkloadIdentityBindings>) =>
      (await admin.listWorkloadIdentityBindings(req)).bindings,
    deleteWorkloadIdentityBinding: async (req: In<typeof admin.deleteWorkloadIdentityBinding>): Promise<void> => {
      await admin.deleteWorkloadIdentityBinding(req);
    },

    createGroup: (req: In<typeof admin.createGroup>) => admin.createGroup(req),
    getGroup: (req: In<typeof admin.getGroup>) => admin.getGroup(req),
    listGroups: (req: ListOf<typeof admin.listGroups>) =>
      listAll(req, async (r) => {
        const res = await admin.listGroups(r);
        return { items: res.groups, nextPageToken: res.nextPageToken };
      }),
    deleteGroup: async (req: In<typeof admin.deleteGroup>): Promise<void> => {
      await admin.deleteGroup(req);
    },
    addGroupMember: async (req: In<typeof admin.addGroupMember>): Promise<void> => {
      await admin.addGroupMember(req);
    },
    removeGroupMember: async (req: In<typeof admin.removeGroupMember>): Promise<void> => {
      await admin.removeGroupMember(req);
    },
    listGroupMembers: (req: ListOf<typeof admin.listGroupMembers>) =>
      listAll(req, async (r) => {
        const res = await admin.listGroupMembers(r);
        return { items: res.members, nextPageToken: res.nextPageToken };
      }),

    createCustomRole: (req: In<typeof admin.createCustomRole>) => admin.createCustomRole(req),
    updateCustomRole: (req: In<typeof admin.updateCustomRole>) => admin.updateCustomRole(req),
    deleteCustomRole: async (req: In<typeof admin.deleteCustomRole>): Promise<void> => {
      await admin.deleteCustomRole(req);
    },
    getRole: (req: In<typeof admin.getRole>) => admin.getRole(req),
    listRoles: (req: ListOf<typeof admin.listRoles>) =>
      listAll(req, async (r) => {
        const res = await admin.listRoles(r);
        return { items: res.roles, nextPageToken: res.nextPageToken };
      }),

    createRoleBinding: (req: In<typeof admin.createRoleBinding>) => admin.createRoleBinding(req),
    deleteRoleBinding: async (req: In<typeof admin.deleteRoleBinding>): Promise<void> => {
      await admin.deleteRoleBinding(req);
    },
    listRoleBindings: (req: ListOf<typeof admin.listRoleBindings>) =>
      listAll(req, async (r) => {
        const res = await admin.listRoleBindings(r);
        return { items: res.roleBindings, nextPageToken: res.nextPageToken };
      }),
    /** What a ServiceAccount may do in a Project, Groups included. */
    listServiceAccountPermissions: (req: In<typeof admin.listServiceAccountPermissions>) =>
      admin.listServiceAccountPermissions(req),

    listAccessRequests: (req: ListOf<typeof admin.listAccessRequests>) =>
      listAll(req, async (r) => {
        const res = await admin.listAccessRequests(r);
        return { items: res.accessRequests, nextPageToken: res.nextPageToken };
      }),
    approveAccessRequest: (req: In<typeof admin.approveAccessRequest>) => admin.approveAccessRequest(req),
    rejectAccessRequest: (req: In<typeof admin.rejectAccessRequest>) => admin.rejectAccessRequest(req),

    /** True when the principal holds the permission. Use `checkPermissionDetail` for the deny reason. */
    checkPermission: async (req: In<typeof authz.checkPermission>): Promise<boolean> =>
      (await authz.checkPermission(req)).allowed,
    checkPermissionDetail: (req: In<typeof authz.checkPermission>) => authz.checkPermission(req),
    /** permission key -> allowed. */
    checkPermissions: async (req: In<typeof authz.checkPermissions>): Promise<Record<string, boolean>> =>
      (await authz.checkPermissions(req)).allowed,
    listEffectivePermissions: async (req: In<typeof authz.listEffectivePermissions>) =>
      (await authz.listEffectivePermissions(req)).permissionKeys,
  };
}

export type IamClient = ReturnType<typeof iamClient>;
