import { type ApiClients, getErrorMessage, ResourcePhase, type Workspace, WorkspaceNetwork } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, TimestampCell, useQueryParam, useTableLabels } from "@minerva/shell";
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
import { useCurrentProject } from "../../lib/current-project-context";
import { useLiveRefetch } from "../../lib/live-refetch";
import { phaseTone } from "../../lib/resource-status";
import { CreateWorkspaceDialog } from "./create-workspace-dialog";

const PHASE_KEYS: Partial<Record<ResourcePhase, string>> = {
  [ResourcePhase.IN_PROGRESS]: "provisioning",
  [ResourcePhase.AVAILABLE]: "ready",
  [ResourcePhase.FAILED]: "failed",
  [ResourcePhase.DELETING]: "deleting",
};

const phaseKey = (w: Workspace): string =>
  `workspaces.phase.${PHASE_KEYS[w.status?.phase ?? ResourcePhase.UNSPECIFIED] ?? "provisioning"}`;

const isInFlight = (w: Workspace): boolean =>
  w.status?.phase === ResourcePhase.IN_PROGRESS || w.status?.phase === ResourcePhase.DELETING;

/**
 * The workspaces of an Environment, for the people supervising what runs in them: what is there,
 * whether it can reach the internet or which Applications, when it goes, and a way to delete it now.
 * Running commands in one is left to the CLI, the SDKs and MCP.
 */
export function WorkspaceList({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const { projectId, environmentId } = useCurrentProject();
  const [query, setQuery] = useQueryParam("q");
  const [deleting, setDeleting] = useState<Workspace | null>(null);
  const [createOpen, setCreateOpen] = useState(false);
  const tableLabels = useTableLabels(t("workspaces.filter"));

  const listQuery = useQuery({
    queryKey: ["workspaces", projectId, environmentId],
    queryFn: async () => await apiClients.workspaceAdmin.listWorkspaces({ projectId, environmentId }),
  });
  useLiveRefetch(listQuery, {
    isPending: (data) => data.workspaces.some(isInFlight),
    notificationKeys: ["workspace_id"],
  });

  const deleteMutation = useMutation({
    mutationFn: async (workspace: Workspace) =>
      await apiClients.workspaceAdmin.deleteWorkspace({
        projectId,
        environmentId,
        workspaceId: workspace.workspaceId,
      }),
    onSuccess: () => {
      toast({ title: t("workspaces.deleted") });
      return queryClient.invalidateQueries({ queryKey: ["workspaces"] });
    },
    onError: (error) => toast({ title: getErrorMessage(error, t("workspaces.deleteFailed")), variant: "destructive" }),
    onSettled: () => setDeleting(null),
  });

  const columns: readonly DataTableColumn<Workspace>[] = [
    {
      id: "name",
      header: t("common.name"),
      sortValue: (row) => row.displayName,
      cell: (row) => row.displayName,
    },
    {
      id: "status",
      header: t("workspaces.columns.status"),
      cell: (row) => (
        <div className="grid gap-1">
          <StatusBadge tone={phaseTone(row.status)}>{t(phaseKey(row))}</StatusBadge>
          {row.status?.phase !== ResourcePhase.AVAILABLE && row.status?.message ? (
            <span className="text-xs text-warning">{row.status.message}</span>
          ) : null}
        </div>
      ),
    },
    {
      id: "network",
      header: t("workspaces.columns.network"),
      cell: (row) => {
        const applications = row.applicationAccess.map((a) => `${a.application}:${a.ports.join(",")}`);
        const internet = row.network === WorkspaceNetwork.INTERNET;
        return (
          <div className="flex flex-wrap items-center gap-1">
            {internet ? <StatusBadge tone="warning">{t("workspaces.network.internet")}</StatusBadge> : null}
            {applications.length > 0 ? (
              <StatusBadge tone="warning">
                {t("workspaces.network.applications", { list: applications.join(" ") })}
              </StatusBadge>
            ) : null}
            {!internet && applications.length === 0 ? t("workspaces.network.none") : null}
          </div>
        );
      },
    },
    {
      id: "image",
      header: t("workspaces.columns.image"),
      cell: (row) => (
        <span title={row.image} className="block max-w-[20rem] truncate font-mono text-xs">
          {row.image}
        </span>
      ),
    },
    {
      id: "expires",
      header: t("workspaces.columns.expires"),
      sortValue: (row) => Number(row.expireTime?.seconds ?? 0),
      cell: (row) => <TimestampCell timestamp={row.expireTime} />,
    },
    {
      id: "actions",
      header: "",
      cell: (row) => (
        <Button variant="outline" size="sm" onClick={() => setDeleting(row)}>
          {t("common.delete")}
        </Button>
      ),
    },
  ];

  return (
    <div className="p-8">
      <PageHeader
        title={t("workspaces.title")}
        description={t("workspaces.description")}
        actions={<Button onClick={() => setCreateOpen(true)}>{t("workspaces.create.action")}</Button>}
      />
      <CreateWorkspaceDialog
        apiClients={apiClients}
        projectId={projectId}
        environmentId={environmentId}
        open={createOpen}
        onClose={() => setCreateOpen(false)}
        onCreated={() => {
          toast({ title: t("workspaces.created") });
          void queryClient.invalidateQueries({ queryKey: ["workspaces"] });
        }}
      />
      <ConfirmDialog
        open={deleting !== null}
        onOpenChange={(open) => {
          if (!open) setDeleting(null);
        }}
        title={t("workspaces.deleteTitle", { name: deleting?.displayName ?? "" })}
        description={t("workspaces.deleteWarning")}
        confirmLabel={t("common.delete")}
        cancelLabel={t("common.cancel")}
        pending={deleteMutation.isPending}
        onConfirm={() => {
          if (deleting) deleteMutation.mutate(deleting);
        }}
      />
      {listQuery.isError ? (
        <LoadError title={t("workspaces.loadFailed")} error={listQuery.error} onRetry={() => listQuery.refetch()} />
      ) : (
        <DataTable
          columns={columns}
          data={listQuery.data?.workspaces ?? []}
          ariaLabel={t("workspaces.title")}
          getRowId={(row) => row.workspaceId}
          labels={tableLabels}
          filterText={(row) => row.displayName}
          query={query}
          onQueryChange={setQuery}
          loading={listQuery.isPending}
          emptyState={
            <EmptyState
              title={t("workspaces.empty")}
              description={t("workspaces.emptyDescription")}
              action={<Button onClick={() => setCreateOpen(true)}>{t("workspaces.create.action")}</Button>}
            />
          }
        />
      )}
    </div>
  );
}
