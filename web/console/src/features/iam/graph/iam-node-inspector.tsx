import type { ApiClients } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { OneTimeSecretDialog } from "@minerva/shell";
import { Button, ConfirmDialog } from "@minerva/ui";
import React, { useState } from "react";
import { RoleSelect } from "../role-select";
import {
  performCreateRoleBinding,
  performDeleteRoleBinding,
  performNodeDelete,
  performRotateServiceAccountKey,
} from "./graph-actions";
import {
  type DeletableEntityKind,
  entityKindKey,
  type GraphNode,
  type InheritedRole,
  principalRefForNode,
  type ResolvedRoleBinding,
} from "./graph-model";

interface IamNodeInspectorProps {
  apiClients: ApiClients;
  projectId: string;
  node: GraphNode;
  roleBindings: ResolvedRoleBinding[];
  inheritedRoles: InheritedRole[];
  onClose: () => void;
  onRoleBindingsChanged: () => void;
  onEntityDeleted: () => void;
}

// Shown in-canvas when a node is selected so role assignment, service
// account key rotation, and entity deletion never require leaving the graph.
export function IamNodeInspector({
  apiClients,
  projectId,
  node,
  roleBindings,
  inheritedRoles,
  onClose,
  onRoleBindingsChanged,
  onEntityDeleted,
}: IamNodeInspectorProps): React.ReactElement {
  const { t } = useTranslation();
  const { kind, entityId, label } = node.data;
  const [selectedRoleId, setSelectedRoleId] = useState("");
  const [rotatedSecret, setRotatedSecret] = useState<{ clientId: string; clientSecret: string } | null>(null);
  const [confirmingDelete, setConfirmingDelete] = useState(false);
  const kindLabel = t(`graph.kind.${entityKindKey(kind)}`);
  const [actionError, setActionError] = useState("");
  const [isBusy, setIsBusy] = useState(false);

  const handleAddRole = async (): Promise<void> => {
    const principal = principalRefForNode(kind, entityId);
    if (!principal || !selectedRoleId) return;

    setIsBusy(true);
    const result = await performCreateRoleBinding(apiClients, { projectId, principal, roleId: selectedRoleId }, t);
    setIsBusy(false);

    if (!result.ok) {
      setActionError(result.error ?? t("roleBindings.createFailed"));
      return;
    }
    setSelectedRoleId("");
    setActionError("");
    onRoleBindingsChanged();
  };

  const handleRemoveRole = async (bindingId: string): Promise<void> => {
    setIsBusy(true);
    const result = await performDeleteRoleBinding(apiClients, bindingId, t);
    setIsBusy(false);

    if (!result.ok) {
      setActionError(result.error ?? t("roleBindings.deleteFailed"));
      return;
    }
    setActionError("");
    onRoleBindingsChanged();
  };

  const handleRotateKey = async (): Promise<void> => {
    setIsBusy(true);
    const result = await performRotateServiceAccountKey(apiClients, entityId, t);
    setIsBusy(false);

    if (!result.ok) {
      setActionError(result.error ?? t("serviceAccounts.rotateFailed"));
      return;
    }
    setActionError("");
    setRotatedSecret({ clientId: result.clientId ?? "", clientSecret: result.clientSecret ?? "" });
  };

  const handleDelete = async (): Promise<void> => {
    setIsBusy(true);
    const result = await performNodeDelete(apiClients, kind as DeletableEntityKind, entityId, t);
    setIsBusy(false);
    setConfirmingDelete(false);

    if (!result.ok) {
      setActionError(result.error ?? t("graph.nodeDeleteFailed"));
      return;
    }
    setActionError("");
    onEntityDeleted();
  };

  return (
    <aside className="iam-node-inspector">
      <div className="flex items-start justify-between gap-2">
        <div>
          <div className="text-xs text-muted-foreground">{kindLabel}</div>
          <div className="font-medium break-all">{label}</div>
        </div>
        <Button variant="ghost" size="sm" onClick={onClose}>
          {t("common.close")}
        </Button>
      </div>

      {actionError && (
        <p role="alert" className="mt-2 text-sm text-destructive">
          {actionError}
        </p>
      )}

      <div className="mt-4">
        <h3 className="text-sm font-semibold mb-2">{t("graph.inspector.roles")}</h3>
        <ul className="space-y-1 mb-2">
          {roleBindings.map((binding) => (
            <li key={binding.roleBindingId} className="flex items-center justify-between gap-2 text-sm">
              <span>{binding.roleName}</span>
              <Button
                size="sm"
                variant="outline"
                disabled={isBusy || binding.systemManaged}
                title={binding.systemManaged ? t("roleBindings.systemManaged") : undefined}
                aria-label={t("graph.inspector.removeRole", { name: binding.roleName })}
                onClick={() => handleRemoveRole(binding.roleBindingId)}
              >
                {t("graph.inspector.remove")}
              </Button>
            </li>
          ))}
          {roleBindings.length === 0 && <li className="text-sm text-muted-foreground">{t("graph.noRoles")}</li>}
        </ul>
        <div className="flex items-end gap-2">
          <div className="flex-1">
            <RoleSelect
              apiClients={apiClients}
              projectId={projectId}
              value={selectedRoleId}
              onChange={setSelectedRoleId}
              label={t("graph.inspector.role")}
            />
          </div>
          <Button size="sm" disabled={!selectedRoleId || isBusy} onClick={handleAddRole}>
            {t("graph.inspector.addRole")}
          </Button>
        </div>
      </div>

      <div className="mt-4">
        <h3 className="text-sm font-semibold mb-2">{t("graph.inspector.inheritedRoles")}</h3>
        {inheritedRoles.length > 0 ? (
          <ul className="space-y-1">
            {inheritedRoles.map((role) => (
              <li key={`${role.roleName}:${role.fromGroupLabel}`} className="text-sm text-muted-foreground">
                {role.roleName}{" "}
                <span className="text-xs">
                  {t("graph.inspector.inheritedFromGroup", { group: role.fromGroupLabel })}
                </span>
              </li>
            ))}
          </ul>
        ) : (
          <p className="text-sm text-muted-foreground">{t("graph.inspector.noInheritedRoles")}</p>
        )}
      </div>

      {kind === "service-account" && (
        <div className="mt-4">
          <h3 className="text-sm font-semibold mb-2">{t("graph.inspector.key")}</h3>
          <Button size="sm" disabled={isBusy} onClick={handleRotateKey}>
            {t("graph.inspector.rotateKey")}
          </Button>
          <OneTimeSecretDialog secret={rotatedSecret} onClose={() => setRotatedSecret(null)} />
        </div>
      )}

      {node.deletable && (
        <div className="mt-4">
          <Button size="sm" variant="destructive" disabled={isBusy} onClick={() => setConfirmingDelete(true)}>
            {t("graph.inspector.delete")}
          </Button>
          <ConfirmDialog
            open={confirmingDelete}
            onOpenChange={setConfirmingDelete}
            title={t("graph.inspector.deleteTitle", { kind: kindLabel })}
            description={t("graph.inspector.deleteDescription", { name: label })}
            confirmLabel={t("graph.inspector.delete")}
            cancelLabel={t("common.cancel")}
            confirmText={label}
            typeToConfirmLabel={t("graph.inspector.typeToConfirm", { name: label })}
            pending={isBusy}
            onConfirm={handleDelete}
          />
        </div>
      )}
    </aside>
  );
}
