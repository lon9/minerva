import { type ApiClients, getErrorMessage } from "@minerva/api-client";
import type { Translate } from "../../configs/env-text";
import {
  type DeletableEntityKind,
  type GraphEdgeData,
  type PrincipalRef,
  parseNodeId,
  resolveConnectionAction,
  resolveEdgeDeleteAction,
  resolveNodeDeleteAction,
} from "./graph-model";

export interface ActionResult {
  ok: boolean;
  error?: string;
}

export interface RotateServiceAccountKeyResult extends ActionResult {
  clientId?: string;
  clientSecret?: string;
}

export async function performConnect(
  apiClients: ApiClients,
  connection: { source: string | null; target: string | null },
  t: Translate,
): Promise<ActionResult> {
  const source = connection.source ? parseNodeId(connection.source) : null;
  const target = connection.target ? parseNodeId(connection.target) : null;
  if (!source || !target) {
    return { ok: false, error: t("graph.invalidConnection.unresolvedNodes") };
  }

  const action = resolveConnectionAction({
    sourceKind: source.kind,
    sourceEntityId: source.entityId,
    targetKind: target.kind,
    targetEntityId: target.entityId,
  });

  if (action.type === "invalid") {
    return { ok: false, error: t(action.reasonKey) };
  }

  try {
    await apiClients.iamAdmin.addGroupMember({ groupId: action.groupId, member: action.principal });
    return { ok: true };
  } catch (error) {
    return { ok: false, error: getErrorMessage(error, t("graph.connectionFailed")) };
  }
}

export async function performEdgeDelete(
  apiClients: ApiClients,
  edgeData: GraphEdgeData,
  t: Translate,
): Promise<ActionResult> {
  const action = resolveEdgeDeleteAction(edgeData);

  try {
    await apiClients.iamAdmin.removeGroupMember({ groupId: action.groupId, member: action.principal });
    return { ok: true };
  } catch (error) {
    return { ok: false, error: getErrorMessage(error, t("graph.edgeDeleteFailed")) };
  }
}

export async function performNodeDelete(
  apiClients: ApiClients,
  kind: DeletableEntityKind,
  entityId: string,
  t: Translate,
): Promise<ActionResult> {
  const action = resolveNodeDeleteAction(kind, entityId);

  try {
    if (action.type === "delete-group") {
      await apiClients.iamAdmin.deleteGroup({ groupId: action.groupId });
    } else {
      await apiClients.iamAdmin.deleteServiceAccount({ serviceAccountId: action.serviceAccountId });
    }
    return { ok: true };
  } catch (error) {
    return { ok: false, error: getErrorMessage(error, t("graph.nodeDeleteFailed")) };
  }
}

export async function performRotateServiceAccountKey(
  apiClients: ApiClients,
  serviceAccountId: string,
  t: Translate,
): Promise<RotateServiceAccountKeyResult> {
  try {
    const response = await apiClients.iamAdmin.rotateServiceAccountKey({ serviceAccountId });
    return { ok: true, clientId: response.clientId, clientSecret: response.clientSecret };
  } catch (error) {
    return { ok: false, error: getErrorMessage(error, t("graph.rotateKeyFailed")) };
  }
}

export async function performCreateRoleBinding(
  apiClients: ApiClients,
  params: { projectId: string; principal: PrincipalRef; roleId: string },
  t: Translate,
): Promise<ActionResult> {
  try {
    await apiClients.iamAdmin.createRoleBinding(params);
    return { ok: true };
  } catch (error) {
    return { ok: false, error: getErrorMessage(error, t("graph.assignRoleFailed")) };
  }
}

export async function performDeleteRoleBinding(
  apiClients: ApiClients,
  roleBindingId: string,
  t: Translate,
): Promise<ActionResult> {
  try {
    await apiClients.iamAdmin.deleteRoleBinding({ roleBindingId });
    return { ok: true };
  } catch (error) {
    return { ok: false, error: getErrorMessage(error, t("graph.removeRoleFailed")) };
  }
}
