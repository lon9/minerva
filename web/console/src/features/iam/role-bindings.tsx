import { type ApiClients, getErrorMessage, PrincipalType } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, useQueryParam, useTableLabels } from "@minerva/shell";
import {
  Button,
  ConfirmDialog,
  DataTable,
  type DataTableColumn,
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  EmptyState,
  FormField,
  PageHeader,
  Select,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { useCurrentProject } from "../../lib/current-project-context";
import { principalTypeKey, ROLE_BINDING_PRINCIPAL_TYPES } from "./principal-model";
import { PrincipalSelect } from "./principal-select";
import { RoleSelect } from "./role-select";
import { usePrincipalNames } from "./use-principal-names";

interface RoleBindingRow {
  roleBindingId: string;
  principal?: { principalType: number; principalId: string };
  roleId: string;
  systemManaged?: boolean;
}

const roleBindingsQueryKey = (projectId: string) => ["role-bindings", projectId] as const;

export function RoleBindingList({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const { projectId } = useCurrentProject();
  const [query, setQuery] = useQueryParam("q");
  const [createOpen, setCreateOpen] = useState(false);
  const [principalType, setPrincipalType] = useState<PrincipalType>(PrincipalType.USER);
  const [principalId, setPrincipalId] = useState("");
  const [roleId, setRoleId] = useState("");
  const [createError, setCreateError] = useState("");
  const [toDelete, setToDelete] = useState<RoleBindingRow | null>(null);
  const tableLabels = useTableLabels(t("roleBindings.filter"));
  const principalName = usePrincipalNames(apiClients, projectId);

  const bindingsQuery = useQuery({
    queryKey: roleBindingsQueryKey(projectId),
    queryFn: async () => await apiClients.iamAdmin.listRoleBindings({ projectId }),
    enabled: projectId !== "",
  });
  const rolesQuery = useQuery({
    queryKey: ["roles-lookup", projectId],
    queryFn: async () => await apiClients.iamAdmin.listRoles({ projectId }),
    enabled: projectId !== "",
  });
  const bindings: readonly RoleBindingRow[] = bindingsQuery.data?.roleBindings ?? [];
  const roleNames = new Map((rolesQuery.data?.roles ?? []).map((role) => [role.roleId, role.name]));
  const roleName = (id: string): string => roleNames.get(id) || id;

  const refresh = (): void => {
    void queryClient.invalidateQueries({ queryKey: roleBindingsQueryKey(projectId) });
  };

  // UI-side error handling only surfaces the server's decision; CheckPermission
  // on the server is the sole authorization check (web-console-design.md 9章).
  const createMutation = useMutation({
    mutationFn: async () =>
      await apiClients.iamAdmin.createRoleBinding({ projectId, principal: { principalType, principalId }, roleId }),
    onSuccess: () => {
      setCreateOpen(false);
      toast({ title: t("roleBindings.created") });
      refresh();
    },
    onError: (error) => setCreateError(getErrorMessage(error, t("roleBindings.createFailed"))),
  });

  const deleteMutation = useMutation({
    mutationFn: async (roleBindingId: string) => await apiClients.iamAdmin.deleteRoleBinding({ roleBindingId }),
    onSuccess: () => {
      toast({ title: t("roleBindings.deleted") });
      refresh();
    },
    onError: (error) =>
      toast({ title: getErrorMessage(error, t("roleBindings.deleteFailed")), variant: "destructive" }),
    onSettled: () => setToDelete(null),
  });

  const handleCreateOpenChange = (open: boolean): void => {
    setCreateOpen(open);
    if (open) {
      setPrincipalType(PrincipalType.USER);
      setPrincipalId("");
      setRoleId("");
      setCreateError("");
    }
  };

  const columns: readonly DataTableColumn<RoleBindingRow>[] = [
    {
      id: "type",
      header: t("roleBindings.typeHeader"),
      sortValue: (row) => t(principalTypeKey(row.principal?.principalType)),
      cell: (row) => t(principalTypeKey(row.principal?.principalType)),
    },
    {
      id: "principal",
      header: t("roleBindings.principalHeader"),
      sortValue: (row) => principalName(row.principal),
      cell: (row) => principalName(row.principal),
    },
    {
      id: "role",
      header: t("common.role"),
      sortValue: (row) => roleName(row.roleId),
      cell: (row) => roleName(row.roleId),
    },
    {
      id: "actions",
      header: t("common.actions"),
      cell: (row) => (
        <div className="flex items-center gap-2">
          <Button
            variant="destructive"
            size="sm"
            aria-label={t("roleBindings.deleteBinding", { name: principalName(row.principal) })}
            disabled={deleteMutation.isPending || row.systemManaged}
            onClick={() => setToDelete(row)}
          >
            {t("common.delete")}
          </Button>
          {row.systemManaged ? (
            <span className="text-sm text-muted-foreground">{t("roleBindings.systemManaged")}</span>
          ) : null}
        </div>
      ),
    },
  ];

  return (
    <div className="p-8">
      <PageHeader
        title={t("roleBindings.title")}
        description={t("roleBindings.description")}
        actions={<Button onClick={() => handleCreateOpenChange(true)}>{t("roleBindings.create")}</Button>}
      />

      <Dialog open={createOpen} onOpenChange={handleCreateOpenChange}>
        <DialogContent aria-describedby={undefined}>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              setCreateError("");
              createMutation.mutate();
            }}
            className="grid gap-4"
          >
            <DialogHeader>
              <DialogTitle>{t("roleBindings.create")}</DialogTitle>
            </DialogHeader>
            <FormField label={t("principalSelect.type")}>
              {(controlProps) => (
                <Select
                  {...controlProps}
                  options={ROLE_BINDING_PRINCIPAL_TYPES.map((type) => ({
                    value: String(type),
                    label: t(principalTypeKey(type)),
                  }))}
                  value={String(principalType)}
                  onValueChange={(next) => {
                    setPrincipalType(Number(next) as PrincipalType);
                    setPrincipalId("");
                  }}
                />
              )}
            </FormField>
            <PrincipalSelect
              apiClients={apiClients}
              projectId={projectId}
              principalType={principalType}
              value={principalId}
              onChange={setPrincipalId}
              label={t("principalSelect.principal")}
            />
            <RoleSelect
              apiClients={apiClients}
              projectId={projectId}
              value={roleId}
              onChange={setRoleId}
              label={t("principalSelect.roleLabel")}
            />
            {createError ? (
              <p role="alert" className="text-sm text-destructive">
                {createError}
              </p>
            ) : null}
            <div className="flex justify-end gap-2">
              <Button type="button" variant="outline" onClick={() => handleCreateOpenChange(false)}>
                {t("common.cancel")}
              </Button>
              <Button type="submit" disabled={principalId === "" || roleId === "" || createMutation.isPending}>
                {t("common.create")}
              </Button>
            </div>
          </form>
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={toDelete !== null}
        onOpenChange={(open) => {
          if (!open) setToDelete(null);
        }}
        title={t("roleBindings.deleteTitle")}
        description={t("roleBindings.deleteDescription", {
          role: toDelete ? roleName(toDelete.roleId) : "",
          principal: toDelete ? principalName(toDelete.principal) : "",
        })}
        confirmLabel={t("roleBindings.deleteConfirm")}
        cancelLabel={t("common.cancel")}
        pending={deleteMutation.isPending}
        onConfirm={() => toDelete && deleteMutation.mutate(toDelete.roleBindingId)}
      />

      {bindingsQuery.isError ? (
        <LoadError
          title={t("roleBindings.loadFailed")}
          error={bindingsQuery.error}
          onRetry={() => bindingsQuery.refetch()}
        />
      ) : (
        <DataTable
          columns={columns}
          data={bindings}
          getRowId={(row) => row.roleBindingId}
          labels={tableLabels}
          filterText={(row) => `${principalName(row.principal)} ${roleName(row.roleId)}`}
          query={query}
          onQueryChange={setQuery}
          loading={bindingsQuery.isPending}
          emptyState={<EmptyState title={t("roleBindings.empty")} description={t("roleBindings.emptyDescription")} />}
        />
      )}
    </div>
  );
}
