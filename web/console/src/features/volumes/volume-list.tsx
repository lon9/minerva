import { type ApiClients, getErrorMessage, ResourcePhase, type Volume, VolumeAccessMode } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { CursorPager, LoadError, TimestampCell, useCursorPages, useQueryParam, useTableLabels } from "@minerva/shell";
import {
  Button,
  ConfirmDialog,
  DataTable,
  type DataTableColumn,
  Dialog,
  DialogContent,
  DropdownMenuItem,
  EmptyState,
  PageHeader,
  RowActions,
  StatusBadge,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { useCurrentProject } from "../../lib/current-project-context";
import { useLiveRefetch } from "../../lib/live-refetch";
import { isInFlight, phaseTone, statusDetail } from "../../lib/resource-status";
import { VolumeForm } from "./volume-form";

const WAITING_FOR_FIRST_USE = "WaitingForFirstConsumer";

// PENDING is IN_PROGRESS on the wire; until a Pod first mounts the Volume that is normal (Phase 0), so it is
// shown as waiting, not as work in progress.
function phaseLabelKey(volume: Volume): string {
  if (volume.status?.reason === WAITING_FOR_FIRST_USE) return "volumes.phase.waiting";
  switch (volume.status?.phase) {
    case ResourcePhase.AVAILABLE:
      return "volumes.phase.available";
    case ResourcePhase.IN_PROGRESS:
      return "volumes.phase.inProgress";
    case ResourcePhase.FAILED:
      return "volumes.phase.failed";
    case ResourcePhase.DELETING:
      return "volumes.phase.deleting";
    default:
      return "volumes.phase.unknown";
  }
}

const isVolumePending = (volume: Volume): boolean =>
  isInFlight(volume.status) && volume.status?.reason !== WAITING_FOR_FIRST_USE;

// Why a Volume cannot be deleted, or "" when it can.
function deleteBlockedKey(volume: Volume): string {
  if (volume.deletionProtection) return "volumes.deleteBlockedProtected";
  return volume.usedBy.length > 0 ? "volumes.deleteBlockedInUse" : "";
}

export function VolumeList({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const { projectId, environmentId } = useCurrentProject();
  const [query, setQuery] = useQueryParam("q");
  const tableLabels = useTableLabels(t("volumes.filter"));
  const [createOpen, setCreateOpen] = useState(false);
  const [toEdit, setToEdit] = useState<Volume | null>(null);
  const [toDelete, setToDelete] = useState<Volume | null>(null);

  const pages = useCursorPages(`${projectId}/${environmentId}`);
  const listQuery = useQuery({
    queryKey: ["volumes", projectId, environmentId, pages.token],
    queryFn: async () =>
      await apiClients.volumeAdmin.listVolumes({
        projectId,
        environmentId,
        ...(pages.token ? { pageToken: pages.token } : {}),
      }),
  });
  useLiveRefetch(listQuery, { isPending: (data) => data.volumes.some(isVolumePending), notificationKeys: [] });
  const volumes: readonly Volume[] = listQuery.data?.volumes ?? [];
  const refresh = (): void => void queryClient.invalidateQueries({ queryKey: ["volumes"] });

  const deleteMutation = useMutation({
    mutationFn: async (volumeId: string) =>
      await apiClients.volumeAdmin.deleteVolume({ projectId, environmentId, volumeId }),
    onSuccess: () => {
      setToDelete(null);
      toast({ title: t("volumes.deleted") });
      refresh();
    },
    onError: (error) => {
      setToDelete(null);
      toast({ title: getErrorMessage(error, t("volumes.deleteFailed")), variant: "destructive" });
    },
  });

  const columns: readonly DataTableColumn<Volume>[] = [
    {
      id: "name",
      header: t("common.name"),
      sortValue: (row) => row.displayName || row.name,
      cell: (row) => (
        <div>
          <div>{row.displayName || row.name}</div>
          <div className="font-mono text-xs text-muted-foreground">{row.name}</div>
        </div>
      ),
    },
    {
      id: "status",
      header: t("volumes.columns.status"),
      cell: (row) => (
        <StatusBadge tone={phaseTone(row.status)} title={statusDetail(row.status) || undefined}>
          {t(phaseLabelKey(row))}
        </StatusBadge>
      ),
    },
    {
      id: "accessMode",
      header: t("volumes.columns.accessMode"),
      cell: (row) =>
        row.accessMode === VolumeAccessMode.READ_WRITE_MANY ? t("volumes.accessMode.rwx") : t("volumes.accessMode.rwo"),
    },
    {
      id: "size",
      header: t("volumes.columns.size"),
      sortValue: (row) => row.sizeGb,
      cell: (row) => t("volumes.sizeGib", { count: row.sizeGb }),
    },
    {
      id: "protection",
      header: t("volumes.columns.protection"),
      cell: (row) => (row.deletionProtection ? t("volumes.protected") : t("volumes.unprotected")),
    },
    {
      id: "usedBy",
      header: t("volumes.columns.usedBy"),
      cell: (row) =>
        row.usedBy.length === 0 ? (
          <span className="text-muted-foreground">{t("volumes.unused")}</span>
        ) : (
          <div className="font-mono text-xs">
            {row.usedBy.map((id) => (
              <div key={id}>{id}</div>
            ))}
          </div>
        ),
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
          <DropdownMenuItem onSelect={() => setToEdit(row)}>{t("common.edit")}</DropdownMenuItem>
          <DropdownMenuItem
            destructive
            disabled={deleteMutation.isPending || row.deletionProtection || row.usedBy.length > 0}
            onSelect={() => setToDelete(row)}
            className="flex-col items-start"
          >
            {t("volumes.delete")}
            {deleteBlockedKey(row) && <span className="text-xs">{t(deleteBlockedKey(row))}</span>}
          </DropdownMenuItem>
        </RowActions>
      ),
    },
  ];

  const closeAndRefresh = (message: string): void => {
    setCreateOpen(false);
    setToEdit(null);
    toast({ title: message });
    refresh();
  };

  return (
    <div className="p-8">
      <PageHeader
        title={t("volumes.title")}
        description={t("volumes.description")}
        actions={<Button onClick={() => setCreateOpen(true)}>{t("volumes.create")}</Button>}
      />
      <p className="mb-4 rounded border border-warning/40 bg-warning-muted p-3 text-sm text-warning" role="note">
        {t("volumes.limits")}
      </p>

      <Dialog
        open={createOpen || toEdit !== null}
        onOpenChange={(open) => {
          if (!open) {
            setCreateOpen(false);
            setToEdit(null);
          }
        }}
      >
        <DialogContent aria-describedby={undefined} className="max-h-[90vh] overflow-y-auto">
          {/* Mounted only while open, so every opening starts from the Volume's current values. */}
          <VolumeForm
            apiClients={apiClients}
            projectId={projectId}
            environmentId={environmentId}
            {...(toEdit ? { volume: toEdit } : {})}
            onCancel={() => {
              setCreateOpen(false);
              setToEdit(null);
            }}
            onDone={(volume) => closeAndRefresh(t(toEdit ? "volumes.saved" : "volumes.created", { name: volume.name }))}
          />
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={toDelete !== null}
        onOpenChange={(open) => {
          if (!open) setToDelete(null);
        }}
        title={t("volumes.deleteTitle")}
        description={t("volumes.deleteDescription", { name: toDelete?.name })}
        confirmLabel={t("volumes.deleteConfirm")}
        cancelLabel={t("common.cancel")}
        confirmText={toDelete?.name ?? ""}
        typeToConfirmLabel={t("volumes.typeToConfirm", { name: toDelete?.name })}
        pending={deleteMutation.isPending}
        onConfirm={() => toDelete && deleteMutation.mutate(toDelete.volumeId)}
      />

      {listQuery.isError ? (
        <LoadError title={t("volumes.loadFailed")} error={listQuery.error} onRetry={() => listQuery.refetch()} />
      ) : (
        <>
          <DataTable
            columns={columns}
            data={volumes}
            getRowId={(row) => row.volumeId}
            labels={tableLabels}
            filterText={(row) => `${row.displayName} ${row.name}`}
            query={query}
            onQueryChange={setQuery}
            loading={listQuery.isPending}
            emptyState={
              <EmptyState
                title={t("volumes.empty")}
                description={t("volumes.emptyDescription")}
                action={<Button onClick={() => setCreateOpen(true)}>{t("volumes.create")}</Button>}
              />
            }
          />
          <CursorPager pages={pages} nextToken={listQuery.data?.nextPageToken ?? ""} />
        </>
      )}
    </div>
  );
}
