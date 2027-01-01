import { type ApiClients, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, type OneTimeSecret, OneTimeSecretDialog, useQueryParam, useTableLabels } from "@minerva/shell";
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
  Input,
  PageHeader,
  tableLinkClassName,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { Link } from "react-router-dom";
import { useCurrentProject } from "../../lib/current-project-context";
import { IdCell } from "../../lib/id-cell";
import { formatScopedParam } from "../../lib/routing/scoped-id";
import { serviceAccountsQueryKey } from "./service-account-model";

type ServiceAccountRow = { serviceAccountId: string; name: string };

export function ServiceAccountList({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const { projectId } = useCurrentProject();
  const [query, setQuery] = useQueryParam("q");
  const [createOpen, setCreateOpen] = useState(false);
  const [name, setName] = useState("");
  const [createError, setCreateError] = useState("");
  const [secret, setSecret] = useState<OneTimeSecret | null>(null);
  const [toDelete, setToDelete] = useState<ServiceAccountRow | null>(null);
  const tableLabels = useTableLabels(t("serviceAccounts.filter"));

  const accountsQuery = useQuery({
    queryKey: serviceAccountsQueryKey(projectId),
    queryFn: async () => await apiClients.iamAdmin.listServiceAccounts({ projectId }),
    enabled: projectId !== "",
  });
  const accounts: readonly ServiceAccountRow[] = accountsQuery.data?.serviceAccounts ?? [];

  const refresh = (): void => {
    void queryClient.invalidateQueries({ queryKey: serviceAccountsQueryKey(projectId) });
  };

  // UI-side error handling only surfaces the server's decision; CheckPermission
  // on the server is the sole authorization check (web-console-design.md 9章).
  const createMutation = useMutation({
    mutationFn: async () => await apiClients.iamAdmin.createServiceAccount({ projectId, name: name.trim() }),
    onSuccess: (response) => {
      setCreateOpen(false);
      setSecret({ clientId: response.clientId, clientSecret: response.clientSecret });
      refresh();
    },
    onError: (error) => setCreateError(getErrorMessage(error, t("serviceAccounts.createFailed"))),
  });

  const deleteMutation = useMutation({
    mutationFn: async (serviceAccountId: string) =>
      await apiClients.iamAdmin.deleteServiceAccount({ serviceAccountId }),
    onSuccess: () => {
      toast({ title: t("serviceAccounts.deleted") });
      refresh();
    },
    onError: (error) =>
      toast({ title: getErrorMessage(error, t("serviceAccounts.deleteFailed")), variant: "destructive" }),
    onSettled: () => setToDelete(null),
  });

  const handleCreateOpenChange = (open: boolean): void => {
    setCreateOpen(open);
    if (open) {
      setName("");
      setCreateError("");
    }
  };

  const columns: readonly DataTableColumn<ServiceAccountRow>[] = [
    {
      id: "name",
      header: t("common.name"),
      sortValue: (row) => row.name,
      cell: (row) => (
        <Link to={formatScopedParam(row.name, row.serviceAccountId)} className={tableLinkClassName}>
          {row.name}
        </Link>
      ),
    },
    { id: "id", header: t("common.id"), cell: (row) => <IdCell id={row.serviceAccountId} /> },
    {
      id: "actions",
      header: t("common.actions"),
      cell: (row) => (
        <Button
          variant="destructive"
          size="sm"
          aria-label={t("serviceAccounts.deleteAccount", { name: row.name })}
          disabled={deleteMutation.isPending}
          onClick={() => setToDelete(row)}
        >
          {t("common.delete")}
        </Button>
      ),
    },
  ];

  return (
    <div className="p-8">
      <PageHeader
        title={t("serviceAccounts.title")}
        description={t("serviceAccounts.description")}
        actions={<Button onClick={() => handleCreateOpenChange(true)}>{t("serviceAccounts.create")}</Button>}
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
              <DialogTitle>{t("serviceAccounts.create")}</DialogTitle>
            </DialogHeader>
            <FormField label={t("common.name")} error={createError}>
              {(controlProps) => (
                <Input
                  {...controlProps}
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  placeholder={t("serviceAccounts.namePlaceholder")}
                  autoComplete="off"
                />
              )}
            </FormField>
            <div className="flex justify-end gap-2">
              <Button type="button" variant="outline" onClick={() => handleCreateOpenChange(false)}>
                {t("common.cancel")}
              </Button>
              <Button type="submit" disabled={name.trim() === "" || createMutation.isPending}>
                {t("common.create")}
              </Button>
            </div>
          </form>
        </DialogContent>
      </Dialog>

      <OneTimeSecretDialog secret={secret} onClose={() => setSecret(null)} />

      <ConfirmDialog
        open={toDelete !== null}
        onOpenChange={(open) => {
          if (!open) setToDelete(null);
        }}
        title={t("serviceAccounts.deleteTitle")}
        description={t("serviceAccounts.deleteDescription", { name: toDelete?.name })}
        confirmLabel={t("serviceAccounts.deleteConfirm")}
        cancelLabel={t("common.cancel")}
        confirmText={toDelete?.name ?? ""}
        typeToConfirmLabel={t("serviceAccounts.typeToConfirm", { name: toDelete?.name })}
        pending={deleteMutation.isPending}
        onConfirm={() => toDelete && deleteMutation.mutate(toDelete.serviceAccountId)}
      />

      {accountsQuery.isError ? (
        <LoadError
          title={t("serviceAccounts.loadFailed")}
          error={accountsQuery.error}
          onRetry={() => accountsQuery.refetch()}
        />
      ) : (
        <DataTable
          columns={columns}
          data={accounts}
          getRowId={(row) => row.serviceAccountId}
          labels={tableLabels}
          filterText={(row) => row.name}
          query={query}
          onQueryChange={setQuery}
          loading={accountsQuery.isPending}
          emptyState={
            <EmptyState title={t("serviceAccounts.empty")} description={t("serviceAccounts.emptyDescription")} />
          }
        />
      )}
    </div>
  );
}
