import type { ApiClients } from "@minerva/api-client";
import { PrincipalType } from "@minerva/api-client";
import { describe, expect, it, vi } from "vitest";
import {
  performConnect as _performConnect,
  performCreateRoleBinding as _performCreateRoleBinding,
  performDeleteRoleBinding as _performDeleteRoleBinding,
  performEdgeDelete as _performEdgeDelete,
  performNodeDelete as _performNodeDelete,
  performRotateServiceAccountKey as _performRotateServiceAccountKey,
} from "./graph-actions";

// The stub keeps the key so the tests can tell which message was chosen.
const t = (key: string): string => key;
const withT =
  <A extends unknown[], R>(fn: (...args: [...A, (key: string) => string]) => R) =>
  (...args: A): R =>
    fn(...args, t);
const performConnect = withT(_performConnect);
const performCreateRoleBinding = withT(_performCreateRoleBinding);
const performDeleteRoleBinding = withT(_performDeleteRoleBinding);
const performEdgeDelete = withT(_performEdgeDelete);
const performNodeDelete = withT(_performNodeDelete);
const performRotateServiceAccountKey = withT(_performRotateServiceAccountKey);

function createMockApiClients(): ApiClients {
  return {
    iamAdmin: {
      addGroupMember: vi.fn().mockResolvedValue({}),
      removeGroupMember: vi.fn().mockResolvedValue({}),
      deleteGroup: vi.fn().mockResolvedValue({}),
      deleteServiceAccount: vi.fn().mockResolvedValue({}),
      rotateServiceAccountKey: vi.fn().mockResolvedValue({ clientId: "client-1", clientSecret: "secret-1" }),
      createRoleBinding: vi.fn().mockResolvedValue({ roleBindingId: "binding-1" }),
      deleteRoleBinding: vi.fn().mockResolvedValue({}),
    } as any,
    iamAuthz: {} as any,
    projectAdmin: {} as any,
  };
}

describe("performConnect", () => {
  it("calls AddGroupMember when a group node is connected to a user node", async () => {
    const apiClients = createMockApiClients();

    const result = await performConnect(apiClients, {
      source: "group:group-1",
      target: "user:user-1",
    });

    expect(apiClients.iamAdmin.addGroupMember).toHaveBeenCalledWith({
      groupId: "group-1",
      member: { principalType: PrincipalType.USER, principalId: "user-1" },
    });
    expect(result).toEqual({ ok: true });
  });

  it("calls AddGroupMember when a group node is connected to another group node", async () => {
    const apiClients = createMockApiClients();

    const result = await performConnect(apiClients, {
      source: "group:parent-group",
      target: "group:child-group",
    });

    expect(apiClients.iamAdmin.addGroupMember).toHaveBeenCalledWith({
      groupId: "parent-group",
      member: { principalType: PrincipalType.GROUP, principalId: "child-group" },
    });
    expect(result).toEqual({ ok: true });
  });

  it("returns an error without calling any RPC when the connection does not originate from a group", async () => {
    const apiClients = createMockApiClients();

    const result = await performConnect(apiClients, {
      source: "user:user-1",
      target: "service-account:sa-1",
    });

    expect(apiClients.iamAdmin.addGroupMember).not.toHaveBeenCalled();
    expect(result.ok).toBe(false);
  });

  it("returns an error without calling any RPC when either endpoint id cannot be parsed", async () => {
    const apiClients = createMockApiClients();

    const result = await performConnect(apiClients, { source: null, target: "group:group-1" });

    expect(apiClients.iamAdmin.addGroupMember).not.toHaveBeenCalled();
    expect(result.ok).toBe(false);
  });

  it("returns a friendly error message when the RPC call rejects", async () => {
    const apiClients = createMockApiClients();
    apiClients.iamAdmin.addGroupMember = vi.fn().mockRejectedValue(new Error("boom"));

    const result = await performConnect(apiClients, {
      source: "group:group-1",
      target: "user:user-1",
    });

    expect(result.ok).toBe(false);
    expect(result.error).toBe("boom");
  });
});

describe("performEdgeDelete", () => {
  it("calls RemoveGroupMember for a membership edge", async () => {
    const apiClients = createMockApiClients();

    const result = await performEdgeDelete(apiClients, {
      kind: "membership",
      groupId: "group-1",
      principal: { principalType: PrincipalType.USER, principalId: "user-1" },
    });

    expect(apiClients.iamAdmin.removeGroupMember).toHaveBeenCalledWith({
      groupId: "group-1",
      member: { principalType: PrincipalType.USER, principalId: "user-1" },
    });
    expect(result).toEqual({ ok: true });
  });

  it("returns a friendly error message when the RPC call rejects", async () => {
    const apiClients = createMockApiClients();
    apiClients.iamAdmin.removeGroupMember = vi.fn().mockRejectedValue(new Error("boom"));

    const result = await performEdgeDelete(apiClients, {
      kind: "membership",
      groupId: "group-1",
      principal: { principalType: PrincipalType.USER, principalId: "user-1" },
    });

    expect(result).toEqual({ ok: false, error: "boom" });
  });
});

describe("performNodeDelete", () => {
  it("calls DeleteGroup for a group node", async () => {
    const apiClients = createMockApiClients();

    const result = await performNodeDelete(apiClients, "group", "group-1");

    expect(apiClients.iamAdmin.deleteGroup).toHaveBeenCalledWith({ groupId: "group-1" });
    expect(result).toEqual({ ok: true });
  });

  it("calls DeleteServiceAccount for a service account node", async () => {
    const apiClients = createMockApiClients();

    const result = await performNodeDelete(apiClients, "service-account", "sa-1");

    expect(apiClients.iamAdmin.deleteServiceAccount).toHaveBeenCalledWith({ serviceAccountId: "sa-1" });
    expect(result).toEqual({ ok: true });
  });

  it("returns a friendly error message when the delete RPC rejects", async () => {
    const apiClients = createMockApiClients();
    apiClients.iamAdmin.deleteGroup = vi.fn().mockRejectedValue(new Error("still has members"));

    const result = await performNodeDelete(apiClients, "group", "group-1");

    expect(result).toEqual({ ok: false, error: "still has members" });
  });
});

describe("performRotateServiceAccountKey", () => {
  it("calls RotateServiceAccountKey and returns the one-time secret", async () => {
    const apiClients = createMockApiClients();

    const result = await performRotateServiceAccountKey(apiClients, "sa-1");

    expect(apiClients.iamAdmin.rotateServiceAccountKey).toHaveBeenCalledWith({ serviceAccountId: "sa-1" });
    expect(result).toEqual({ ok: true, clientId: "client-1", clientSecret: "secret-1" });
  });

  it("returns a friendly error message when the RPC call rejects", async () => {
    const apiClients = createMockApiClients();
    apiClients.iamAdmin.rotateServiceAccountKey = vi.fn().mockRejectedValue(new Error("boom"));

    const result = await performRotateServiceAccountKey(apiClients, "sa-1");

    expect(result).toEqual({ ok: false, error: "boom" });
  });
});

describe("performCreateRoleBinding", () => {
  it("calls CreateRoleBinding with the given principal and role", async () => {
    const apiClients = createMockApiClients();

    const result = await performCreateRoleBinding(apiClients, {
      projectId: "project-1",
      principal: { principalType: PrincipalType.USER, principalId: "user-1" },
      roleId: "role-1",
    });

    expect(apiClients.iamAdmin.createRoleBinding).toHaveBeenCalledWith({
      projectId: "project-1",
      principal: { principalType: PrincipalType.USER, principalId: "user-1" },
      roleId: "role-1",
    });
    expect(result).toEqual({ ok: true });
  });

  it("returns a friendly error message when the RPC call rejects", async () => {
    const apiClients = createMockApiClients();
    apiClients.iamAdmin.createRoleBinding = vi.fn().mockRejectedValue(new Error("role already bound"));

    const result = await performCreateRoleBinding(apiClients, {
      projectId: "project-1",
      principal: { principalType: PrincipalType.USER, principalId: "user-1" },
      roleId: "role-1",
    });

    expect(result).toEqual({ ok: false, error: "role already bound" });
  });
});

describe("performDeleteRoleBinding", () => {
  it("calls DeleteRoleBinding with the given binding id", async () => {
    const apiClients = createMockApiClients();

    const result = await performDeleteRoleBinding(apiClients, "binding-1");

    expect(apiClients.iamAdmin.deleteRoleBinding).toHaveBeenCalledWith({ roleBindingId: "binding-1" });
    expect(result).toEqual({ ok: true });
  });

  it("returns a friendly error message when the RPC call rejects", async () => {
    const apiClients = createMockApiClients();
    apiClients.iamAdmin.deleteRoleBinding = vi.fn().mockRejectedValue(new Error("boom"));

    const result = await performDeleteRoleBinding(apiClients, "binding-1");

    expect(result).toEqual({ ok: false, error: "boom" });
  });
});
