import { getErrorMessage, type IdentityProvider, type OperatorApiClients } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, useQueryParam, useTableLabels } from "@minerva/shell";
import {
  Button,
  ConfirmDialog,
  DataTable,
  type DataTableColumn,
  EmptyState,
  PageHeader,
  StatusBadge,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { ProviderDialog } from "./provider-dialog";
import { IDENTITY_PROVIDERS_QUERY_KEY } from "./query-keys";

/**
 * Login identity providers (ADR-0120): generic OIDC and GitHub, DB-managed.
 * client_secret is write-only - the dialog never prefills it and the list RPC
 * never returns it. source=config rows are seeded from IAM Admin's startup
 * config, so they can only be enabled/disabled here (the server enforces it
 * too; the UI just doesn't offer the dead buttons).
 */
export function IdentityProvidersList({ apiClients }: { apiClients: OperatorApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const [query, setQuery] = useQueryParam("q");
  const [dialogOpen, setDialogOpen] = useState(false);
  const [editing, setEditing] = useState<IdentityProvider | null>(null);
  const [toDelete, setToDelete] = useState<IdentityProvider | null>(null);
  const tableLabels = useTableLabels(t("identityProviders.filter"));

  const providersQuery = useQuery({
    queryKey: IDENTITY_PROVIDERS_QUERY_KEY,
    queryFn: () => apiClients.iamPlatformAdmin.listIdentityProviders({}),
  });

  const refresh = (): void => {
    void queryClient.invalidateQueries({ queryKey: IDENTITY_PROVIDERS_QUERY_KEY });
  };

  const enabledMutation = useMutation({
    mutationFn: async ({ id, enabled }: { id: string; enabled: boolean }) =>
      await apiClients.iamPlatformAdmin.setIdentityProviderEnabled({ identityProviderId: id, enabled }),
    onSuccess: () => {
      toast({ title: t("identityProviders.enabledChanged") });
      refresh();
    },
    onError: (err) =>
      toast({ title: getErrorMessage(err, t("identityProviders.enabledChangeFailed")), variant: "destructive" }),
  });

  const deleteMutation = useMutation({
    mutationFn: async (id: string) =>
      await apiClients.iamPlatformAdmin.deleteIdentityProvider({ identityProviderId: id }),
    onSuccess: () => {
      toast({ title: t("identityProviders.deleted") });
      refresh();
    },
    onError: (err) =>
      toast({ title: getErrorMessage(err, t("identityProviders.deleteFailed")), variant: "destructive" }),
    onSettled: () => setToDelete(null),
  });

  const openDialog = (provider: IdentityProvider | null): void => {
    setEditing(provider);
    setDialogOpen(true);
  };

  const columns: readonly DataTableColumn<IdentityProvider>[] = [
    {
      id: "name",
      header: t("identityProviders.name"),
      sortValue: (row) => row.displayName,
      cell: (row) => row.displayName,
    },
    {
      id: "id",
      header: t("identityProviders.id"),
      sortValue: (row) => row.identityProviderId,
      cell: (row) => <span className="whitespace-nowrap font-mono text-xs">{row.identityProviderId}</span>,
    },
    { id: "type", header: t("identityProviders.type"), sortValue: (row) => row.type, cell: (row) => row.type },
    { id: "endpoint", header: t("identityProviders.endpoint"), cell: (row) => row.issuer || row.baseUrl || "—" },
    { id: "source", header: t("identityProviders.source"), sortValue: (row) => row.source, cell: (row) => row.source },
    {
      id: "state",
      header: t("identityProviders.state"),
      sortValue: (row) => (row.enabled ? 1 : 0),
      cell: (row) =>
        row.enabled ? (
          <StatusBadge tone="success">{t("identityProviders.enabled")}</StatusBadge>
        ) : (
          <StatusBadge tone="neutral">{t("identityProviders.disabled")}</StatusBadge>
        ),
    },
    {
      id: "actions",
      header: t("common.actions"),
      cell: (row) => (
        <div className="flex flex-wrap gap-2">
          <Button
            variant="outline"
            size="sm"
            aria-label={t(row.enabled ? "identityProviders.disableLabel" : "identityProviders.enableLabel", {
              name: row.displayName,
            })}
            disabled={enabledMutation.isPending}
            onClick={() => enabledMutation.mutate({ id: row.identityProviderId, enabled: !row.enabled })}
          >
            {t(row.enabled ? "identityProviders.disable" : "identityProviders.enable")}
          </Button>
          {row.source !== "config" ? (
            <>
              <Button
                variant="outline"
                size="sm"
                aria-label={t("identityProviders.editLabel", { name: row.displayName })}
                onClick={() => openDialog(row)}
              >
                {t("common.edit")}
              </Button>
              <Button
                variant="destructive"
                size="sm"
                aria-label={t("identityProviders.deleteLabel", { name: row.displayName })}
                onClick={() => setToDelete(row)}
              >
                {t("common.delete")}
              </Button>
            </>
          ) : null}
        </div>
      ),
    },
  ];

  return (
    <div className="space-y-6 p-8">
      <PageHeader
        title={t("identityProviders.title")}
        description={t("identityProviders.description")}
        actions={<Button onClick={() => openDialog(null)}>{t("identityProviders.add")}</Button>}
      />

      {providersQuery.isError ? (
        <LoadError
          title={t("identityProviders.loadFailed")}
          error={providersQuery.error}
          onRetry={() => providersQuery.refetch()}
        />
      ) : (
        <DataTable
          columns={columns}
          data={providersQuery.data?.providers ?? []}
          getRowId={(row) => row.identityProviderId}
          labels={tableLabels}
          filterText={(row) => `${row.displayName} ${row.identityProviderId} ${row.type} ${row.issuer} ${row.baseUrl}`}
          query={query}
          onQueryChange={setQuery}
          loading={providersQuery.isPending}
          emptyState={
            <EmptyState title={t("identityProviders.empty")} description={t("identityProviders.emptyDescription")} />
          }
        />
      )}

      <ProviderDialog apiClients={apiClients} open={dialogOpen} editing={editing} onOpenChange={setDialogOpen} />

      <ConfirmDialog
        open={toDelete !== null}
        onOpenChange={(open) => !open && setToDelete(null)}
        title={t("identityProviders.deleteTitle")}
        description={t("identityProviders.deleteDescription", { id: toDelete?.identityProviderId ?? "" })}
        confirmLabel={t("identityProviders.deleteConfirm")}
        cancelLabel={t("common.cancel")}
        confirmText={toDelete?.identityProviderId ?? ""}
        typeToConfirmLabel={t("identityProviders.typeToConfirm", { id: toDelete?.identityProviderId ?? "" })}
        pending={deleteMutation.isPending}
        onConfirm={() => toDelete && deleteMutation.mutate(toDelete.identityProviderId)}
      />
    </div>
  );
}
