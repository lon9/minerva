import { type ApiClients, type ConfigRevision, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, TimestampCell, useQueryParam, useTableLabels } from "@minerva/shell";
import {
  Button,
  ConfirmDialog,
  DataTable,
  type DataTableColumn,
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DropdownMenuItem,
  EmptyState,
  PageHeader,
  RowActions,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { useCurrentProject } from "../../lib/current-project-context";
import { ConfigForm } from "./config-form";

interface ConfigListProps {
  apiClients: ApiClients;
}

function Lines({ lines }: { lines: readonly string[] }): React.ReactElement {
  return (
    <div className="font-mono text-xs">
      {lines.map((line) => (
        <div key={line}>{line}</div>
      ))}
    </div>
  );
}

export function ConfigList({ apiClients }: ConfigListProps): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const { projectId, environmentId } = useCurrentProject();
  const [query, setQuery] = useQueryParam("q");
  const [createOpen, setCreateOpen] = useState(false);
  const [revisionToDelete, setRevisionToDelete] = useState<ConfigRevision | null>(null);
  const tableLabels = useTableLabels(t("configs.filter"));

  const listQuery = useQuery({
    queryKey: ["config-revisions", projectId, environmentId],
    queryFn: async () => await apiClients.configAdmin.listConfigRevisions({ projectId, environmentId }),
  });
  const revisions: readonly ConfigRevision[] = listQuery.data?.configRevisions ?? [];

  const deleteMutation = useMutation({
    mutationFn: async (name: string) =>
      await apiClients.configAdmin.deleteConfigRevision({ projectId, environmentId, configRevisionName: name }),
    onSuccess: () => {
      setRevisionToDelete(null);
      toast({ title: t("configs.deleted") });
      void queryClient.invalidateQueries({ queryKey: ["config-revisions"] });
    },
    // A revision a Release or Function version still pins is refused by the
    // server; its message names the referencing resource, so it is shown as is.
    onError: (error) => {
      setRevisionToDelete(null);
      toast({ title: getErrorMessage(error, t("configs.deleteFailed")), variant: "destructive" });
    },
  });

  const columns: readonly DataTableColumn<ConfigRevision>[] = [
    {
      id: "name",
      header: t("configs.columns.name"),
      sortValue: (row) => row.name,
      cell: (row) => <span className="font-mono text-xs">{row.name}</span>,
    },
    {
      id: "values",
      header: t("configs.columns.values"),
      cell: (row) => <Lines lines={Object.entries(row.data).map(([key, value]) => `${key}=${value}`)} />,
    },
    {
      id: "secretRefs",
      header: t("configs.columns.secretRefs"),
      cell: (row) => <Lines lines={row.secretRefs.map((ref) => `${ref.name} → ${ref.secret}:${ref.version}`)} />,
    },
    {
      id: "databaseRefs",
      header: t("configs.columns.databaseRefs"),
      cell: (row) => <Lines lines={row.databaseRefs.map((ref) => `${ref.name} → ${ref.databaseId}:${ref.key}`)} />,
    },
    {
      id: "kvRefs",
      header: t("configs.columns.kvRefs"),
      cell: (row) => <Lines lines={row.kvRefs.map((ref) => `${ref.name} → ${ref.kvStoreId}:${ref.key}`)} />,
    },
    {
      id: "created",
      header: t("common.created"),
      sortValue: (row) => Number(row.createTime?.seconds ?? 0),
      cell: (row) => <TimestampCell timestamp={row.createTime} />,
    },
    {
      id: "actions",
      header: t("common.actions"),
      cell: (row) => (
        <RowActions label={t("common.actionsFor", { name: row.name })}>
          <DropdownMenuItem destructive disabled={deleteMutation.isPending} onSelect={() => setRevisionToDelete(row)}>
            {t("configs.delete")}
          </DropdownMenuItem>
        </RowActions>
      ),
    },
  ];

  return (
    <div className="p-8">
      <PageHeader
        title={t("configs.title")}
        description={t("configs.description")}
        actions={<Button onClick={() => setCreateOpen(true)}>{t("configs.create")}</Button>}
      />

      <Dialog open={createOpen} onOpenChange={setCreateOpen}>
        <DialogContent aria-describedby={undefined} className="max-h-[90vh] max-w-xl overflow-y-auto">
          <DialogHeader>
            <DialogTitle>{t("configs.create")}</DialogTitle>
          </DialogHeader>
          <div className="mt-4">
            <ConfigForm
              apiClients={apiClients}
              projectId={projectId}
              environmentId={environmentId}
              onCreated={(revision) => {
                setCreateOpen(false);
                toast({ title: t("configs.created", { name: revision.name }) });
              }}
            />
          </div>
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={revisionToDelete !== null}
        onOpenChange={(open) => {
          if (!open) setRevisionToDelete(null);
        }}
        title={t("configs.deleteTitle")}
        description={t("configs.deleteDescription", { name: revisionToDelete?.name })}
        confirmLabel={t("configs.deleteConfirm")}
        cancelLabel={t("common.cancel")}
        confirmText={revisionToDelete?.name ?? ""}
        typeToConfirmLabel={t("configs.typeToConfirm", { name: revisionToDelete?.name })}
        pending={deleteMutation.isPending}
        onConfirm={() => revisionToDelete && deleteMutation.mutate(revisionToDelete.name)}
      />

      {listQuery.isError ? (
        <LoadError title={t("configs.loadFailed")} error={listQuery.error} onRetry={() => listQuery.refetch()} />
      ) : (
        <DataTable
          columns={columns}
          data={revisions}
          getRowId={(row) => row.name}
          labels={tableLabels}
          filterText={(row) => row.name}
          query={query}
          onQueryChange={setQuery}
          loading={listQuery.isPending}
          emptyState={
            <EmptyState
              title={t("configs.empty")}
              description={t("configs.emptyDescription")}
              action={<Button onClick={() => setCreateOpen(true)}>{t("configs.create")}</Button>}
            />
          }
        />
      )}
    </div>
  );
}
