import { type ApiClients, getErrorMessage } from "@minerva/api-client";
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
  type StatusTone,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { useCurrentProject } from "../../lib/current-project-context";

const STATUS_PENDING = 1;

// Keyed by the AccessRequestStatus enum value; anything else is "unknown".
const STATUS_KEYS: Record<number, { key: string; tone: StatusTone }> = {
  1: { key: "pending", tone: "info" },
  2: { key: "approved", tone: "success" },
  3: { key: "rejected", tone: "destructive" },
  4: { key: "withdrawn", tone: "neutral" },
};

interface AccessRequestRow {
  accessRequestId: string;
  requester?: { principalId: string };
  requestedRoleId: string;
  reason: string;
  status: number;
  decideTime?: { seconds: bigint | number };
}

const accessRequestsQueryKey = (projectId: string) => ["access-requests", projectId] as const;

export function AccessRequestList({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const { projectId } = useCurrentProject();
  const [query, setQuery] = useQueryParam("q");
  const [toReject, setToReject] = useState<AccessRequestRow | null>(null);
  const tableLabels = useTableLabels(t("accessRequests.filter"));

  const requestsQuery = useQuery({
    queryKey: accessRequestsQueryKey(projectId),
    queryFn: async () => await apiClients.iamAdmin.listAccessRequests({ projectId }),
    enabled: projectId !== "",
  });
  const requests: readonly AccessRequestRow[] = requestsQuery.data?.accessRequests ?? [];

  // UI-side error handling only surfaces the server's decision; CheckPermission
  // on the server is the sole authorization check (web-console-design.md 9章).
  const decide = (decision: "approve" | "reject") => ({
    mutationFn: async (accessRequestId: string) =>
      decision === "approve"
        ? await apiClients.iamAdmin.approveAccessRequest({ accessRequestId })
        : await apiClients.iamAdmin.rejectAccessRequest({ accessRequestId }),
    onSuccess: () => {
      toast({ title: t(decision === "approve" ? "accessRequests.approved" : "accessRequests.rejected") });
      void queryClient.invalidateQueries({ queryKey: accessRequestsQueryKey(projectId) });
    },
    onError: (error: unknown) =>
      toast({ title: getErrorMessage(error, t("accessRequests.decideFailed")), variant: "destructive" }),
    onSettled: () => setToReject(null),
  });
  const approveMutation = useMutation(decide("approve"));
  const rejectMutation = useMutation(decide("reject"));
  const deciding = approveMutation.isPending || rejectMutation.isPending;

  const statusLabel = (status: number): string => t(`accessRequests.status.${STATUS_KEYS[status]?.key ?? "unknown"}`);

  const columns: readonly DataTableColumn<AccessRequestRow>[] = [
    {
      id: "requester",
      header: t("accessRequests.requester"),
      sortValue: (row) => row.requester?.principalId ?? "",
      cell: (row) => row.requester?.principalId || t("accessRequests.unknownRequester"),
    },
    {
      id: "role",
      header: t("common.role"),
      cell: (row) => <span className="font-mono text-xs">{row.requestedRoleId}</span>,
    },
    { id: "reason", header: t("accessRequests.reason"), cell: (row) => row.reason },
    {
      id: "status",
      header: t("accessRequests.statusHeader"),
      sortValue: (row) => statusLabel(row.status),
      cell: (row) => (
        <StatusBadge tone={STATUS_KEYS[row.status]?.tone ?? "neutral"}>{statusLabel(row.status)}</StatusBadge>
      ),
    },
    {
      id: "actions",
      header: t("common.actions"),
      cell: (row) =>
        row.status === STATUS_PENDING ? (
          <div className="flex gap-2">
            <Button size="sm" disabled={deciding} onClick={() => approveMutation.mutate(row.accessRequestId)}>
              {t("accessRequests.approve")}
            </Button>
            <Button variant="destructive" size="sm" disabled={deciding} onClick={() => setToReject(row)}>
              {t("accessRequests.reject")}
            </Button>
          </div>
        ) : row.decideTime ? (
          <span className="text-sm text-muted-foreground">
            {t("accessRequests.decidedOn", {
              date: new Date(Number(row.decideTime.seconds) * 1000).toLocaleDateString(),
            })}
          </span>
        ) : null,
    },
  ];

  return (
    <div className="p-8">
      <PageHeader title={t("accessRequests.title")} description={t("accessRequests.description")} />

      <ConfirmDialog
        open={toReject !== null}
        onOpenChange={(open) => {
          if (!open) setToReject(null);
        }}
        title={t("accessRequests.rejectTitle")}
        description={t("accessRequests.rejectDescription", { requester: toReject?.requester?.principalId })}
        confirmLabel={t("accessRequests.rejectConfirm")}
        cancelLabel={t("common.cancel")}
        pending={rejectMutation.isPending}
        onConfirm={() => toReject && rejectMutation.mutate(toReject.accessRequestId)}
      />

      {requestsQuery.isError ? (
        <LoadError
          title={t("accessRequests.loadFailed")}
          error={requestsQuery.error}
          onRetry={() => requestsQuery.refetch()}
        />
      ) : (
        <DataTable
          columns={columns}
          data={requests}
          getRowId={(row) => row.accessRequestId}
          labels={tableLabels}
          filterText={(row) => `${row.requester?.principalId ?? ""} ${row.requestedRoleId} ${row.reason}`}
          query={query}
          onQueryChange={setQuery}
          loading={requestsQuery.isPending}
          emptyState={
            <EmptyState title={t("accessRequests.empty")} description={t("accessRequests.emptyDescription")} />
          }
        />
      )}
    </div>
  );
}
