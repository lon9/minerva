import { PrincipalType } from "@minerva/api-client";
import type { Edge, Node } from "@xyflow/react";

export type EntityKind = "user" | "service-account" | "group";

/** i18n key segment for an entity kind (`graph.kind.<segment>`); catalog keys are lowerCamelCase. */
export function entityKindKey(kind: EntityKind): "user" | "serviceAccount" | "group" {
  return kind === "service-account" ? "serviceAccount" : kind;
}
export type DeletableEntityKind = "group" | "service-account";

const ENTITY_KINDS: readonly EntityKind[] = ["user", "service-account", "group"];

export interface GraphNodeData extends Record<string, unknown> {
  kind: EntityKind;
  entityId: string;
  label: string;
  roleNames: string[];
  inheritedRoleNames: string[];
}

export interface PrincipalRef {
  principalType: PrincipalType;
  principalId: string;
}

export interface MembershipEdgeData extends Record<string, unknown> {
  kind: "membership";
  groupId: string;
  principal: PrincipalRef;
}

export type GraphEdgeData = MembershipEdgeData;

export type GraphNode = Node<GraphNodeData>;
export type GraphEdge = Edge<GraphEdgeData>;

export function entityNodeId(kind: EntityKind, entityId: string): string {
  return `${kind}:${entityId}`;
}

export function parseNodeId(nodeId: string): { kind: EntityKind; entityId: string } | null {
  const separatorIndex = nodeId.indexOf(":");
  if (separatorIndex < 0) return null;

  const kind = nodeId.slice(0, separatorIndex);
  const entityId = nodeId.slice(separatorIndex + 1);
  if (!entityId || !ENTITY_KINDS.includes(kind as EntityKind)) return null;

  return { kind: kind as EntityKind, entityId };
}

function principalKind(principalType: PrincipalType): EntityKind | null {
  switch (principalType) {
    case PrincipalType.USER:
      return "user";
    case PrincipalType.SERVICE_ACCOUNT:
      return "service-account";
    case PrincipalType.GROUP:
      return "group";
    default:
      return null;
  }
}

function principalTypeForKind(kind: EntityKind): PrincipalType | null {
  switch (kind) {
    case "user":
      return PrincipalType.USER;
    case "service-account":
      return PrincipalType.SERVICE_ACCOUNT;
    case "group":
      return PrincipalType.GROUP;
    default:
      return null;
  }
}

export function principalNodeId(principal: PrincipalRef): string | null {
  const kind = principalKind(principal.principalType);
  return kind ? entityNodeId(kind, principal.principalId) : null;
}

export function principalRefForNode(kind: EntityKind, entityId: string): PrincipalRef | null {
  const principalType = principalTypeForKind(kind);
  return principalType === null ? null : { principalType, principalId: entityId };
}

interface NamedEntity {
  id: string;
  label: string;
}

interface EntityColumn {
  kind: EntityKind;
  x: number;
  items: (NamedEntity & { deletable: boolean })[];
}

const COLUMN_X: Record<EntityKind, number> = {
  user: 0,
  "service-account": 320,
  group: 640,
};

const ROW_HEIGHT = 96;

const SHORT_ID_LENGTH = 8;

function shortenId(id: string): string {
  return id.length > SHORT_ID_LENGTH ? `${id.slice(0, SHORT_ID_LENGTH)}…` : id;
}

/**
 * The users to draw: the selected organization's members (by email) plus any
 * user outside it that a role binding or group membership of this project
 * refers to. IAM never returns a user outside the organization, so such a user
 * is drawn by a shortened id - enough to see and remove the grant.
 */
export function buildGraphUsers(
  organizationUsers: { id: string; email: string }[],
  references: PrincipalRef[],
): { id: string; email: string }[] {
  const memberIds = new Set(organizationUsers.map((user) => user.id));
  const outsiderIds = new Set<string>();
  for (const ref of references) {
    if (ref.principalType === PrincipalType.USER && !memberIds.has(ref.principalId)) {
      outsiderIds.add(ref.principalId);
    }
  }
  return [...organizationUsers, ...[...outsiderIds].map((id) => ({ id, email: shortenId(id) }))];
}

export interface GraphSourceEntities {
  users: { id: string; email: string }[];
  serviceAccounts: { id: string; name: string }[];
  groups: { id: string; name: string }[];
}

export function buildEntityNodes(entities: GraphSourceEntities): GraphNode[] {
  const columns: EntityColumn[] = [
    {
      kind: "user",
      x: COLUMN_X.user,
      items: entities.users.map((user) => ({ id: user.id, label: user.email, deletable: false })),
    },
    {
      kind: "service-account",
      x: COLUMN_X["service-account"],
      items: entities.serviceAccounts.map((sa) => ({ id: sa.id, label: sa.name, deletable: true })),
    },
    {
      kind: "group",
      x: COLUMN_X.group,
      items: entities.groups.map((group) => ({ id: group.id, label: group.name, deletable: true })),
    },
  ];

  return columns.flatMap(({ kind, x, items }) =>
    items.map((item, index) => ({
      id: entityNodeId(kind, item.id),
      type: "iamEntity",
      position: { x, y: index * ROW_HEIGHT },
      deletable: item.deletable,
      data: { kind, entityId: item.id, label: item.label, roleNames: [], inheritedRoleNames: [] },
    })),
  );
}

export interface GroupMembershipSource {
  groupId: string;
  members: PrincipalRef[];
}

// The edge points from the group to its member (parent's right handle to
// child's left handle) so the rendered arrow matches the layered layout,
// which places every group to the left of the entities it contains.
export function buildMembershipEdges(sources: GroupMembershipSource[]): GraphEdge[] {
  return sources.flatMap(({ groupId, members }) =>
    members.flatMap((principal) => {
      const target = principalNodeId(principal);
      if (!target) return [];

      const edge: GraphEdge = {
        id: `membership:${groupId}:${principal.principalType}:${principal.principalId}`,
        source: entityNodeId("group", groupId),
        target,
        type: "iamRelation",
        label: "has member",
        data: { kind: "membership", groupId, principal },
      };
      return [edge];
    }),
  );
}

export interface RoleBindingRef {
  roleBindingId?: string;
  roleId: string;
  principal?: PrincipalRef;
  systemManaged?: boolean;
}

export interface ResolvedRoleBinding {
  roleBindingId: string;
  roleId: string;
  roleName: string;
  principal: PrincipalRef;
  systemManaged: boolean;
}

export function buildRoleBindingsByNodeId(
  roleBindings: RoleBindingRef[],
  roleNameById: Map<string, string>,
): Map<string, ResolvedRoleBinding[]> {
  const byNodeId = new Map<string, ResolvedRoleBinding[]>();

  for (const binding of roleBindings) {
    if (!binding.principal) continue;
    const nodeId = principalNodeId(binding.principal);
    if (!nodeId) continue;

    const resolved: ResolvedRoleBinding = {
      roleBindingId: binding.roleBindingId ?? "",
      roleId: binding.roleId,
      roleName: roleNameById.get(binding.roleId) ?? binding.roleId,
      principal: binding.principal,
      systemManaged: binding.systemManaged ?? false,
    };
    byNodeId.set(nodeId, [...(byNodeId.get(nodeId) ?? []), resolved]);
  }

  return byNodeId;
}

export function buildRoleNamesByNodeId(
  roleBindings: RoleBindingRef[],
  roleNameById: Map<string, string>,
): Map<string, string[]> {
  const byNodeId = buildRoleBindingsByNodeId(roleBindings, roleNameById);
  const namesByNodeId = new Map<string, string[]>();

  for (const [nodeId, bindings] of byNodeId) {
    namesByNodeId.set(
      nodeId,
      bindings.map((binding) => binding.roleName),
    );
  }

  return namesByNodeId;
}

export function annotateNodesWithRoles(nodes: GraphNode[], roleNamesByNodeId: Map<string, string[]>): GraphNode[] {
  return nodes.map((node) => ({
    ...node,
    data: { ...node.data, roleNames: roleNamesByNodeId.get(node.id) ?? [] },
  }));
}

export interface MembershipLink {
  source: string;
  target: string;
}

// Walks upward from a node through membership edges (source=group,
// target=member) to collect every group it transitively belongs to, so a
// member of a nested group is also recognized as belonging to the outer
// group. Guards against a membership cycle the same way computeLayeredPositions
// does, by tracking the ids currently being visited.
export function findAncestorGroupIds(nodeId: string, edges: MembershipLink[]): string[] {
  const parentGroupIdsByChildId = new Map<string, string[]>();
  for (const edge of edges) {
    parentGroupIdsByChildId.set(edge.target, [...(parentGroupIdsByChildId.get(edge.target) ?? []), edge.source]);
  }

  const ancestorIds = new Set<string>();
  const visiting = new Set<string>();

  function visit(id: string): void {
    if (visiting.has(id)) return;
    visiting.add(id);
    for (const parentId of parentGroupIdsByChildId.get(id) ?? []) {
      if (!ancestorIds.has(parentId)) {
        ancestorIds.add(parentId);
        visit(parentId);
      }
    }
    visiting.delete(id);
  }

  visit(nodeId);
  return [...ancestorIds];
}

export interface InheritedRole {
  roleName: string;
  fromGroupLabel: string;
}

export interface EffectiveRoles {
  ownRoleNames: string[];
  inheritedRoles: InheritedRole[];
}

// Computes, for every node, which roles it holds directly versus which it
// inherits by being a (possibly transitive) member of a group that holds a
// role. A role already held directly is not duplicated as inherited.
export function buildEffectiveRolesByNodeId(
  nodeIds: string[],
  edges: MembershipLink[],
  roleNamesByNodeId: Map<string, string[]>,
  labelByNodeId: Map<string, string>,
): Map<string, EffectiveRoles> {
  const result = new Map<string, EffectiveRoles>();

  for (const nodeId of nodeIds) {
    const ownRoleNames = roleNamesByNodeId.get(nodeId) ?? [];
    const ownRoleNameSet = new Set(ownRoleNames);
    const inheritedRoles: InheritedRole[] = [];
    const seenKeys = new Set<string>();

    for (const groupId of findAncestorGroupIds(nodeId, edges)) {
      const groupLabel = labelByNodeId.get(groupId) ?? groupId;
      for (const roleName of roleNamesByNodeId.get(groupId) ?? []) {
        if (ownRoleNameSet.has(roleName)) continue;

        const key = `${roleName}::${groupId}`;
        if (seenKeys.has(key)) continue;
        seenKeys.add(key);
        inheritedRoles.push({ roleName, fromGroupLabel: groupLabel });
      }
    }

    result.set(nodeId, { ownRoleNames, inheritedRoles });
  }

  return result;
}

export function annotateNodesWithInheritedRoles(
  nodes: GraphNode[],
  effectiveRolesByNodeId: Map<string, EffectiveRoles>,
): GraphNode[] {
  return nodes.map((node) => {
    const inheritedRoleNames = [
      ...new Set((effectiveRolesByNodeId.get(node.id)?.inheritedRoles ?? []).map((role) => role.roleName)),
    ];
    return { ...node, data: { ...node.data, inheritedRoleNames } };
  });
}

export type ConnectionAction =
  { type: "add-group-member"; groupId: string; principal: PrincipalRef } | { type: "invalid"; reasonKey: string };

// The connection must be dragged from the group's right handle to the new
// member's left handle, matching the direction of the rendered membership
// edges (parent's right to child's left).
export function resolveConnectionAction(params: {
  sourceKind: EntityKind;
  sourceEntityId: string;
  targetKind: EntityKind;
  targetEntityId: string;
}): ConnectionAction {
  const { sourceKind, sourceEntityId, targetKind, targetEntityId } = params;

  if (sourceKind === targetKind && sourceEntityId === targetEntityId) {
    return { type: "invalid", reasonKey: "graph.invalidConnection.self" };
  }

  if (sourceKind !== "group") {
    return { type: "invalid", reasonKey: "graph.invalidConnection.mustStartFromGroup" };
  }

  const principalType = principalTypeForKind(targetKind);
  if (principalType === null) {
    return { type: "invalid", reasonKey: "graph.invalidConnection.memberKind" };
  }

  return {
    type: "add-group-member",
    groupId: sourceEntityId,
    principal: { principalType, principalId: targetEntityId },
  };
}

export type NodeDeleteAction =
  { type: "delete-group"; groupId: string } | { type: "delete-service-account"; serviceAccountId: string };

export function resolveNodeDeleteAction(kind: DeletableEntityKind, entityId: string): NodeDeleteAction {
  switch (kind) {
    case "group":
      return { type: "delete-group", groupId: entityId };
    case "service-account":
      return { type: "delete-service-account", serviceAccountId: entityId };
  }
}

export type EdgeDeleteAction = { type: "remove-group-member"; groupId: string; principal: PrincipalRef };

export function resolveEdgeDeleteAction(data: GraphEdgeData): EdgeDeleteAction {
  return { type: "remove-group-member", groupId: data.groupId, principal: data.principal };
}
