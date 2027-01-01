import { AccessRequestStatus, getErrorMessage, type OperatorApiClients } from "@minerva/api-client";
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
import { useWhoAmI } from "../../app/use-who-am-i";
import { QUEUE_QUERY_KEY } from "./query-keys";
import { SubmitAccessRequestDialog } from "./submit-dialog";

interface AccessRequestQueueProps {
  apiClients: OperatorApiClients;
}

interface AccessRequestRow {
  accessRequestId: string;
  projectId: string;
  requester?: { principalId: string };
  requestedRoleId: string;
  reason: string;
  status: AccessRequestStatus;
}

// Keyed by the AccessRequestStatus enum value; anything else is "unknown".
const STATUS_KEYS: Partial<Record<AccessRequestStatus, { key: string; tone: StatusTone }>> = {
  [AccessRequestStatus.PENDING]: { key: "pending", tone: "info" },
  [AccessRequestStatus.APPROVED]: { key: "approved", tone: "success" },
  [AccessRequestStatus.REJECTED]: { key: "rejected", tone: "destructive" },
  [AccessRequestStatus.WITHDRAWN]: { key: "withdrawn", tone: "neutral" },
};

/**
 * Operator-wide access-request queue (ADR-0023 Decision 2): lists every
 * Operator's requests via IamPlatformAdminService.ListAccessRequests
 * (project_id-less - distinct from IamAdminService's project-scoped RPC of
 * the same name used by Tenant Console's approval screen). Withdraw is only
 * offered for the caller's own still-pending requests, mirroring the
 * server's own CAS guard (ProjectAccessRequestRepository.Withdraw).
 */
export function AccessRequestQueue({ apiClients }: AccessRequestQueueProps): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const whoAmI = useWhoAmI(apiClients);
  const [query, setQuery] = useQueryParam("q");
  const [requestOpen, setRequestOpen] = useState(false);
  const [toWithdraw, setToWithdraw] = useState<AccessRequestRow | null>(null);
  const tableLabels = useTableLabels(t("operatorAccessRequests.filter"));

  const requestsQuery = useQuery({
    queryKey: QUEUE_QUERY_KEY,
    queryFn: () => apiClients.iamPlatformAdmin.listAccessRequests({}),
  });
  const requests: readonly AccessRequestRow[] = requestsQuery.data?.accessRequests ?? [];

  const withdrawMutation = useMutation({
    mutationFn: async (accessRequestId: string) =>
      await apiClients.iamPlatformAdmin.withdrawAccessRequest({ accessRequestId }),
    onSuccess: () => {
      toast({ title: t("operatorAccessRequests.withdrawn") });
      void queryClient.invalidateQueries({ queryKey: QUEUE_QUERY_KEY });
    },
    onError: (error) =>
      toast({ title: getErrorMessage(error, t("operatorAccessRequests.withdrawFailed")), variant: "destructive" }),
    onSettled: () => setToWithdraw(null),
  });

  const statusLabel = (status: AccessRequestStatus): string =>
    t(`accessRequests.status.${STATUS_KEYS[status]?.key ?? "unknown"}`);

  const columns: readonly DataTableColumn<AccessRequestRow>[] = [
    {
      id: "project",
      header: t("operatorAccessRequests.project"),
      sortValue: (row) => row.projectId,
      cell: (row) => row.projectId,
    },
    {
      id: "requester",
      header: t("accessRequests.requester"),
      sortValue: (row) => row.requester?.principalId ?? "",
      cell: (row) => row.requester?.principalId || t("accessRequests.unknownRequester"),
    },
    {
      id: "role",
      header: t("operatorAccessRequests.requestedRole"),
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
        row.status === AccessRequestStatus.PENDING && row.requester?.principalId === whoAmI.data?.userId ? (
          <Button size="sm" variant="outline" disabled={withdrawMutation.isPending} onClick={() => setToWithdraw(row)}>
            {t("operatorAccessRequests.withdraw")}
          </Button>
        ) : null,
    },
  ];

  return (
    <div className="p-8">
      <PageHeader
        title={t("operatorAccessRequests.title")}
        description={t("operatorAccessRequests.description")}
        actions={<Button onClick={() => setRequestOpen(true)}>{t("operatorAccessRequests.request")}</Button>}
      />

      <SubmitAccessRequestDialog apiClients={apiClients} open={requestOpen} onOpenChange={setRequestOpen} />

      <ConfirmDialog
        open={toWithdraw !== null}
        onOpenChange={(open) => {
          if (!open) setToWithdraw(null);
        }}
        title={t("operatorAccessRequests.withdrawTitle")}
        description={t("operatorAccessRequests.withdrawDescription", { project: toWithdraw?.projectId })}
        confirmLabel={t("operatorAccessRequests.withdrawConfirm")}
        cancelLabel={t("common.cancel")}
        pending={withdrawMutation.isPending}
        onConfirm={() => toWithdraw && withdrawMutation.mutate(toWithdraw.accessRequestId)}
      />

      {requestsQuery.isError ? (
        <LoadError
          title={t("operatorAccessRequests.loadFailed")}
          error={requestsQuery.error}
          onRetry={() => requestsQuery.refetch()}
        />
      ) : (
        <DataTable
          columns={columns}
          data={requests}
          getRowId={(row) => row.accessRequestId}
          labels={tableLabels}
          filterText={(row) =>
            `${row.projectId} ${row.requester?.principalId ?? ""} ${row.requestedRoleId} ${row.reason}`
          }
          query={query}
          onQueryChange={setQuery}
          loading={requestsQuery.isPending}
          emptyState={
            <EmptyState
              title={t("operatorAccessRequests.empty")}
              description={t("operatorAccessRequests.emptyDescription")}
            />
          }
        />
      )}
    </div>
  );
}
