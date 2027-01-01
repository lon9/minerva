import { type ApiClients, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, useQueryParam, useTableLabels } from "@minerva/shell";
import { Button, ConfirmDialog, DataTable, type DataTableColumn, EmptyState, useToast } from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { useCurrentProject } from "../../lib/current-project-context";
import { RoleFormDialog } from "./role-form-dialog";
import { isCustomRole, type RoleRow, rolesQueryKey, roleTypeKey } from "./role-model";

interface RoleManagerPanelProps {
  apiClients: ApiClients;
  /** Keep the filter in `?q=` (the Roles page). Off inside the graph's dialog, which must not touch the graph's URL. */
  filterInUrl?: boolean;
}

// Shared by the standalone Roles page and the IAM graph editor's "Manage
// Roles" dialog, so custom role creation and permission editing work
// in-canvas without navigating away from the graph.
export function RoleManagerPanel({ apiClients, filterInUrl = false }: RoleManagerPanelProps): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const { projectId } = useCurrentProject();
  const [urlQuery, setUrlQuery] = useQueryParam("q");
  const [localQuery, setLocalQuery] = useState("");
  const [formRole, setFormRole] = useState<RoleRow | null | undefined>(undefined);
  const [toDelete, setToDelete] = useState<RoleRow | null>(null);
  const tableLabels = useTableLabels(t("roles.filter"));

  const rolesQuery = useQuery({
    queryKey: rolesQueryKey(projectId),
    queryFn: async () => await apiClients.iamAdmin.listRoles({ projectId }),
    enabled: projectId !== "",
  });
  const roles: readonly RoleRow[] = rolesQuery.data?.roles ?? [];

  const deleteMutation = useMutation({
    mutationFn: async (roleId: string) => await apiClients.iamAdmin.deleteCustomRole({ roleId }),
    onSuccess: () => {
      toast({ title: t("roles.deleted") });
      void queryClient.invalidateQueries({ queryKey: rolesQueryKey(projectId) });
    },
    onError: (error) => toast({ title: getErrorMessage(error, t("roles.deleteFailed")), variant: "destructive" }),
    onSettled: () => setToDelete(null),
  });

  const columns: readonly DataTableColumn<RoleRow>[] = [
    { id: "name", header: t("common.name"), sortValue: (row) => row.name, cell: (row) => row.name },
    { id: "type", header: t("roles.typeHeader"), cell: (row) => t(roleTypeKey(row.type)) },
    {
      id: "permissions",
      header: t("roles.permissionsHeader"),
      cell: (row) => (
        <span className="text-muted-foreground">
          {row.permissionKeys.length > 0 ? row.permissionKeys.join(", ") : t("roles.none")}
        </span>
      ),
    },
    {
      id: "actions",
      header: t("common.actions"),
      cell: (row) =>
        isCustomRole(row) ? (
          <div className="flex gap-2">
            <Button
              variant="outline"
              size="sm"
              aria-label={t("roles.editRole", { name: row.name })}
              onClick={() => setFormRole(row)}
            >
              {t("common.edit")}
            </Button>
            <Button
              variant="destructive"
              size="sm"
              aria-label={t("roles.deleteRole", { name: row.name })}
              disabled={deleteMutation.isPending}
              onClick={() => setToDelete(row)}
            >
              {t("common.delete")}
            </Button>
          </div>
        ) : null,
    },
  ];

  return (
    <div className="grid gap-4">
      <div>
        <Button onClick={() => setFormRole(null)}>{t("roles.create")}</Button>
      </div>

      <RoleFormDialog
        open={formRole !== undefined}
        apiClients={apiClients}
        projectId={projectId}
        role={formRole ?? null}
        onClose={() => setFormRole(undefined)}
      />

      <ConfirmDialog
        open={toDelete !== null}
        onOpenChange={(open) => {
          if (!open) setToDelete(null);
        }}
        title={t("roles.deleteTitle")}
        description={t("roles.deleteDescription", { name: toDelete?.name })}
        confirmLabel={t("roles.deleteConfirm")}
        cancelLabel={t("common.cancel")}
        confirmText={toDelete?.name ?? ""}
        typeToConfirmLabel={t("roles.typeToConfirm", { name: toDelete?.name })}
        pending={deleteMutation.isPending}
        onConfirm={() => toDelete && deleteMutation.mutate(toDelete.roleId)}
      />

      {rolesQuery.isError ? (
        <LoadError title={t("roles.loadFailed")} error={rolesQuery.error} onRetry={() => rolesQuery.refetch()} />
      ) : (
        <DataTable
          columns={columns}
          data={roles}
          getRowId={(row) => row.roleId}
          labels={tableLabels}
          filterText={(row) => row.name}
          query={filterInUrl ? urlQuery : localQuery}
          onQueryChange={filterInUrl ? setUrlQuery : setLocalQuery}
          loading={rolesQuery.isPending}
          emptyState={<EmptyState title={t("roles.empty")} description={t("roles.emptyDescription")} />}
        />
      )}
    </div>
  );
}
