import { type ApiClients, getErrorMessage } from "@minerva/api-client";
import { currentLocale, formatDateTime, useTranslation } from "@minerva/i18n";
import { LoadError, useTableLabels } from "@minerva/shell";
import { Button, ConfirmDialog, DataTable, type DataTableColumn, EmptyState, PageHeader, useToast } from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { IdCell } from "../../lib/id-cell";

const QUERY_KEY = ["mcp-clients"];

type McpClientRow = {
  clientId: string;
  name: string;
  consentTime?: { seconds: bigint };
  lastUseTime?: { seconds: bigint };
};

/** The signed-in user's own MCP clients (ADR-0165). */
export function McpClientList({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const [toDelete, setToDelete] = useState<McpClientRow | null>(null);
  const tableLabels = useTableLabels(t("mcpClients.filter"));

  const clientsQuery = useQuery({
    queryKey: QUERY_KEY,
    queryFn: async () => await apiClients.iamAdmin.listMcpClients({}),
  });
  const clients: readonly McpClientRow[] = clientsQuery.data?.mcpClients ?? [];

  const deleteMutation = useMutation({
    mutationFn: async (clientId: string) => await apiClients.iamAdmin.deleteMcpClient({ clientId }),
    onSuccess: () => {
      toast({ title: t("mcpClients.removed") });
      void queryClient.invalidateQueries({ queryKey: QUERY_KEY });
    },
    onError: (error) => toast({ title: getErrorMessage(error, t("mcpClients.removeFailed")), variant: "destructive" }),
    onSettled: () => setToDelete(null),
  });

  const time = (value: McpClientRow["consentTime"]): string =>
    value ? formatDateTime(Number(value.seconds) * 1000, currentLocale()) : "";

  const columns: readonly DataTableColumn<McpClientRow>[] = [
    { id: "name", header: t("common.name"), sortValue: (row) => row.name, cell: (row) => row.name },
    { id: "id", header: t("common.id"), cell: (row) => <IdCell id={row.clientId} /> },
    { id: "consented", header: t("mcpClients.allowedAt"), cell: (row) => time(row.consentTime) },
    { id: "used", header: t("mcpClients.lastUsedAt"), cell: (row) => time(row.lastUseTime) },
    {
      id: "actions",
      header: t("common.actions"),
      cell: (row) => (
        <Button
          variant="destructive"
          size="sm"
          aria-label={t("mcpClients.removeClient", { name: row.name })}
          disabled={deleteMutation.isPending}
          onClick={() => setToDelete(row)}
        >
          {t("mcpClients.remove")}
        </Button>
      ),
    },
  ];

  return (
    <div className="p-8">
      <PageHeader title={t("mcpClients.title")} description={t("mcpClients.description")} />

      <ConfirmDialog
        open={toDelete !== null}
        onOpenChange={(open) => {
          if (!open) setToDelete(null);
        }}
        title={t("mcpClients.removeTitle")}
        description={t("mcpClients.removeDescription", { name: toDelete?.name })}
        confirmLabel={t("mcpClients.remove")}
        cancelLabel={t("common.cancel")}
        pending={deleteMutation.isPending}
        onConfirm={() => toDelete && deleteMutation.mutate(toDelete.clientId)}
      />

      {clientsQuery.isError ? (
        <LoadError
          title={t("mcpClients.loadFailed")}
          error={clientsQuery.error}
          onRetry={() => clientsQuery.refetch()}
        />
      ) : (
        <DataTable
          columns={columns}
          data={clients}
          getRowId={(row) => row.clientId}
          labels={tableLabels}
          loading={clientsQuery.isPending}
          emptyState={<EmptyState title={t("mcpClients.empty")} description={t("mcpClients.emptyDescription")} />}
        />
      )}
    </div>
  );
}
