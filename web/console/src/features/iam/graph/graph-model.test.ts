import { PrincipalType } from "@minerva/api-client";
import { describe, expect, it } from "vitest";
import {
  annotateNodesWithInheritedRoles,
  annotateNodesWithRoles,
  buildEffectiveRolesByNodeId,
  buildEntityNodes,
  buildGraphUsers,
  buildMembershipEdges,
  buildRoleBindingsByNodeId,
  buildRoleNamesByNodeId,
  entityNodeId,
  findAncestorGroupIds,
  parseNodeId,
  principalNodeId,
  principalRefForNode,
  resolveConnectionAction,
  resolveEdgeDeleteAction,
  resolveNodeDeleteAction,
} from "./graph-model";

describe("entityNodeId / parseNodeId", () => {
  it("round-trips kind and entity id through the node id encoding", () => {
    const nodeId = entityNodeId("service-account", "sa-1");

    const parsed = parseNodeId(nodeId);

    expect(parsed).toEqual({ kind: "service-account", entityId: "sa-1" });
  });

  it("returns null for a node id with no kind prefix", () => {
    expect(parseNodeId("no-colon-here")).toBeNull();
  });

  it("returns null for a node id whose kind prefix is not a known entity kind", () => {
    expect(parseNodeId("unknown-kind:abc")).toBeNull();
  });

  it("returns null for a role node id, since roles are no longer part of this graph", () => {
    expect(parseNodeId("role:role-1")).toBeNull();
  });
});

describe("principalNodeId", () => {
  it("maps a user principal to a user node id", () => {
    const nodeId = principalNodeId({ principalType: PrincipalType.USER, principalId: "user-1" });

    expect(nodeId).toBe("user:user-1");
  });

  it("maps a service account principal to a service-account node id", () => {
    const nodeId = principalNodeId({
      principalType: PrincipalType.SERVICE_ACCOUNT,
      principalId: "sa-1",
    });

    expect(nodeId).toBe("service-account:sa-1");
  });

  it("maps a group principal to a group node id", () => {
    const nodeId = principalNodeId({ principalType: PrincipalType.GROUP, principalId: "group-1" });

    expect(nodeId).toBe("group:group-1");
  });

  it("returns null for an unspecified principal type", () => {
    const nodeId = principalNodeId({
      principalType: PrincipalType.UNSPECIFIED,
      principalId: "x",
    });

    expect(nodeId).toBeNull();
  });
});

describe("buildEntityNodes", () => {
  it("returns one node per entity across the three group-structure columns", () => {
    const nodes = buildEntityNodes({
      users: [{ id: "user-1", email: "user-1@example.com" }],
      serviceAccounts: [{ id: "sa-1", name: "ci-bot" }],
      groups: [{ id: "group-1", name: "platform-team" }],
    });

    expect(nodes.map((node) => node.id).sort()).toEqual(
      ["group:group-1", "service-account:sa-1", "user:user-1"].sort(),
    );
  });

  it("labels nodes with the entity's human-readable name", () => {
    const nodes = buildEntityNodes({
      users: [{ id: "user-1", email: "user-1@example.com" }],
      serviceAccounts: [],
      groups: [],
    });

    expect(nodes[0]?.data.label).toBe("user-1@example.com");
  });

  it("starts every node with an empty role list until annotated", () => {
    const nodes = buildEntityNodes({
      users: [{ id: "user-1", email: "user-1@example.com" }],
      serviceAccounts: [],
      groups: [],
    });

    expect(nodes[0]?.data.roleNames).toEqual([]);
  });

  it("marks user nodes as not deletable since there is no DeleteUser operation", () => {
    const nodes = buildEntityNodes({
      users: [{ id: "user-1", email: "user-1@example.com" }],
      serviceAccounts: [],
      groups: [],
    });

    expect(nodes[0]?.deletable).toBe(false);
  });

  it("marks group and service account nodes as deletable", () => {
    const nodes = buildEntityNodes({
      users: [],
      serviceAccounts: [{ id: "sa-1", name: "ci-bot" }],
      groups: [{ id: "group-1", name: "platform-team" }],
    });

    expect(nodes.every((node) => node.deletable === true)).toBe(true);
  });

  it("returns no nodes when every entity list is empty", () => {
    const nodes = buildEntityNodes({ users: [], serviceAccounts: [], groups: [] });

    expect(nodes).toEqual([]);
  });
});

describe("buildMembershipEdges", () => {
  it("creates one edge per group member pointing from the group to the member, so the arrow runs from the parent's right handle to the child's left handle", () => {
    const edges = buildMembershipEdges([
      {
        groupId: "group-1",
        members: [{ principalType: PrincipalType.USER, principalId: "user-1" }],
      },
    ]);

    expect(edges).toEqual([
      {
        id: "membership:group-1:1:user-1",
        source: "group:group-1",
        target: "user:user-1",
        type: "iamRelation",
        label: "has member",
        data: {
          kind: "membership",
          groupId: "group-1",
          principal: { principalType: PrincipalType.USER, principalId: "user-1" },
        },
      },
    ]);
  });

  it("supports a group being a member of another group, so nested group structure is representable", () => {
    const edges = buildMembershipEdges([
      {
        groupId: "parent-group",
        members: [{ principalType: PrincipalType.GROUP, principalId: "child-group" }],
      },
    ]);

    expect(edges[0]?.source).toBe("group:parent-group");
    expect(edges[0]?.target).toBe("group:child-group");
  });

  it("returns no edges when no group has any members", () => {
    const edges = buildMembershipEdges([{ groupId: "group-1", members: [] }]);

    expect(edges).toEqual([]);
  });
});

describe("buildRoleNamesByNodeId", () => {
  it("groups role names by the bound principal's node id", () => {
    const roleNameById = new Map([["role-1", "viewer"]]);

    const byNodeId = buildRoleNamesByNodeId(
      [{ roleId: "role-1", principal: { principalType: PrincipalType.USER, principalId: "user-1" } }],
      roleNameById,
    );

    expect(byNodeId.get("user:user-1")).toEqual(["viewer"]);
  });

  it("collects every role bound to the same principal", () => {
    const roleNameById = new Map([
      ["role-1", "viewer"],
      ["role-2", "editor"],
    ]);

    const byNodeId = buildRoleNamesByNodeId(
      [
        { roleId: "role-1", principal: { principalType: PrincipalType.GROUP, principalId: "group-1" } },
        { roleId: "role-2", principal: { principalType: PrincipalType.GROUP, principalId: "group-1" } },
      ],
      roleNameById,
    );

    expect(byNodeId.get("group:group-1")).toEqual(["viewer", "editor"]);
  });

  it("falls back to the raw role id when the role name is not in the lookup", () => {
    const byNodeId = buildRoleNamesByNodeId(
      [{ roleId: "role-unknown", principal: { principalType: PrincipalType.USER, principalId: "user-1" } }],
      new Map(),
    );

    expect(byNodeId.get("user:user-1")).toEqual(["role-unknown"]);
  });

  it("skips a role binding with no principal instead of throwing", () => {
    const byNodeId = buildRoleNamesByNodeId([{ roleId: "role-1", principal: undefined }], new Map());

    expect(byNodeId.size).toBe(0);
  });
});

describe("annotateNodesWithRoles", () => {
  it("attaches the resolved role names onto the matching node's data", () => {
    const nodes = buildEntityNodes({
      users: [{ id: "user-1", email: "user-1@example.com" }],
      serviceAccounts: [],
      groups: [],
    });
    const roleNamesByNodeId = new Map([["user:user-1", ["viewer", "editor"]]]);

    const annotated = annotateNodesWithRoles(nodes, roleNamesByNodeId);

    expect(annotated[0]?.data.roleNames).toEqual(["viewer", "editor"]);
  });

  it("leaves a node's role list empty when it has no bound roles", () => {
    const nodes = buildEntityNodes({
      users: [{ id: "user-1", email: "user-1@example.com" }],
      serviceAccounts: [],
      groups: [],
    });

    const annotated = annotateNodesWithRoles(nodes, new Map());

    expect(annotated[0]?.data.roleNames).toEqual([]);
  });
});

describe("resolveConnectionAction", () => {
  it("resolves a group-to-user connection as adding a group member, since you drag from the parent group's right handle to the new member's left handle", () => {
    const action = resolveConnectionAction({
      sourceKind: "group",
      sourceEntityId: "group-1",
      targetKind: "user",
      targetEntityId: "user-1",
    });

    expect(action).toEqual({
      type: "add-group-member",
      groupId: "group-1",
      principal: { principalType: PrincipalType.USER, principalId: "user-1" },
    });
  });

  it("resolves a group-to-group connection as nesting the target group inside the source group", () => {
    const action = resolveConnectionAction({
      sourceKind: "group",
      sourceEntityId: "parent-group",
      targetKind: "group",
      targetEntityId: "child-group",
    });

    expect(action).toEqual({
      type: "add-group-member",
      groupId: "parent-group",
      principal: { principalType: PrincipalType.GROUP, principalId: "child-group" },
    });
  });

  it("rejects a connection that does not originate from a group, since only a group can have members", () => {
    const action = resolveConnectionAction({
      sourceKind: "user",
      sourceEntityId: "user-1",
      targetKind: "group",
      targetEntityId: "group-1",
    });

    expect(action.type).toBe("invalid");
  });

  it("rejects a node connecting to itself", () => {
    const action = resolveConnectionAction({
      sourceKind: "group",
      sourceEntityId: "group-1",
      targetKind: "group",
      targetEntityId: "group-1",
    });

    expect(action.type).toBe("invalid");
  });
});

describe("resolveNodeDeleteAction", () => {
  it("resolves a group node deletion to DeleteGroup", () => {
    expect(resolveNodeDeleteAction("group", "group-1")).toEqual({
      type: "delete-group",
      groupId: "group-1",
    });
  });

  it("resolves a service account node deletion to DeleteServiceAccount", () => {
    expect(resolveNodeDeleteAction("service-account", "sa-1")).toEqual({
      type: "delete-service-account",
      serviceAccountId: "sa-1",
    });
  });
});

describe("resolveEdgeDeleteAction", () => {
  it("resolves a membership edge deletion to RemoveGroupMember", () => {
    const action = resolveEdgeDeleteAction({
      kind: "membership",
      groupId: "group-1",
      principal: { principalType: PrincipalType.USER, principalId: "user-1" },
    });

    expect(action).toEqual({
      type: "remove-group-member",
      groupId: "group-1",
      principal: { principalType: PrincipalType.USER, principalId: "user-1" },
    });
  });
});

describe("principalRefForNode", () => {
  it("maps a user node into a user principal ref", () => {
    expect(principalRefForNode("user", "user-1")).toEqual({
      principalType: PrincipalType.USER,
      principalId: "user-1",
    });
  });

  it("maps a service-account node into a service account principal ref", () => {
    expect(principalRefForNode("service-account", "sa-1")).toEqual({
      principalType: PrincipalType.SERVICE_ACCOUNT,
      principalId: "sa-1",
    });
  });

  it("maps a group node into a group principal ref", () => {
    expect(principalRefForNode("group", "group-1")).toEqual({
      principalType: PrincipalType.GROUP,
      principalId: "group-1",
    });
  });
});

describe("buildRoleBindingsByNodeId", () => {
  it("groups the full role binding (id, role id, resolved name) by the bound principal's node id", () => {
    const roleNameById = new Map([["role-1", "viewer"]]);

    const byNodeId = buildRoleBindingsByNodeId(
      [
        {
          roleBindingId: "binding-1",
          roleId: "role-1",
          principal: { principalType: PrincipalType.USER, principalId: "user-1" },
        },
      ],
      roleNameById,
    );

    expect(byNodeId.get("user:user-1")).toEqual([
      {
        roleBindingId: "binding-1",
        roleId: "role-1",
        roleName: "viewer",
        principal: { principalType: PrincipalType.USER, principalId: "user-1" },
        systemManaged: false,
      },
    ]);
  });

  it("falls back to the raw role id when the role name is not in the lookup", () => {
    const byNodeId = buildRoleBindingsByNodeId(
      [
        {
          roleBindingId: "binding-1",
          roleId: "role-unknown",
          principal: { principalType: PrincipalType.USER, principalId: "user-1" },
        },
      ],
      new Map(),
    );

    expect(byNodeId.get("user:user-1")?.[0]?.roleName).toBe("role-unknown");
  });

  it("skips a role binding with no principal instead of throwing", () => {
    const byNodeId = buildRoleBindingsByNodeId(
      [{ roleBindingId: "binding-1", roleId: "role-1", principal: undefined }],
      new Map(),
    );

    expect(byNodeId.size).toBe(0);
  });
});

describe("findAncestorGroupIds", () => {
  it("returns the group a member directly belongs to", () => {
    const ancestorIds = findAncestorGroupIds("user:user-1", [{ source: "group:group-1", target: "user:user-1" }]);

    expect(ancestorIds).toEqual(["group:group-1"]);
  });

  it("returns every group up a nested chain, since a member of a nested group also belongs to the outer group", () => {
    const ancestorIds = findAncestorGroupIds("user:leaf", [
      { source: "group:root", target: "group:mid" },
      { source: "group:mid", target: "user:leaf" },
    ]);

    expect(ancestorIds.sort()).toEqual(["group:mid", "group:root"]);
  });

  it("returns no ancestors for a node with no memberships", () => {
    expect(findAncestorGroupIds("user:solo", [])).toEqual([]);
  });

  it("does not infinite-loop when memberships form a cycle, and reports both groups as ancestors since each is transitively a member of the other", () => {
    const ancestorIds = findAncestorGroupIds("group:a", [
      { source: "group:a", target: "group:b" },
      { source: "group:b", target: "group:a" },
    ]);

    expect(ancestorIds.sort()).toEqual(["group:a", "group:b"]);
  });
});

describe("buildEffectiveRolesByNodeId", () => {
  it("attributes a group's own roles as inherited roles on its member", () => {
    const roleNamesByNodeId = new Map([["group:group-1", ["viewer"]]]);
    const labelByNodeId = new Map([["group:group-1", "platform-team"]]);

    const effectiveByNodeId = buildEffectiveRolesByNodeId(
      ["user:user-1", "group:group-1"],
      [{ source: "group:group-1", target: "user:user-1" }],
      roleNamesByNodeId,
      labelByNodeId,
    );

    expect(effectiveByNodeId.get("user:user-1")).toEqual({
      ownRoleNames: [],
      inheritedRoles: [{ roleName: "viewer", fromGroupLabel: "platform-team" }],
    });
  });

  it("inherits roles transitively through nested group membership", () => {
    const roleNamesByNodeId = new Map([["group:root", ["viewer"]]]);
    const labelByNodeId = new Map([["group:root", "root-team"]]);

    const effectiveByNodeId = buildEffectiveRolesByNodeId(
      ["user:leaf", "group:mid", "group:root"],
      [
        { source: "group:root", target: "group:mid" },
        { source: "group:mid", target: "user:leaf" },
      ],
      roleNamesByNodeId,
      labelByNodeId,
    );

    expect(effectiveByNodeId.get("user:leaf")?.inheritedRoles).toEqual([
      { roleName: "viewer", fromGroupLabel: "root-team" },
    ]);
  });

  it("does not duplicate a role the node already directly holds", () => {
    const roleNamesByNodeId = new Map([
      ["group:group-1", ["viewer"]],
      ["user:user-1", ["viewer"]],
    ]);
    const labelByNodeId = new Map([["group:group-1", "platform-team"]]);

    const effectiveByNodeId = buildEffectiveRolesByNodeId(
      ["user:user-1", "group:group-1"],
      [{ source: "group:group-1", target: "user:user-1" }],
      roleNamesByNodeId,
      labelByNodeId,
    );

    expect(effectiveByNodeId.get("user:user-1")).toEqual({
      ownRoleNames: ["viewer"],
      inheritedRoles: [],
    });
  });

  it("returns no inherited roles for a node with no group membership", () => {
    const effectiveByNodeId = buildEffectiveRolesByNodeId(["user:solo"], [], new Map(), new Map());

    expect(effectiveByNodeId.get("user:solo")).toEqual({ ownRoleNames: [], inheritedRoles: [] });
  });
});

describe("annotateNodesWithInheritedRoles", () => {
  it("attaches deduplicated inherited role names onto the matching node's data", () => {
    const nodes = buildEntityNodes({
      users: [{ id: "user-1", email: "user-1@example.com" }],
      serviceAccounts: [],
      groups: [],
    });
    const effectiveRolesByNodeId = new Map([
      [
        "user:user-1",
        {
          ownRoleNames: [],
          inheritedRoles: [
            { roleName: "viewer", fromGroupLabel: "team-a" },
            { roleName: "viewer", fromGroupLabel: "team-b" },
          ],
        },
      ],
    ]);

    const annotated = annotateNodesWithInheritedRoles(nodes, effectiveRolesByNodeId);

    expect(annotated[0]?.data.inheritedRoleNames).toEqual(["viewer"]);
  });

  it("leaves a node's inherited role list empty when it has no group membership", () => {
    const nodes = buildEntityNodes({
      users: [{ id: "user-1", email: "user-1@example.com" }],
      serviceAccounts: [],
      groups: [],
    });

    const annotated = annotateNodesWithInheritedRoles(nodes, new Map());

    expect(annotated[0]?.data.inheritedRoleNames).toEqual([]);
  });
});

describe("buildGraphUsers", () => {
  const OUTSIDER_ID = "aa78bd72-7807-4ab5-944c-f277886a19f1";

  it("lists the organization members by email", () => {
    const users = buildGraphUsers([{ id: "user-1", email: "a@example.com" }], []);

    expect(users).toEqual([{ id: "user-1", email: "a@example.com" }]);
  });

  it("adds a user outside the organization that a role binding or group membership refers to, labelled by a shortened id", () => {
    const users = buildGraphUsers(
      [{ id: "user-1", email: "a@example.com" }],
      [
        { principalType: PrincipalType.USER, principalId: OUTSIDER_ID },
        { principalType: PrincipalType.USER, principalId: "user-1" },
      ],
    );

    expect(users).toEqual([
      { id: "user-1", email: "a@example.com" },
      { id: OUTSIDER_ID, email: "aa78bd72…" },
    ]);
  });

  it("lists an outside user once however many bindings and memberships refer to it", () => {
    const ref = { principalType: PrincipalType.USER, principalId: OUTSIDER_ID };

    const users = buildGraphUsers([], [ref, ref, ref]);

    expect(users).toHaveLength(1);
  });

  it("ignores references to service accounts and groups", () => {
    const users = buildGraphUsers(
      [],
      [
        { principalType: PrincipalType.SERVICE_ACCOUNT, principalId: "sa-1" },
        { principalType: PrincipalType.GROUP, principalId: "group-1" },
      ],
    );

    expect(users).toEqual([]);
  });

  it("keeps a short id whole instead of truncating it", () => {
    const users = buildGraphUsers([], [{ principalType: PrincipalType.USER, principalId: "abc" }]);

    expect(users).toEqual([{ id: "abc", email: "abc" }]);
  });
});
