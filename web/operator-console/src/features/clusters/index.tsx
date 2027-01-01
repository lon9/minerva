import { type ClusterInfo, getErrorMessage } from "@minerva/api-client";
import { useAuth } from "@minerva/auth";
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
import { buildOperatorApiClients } from "../../lib/operator-api-clients";
import { type ClusterTargetState, isNearFull, isPlacementStopped, stateChanges, usagePercent } from "./model";
import { CLUSTERS_QUERY_KEY } from "./query-keys";

const STATE_TONES: Readonly<Record<string, StatusTone>> = { ACTIVE: "success", STANDBY: "info" };

interface PendingChange {
  clusterId: string;
  to: ClusterTargetState;
}

/**
 * Operator view of the registered workload clusters (ADR-0097, DES-24): state
 * and how much of each cluster's capacity live Projects have reserved. An
 * Operator can activate or drain a cluster here (ADR-0146); recording an
 * acceptance check and changing the lines are left to the operator CLI, and
 * clusters are registered by project-admin's configuration. A failed load shows the error,
 * never an empty list, so an outage is not read as "no clusters".
 */
export default function ClustersFeature(): React.ReactElement {
  const { t } = useTranslation();
  const auth = useAuth();
  const apiClients = buildOperatorApiClients(auth);
  const [query, setQuery] = useQueryParam("q");
  const tableLabels = useTableLabels(t("operatorClusters.filter"));
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const [pendingChange, setPendingChange] = useState<PendingChange | null>(null);

  const stateMutation = useMutation({
    mutationFn: async (change: PendingChange) =>
      await apiClients.projectPlatformAdmin.setClusterState({ clusterId: change.clusterId, state: change.to }),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: CLUSTERS_QUERY_KEY }),
    onError: (err: unknown) =>
      toast({ title: getErrorMessage(err, t("operatorClusters.changeFailed")), variant: "destructive" }),
    onSettled: () => setPendingChange(null),
  });

  const { data, error, isPending, refetch } = useQuery({
    queryKey: CLUSTERS_QUERY_KEY,
    queryFn: () => apiClients.projectPlatformAdmin.listClusters({}),
  });

  const columns: readonly DataTableColumn<ClusterInfo>[] = [
    {
      id: "id",
      header: t("operatorClusters.id"),
      sortValue: (c) => c.clusterId,
      cell: (c) => <span className="font-mono text-sm">{c.clusterId}</span>,
    },
    {
      id: "state",
      header: t("operatorClusters.state"),
      sortValue: (c) => c.state,
      cell: (c) => (
        <span className="flex flex-wrap items-center gap-2">
          <StatusBadge tone={STATE_TONES[c.state] ?? "warning"}>
            {t(`operatorClusters.states.${c.state.toLowerCase()}`, { defaultValue: c.state })}
          </StatusBadge>
          {!c.verified && <StatusBadge tone="muted">{t("operatorClusters.notVerified")}</StatusBadge>}
        </span>
      ),
    },
    {
      id: "arch",
      header: t("operatorClusters.arch"),
      sortValue: (c) => c.arch,
      cell: (c) => <span className="font-mono text-sm">{c.arch}</span>,
    },
    {
      id: "usage",
      header: t("operatorClusters.usage"),
      sortValue: (c) => usagePercent(c),
      cell: (c) => (
        <span className="tabular-nums">
          {t("operatorClusters.usageValue", {
            reserved: c.reservedUnits.toLocaleString(),
            capacity: c.capacityUnits.toLocaleString(),
            percent: usagePercent(c),
          })}
          {isNearFull(c) && (
            <StatusBadge tone="warning" className="ml-2">
              {t("operatorClusters.nearlyFull")}
            </StatusBadge>
          )}
        </span>
      ),
    },
    {
      id: "functions",
      header: t("operatorClusters.functions"),
      sortValue: (c) => c.reservedFunctions,
      cell: (c) => (
        <span className="tabular-nums">
          {t("operatorClusters.functionsValue", {
            reserved: c.reservedFunctions.toLocaleString(),
            capacity: c.functionCapacity.toLocaleString(),
          })}
        </span>
      ),
    },
    {
      id: "placementLine",
      header: t("operatorClusters.placementLine"),
      sortValue: (c) => c.placementUnits,
      cell: (c) => (
        <span className="tabular-nums">
          <span>
            {t("operatorClusters.placementLineValue", {
              units: c.placementUnits.toLocaleString(),
              functions: c.functionPlacement.toLocaleString(),
            })}
          </span>
          {isPlacementStopped(c) && (
            <StatusBadge tone="warning" className="ml-2">
              {t("operatorClusters.placementStopped")}
            </StatusBadge>
          )}
        </span>
      ),
    },
    {
      id: "apiServer",
      header: t("operatorClusters.apiServer"),
      cell: (c) => <span className="font-mono text-sm break-all">{c.apiServerUrl}</span>,
    },
    {
      id: "actions",
      header: t("operatorClusters.actions"),
      cell: (c) => (
        <span className="flex gap-2">
          {stateChanges(c).map(({ to, allowed }) => (
            <Button
              key={to}
              size="sm"
              variant="outline"
              disabled={!allowed || stateMutation.isPending}
              title={allowed ? undefined : t("operatorClusters.activateNeedsCheck")}
              onClick={() => setPendingChange({ clusterId: c.clusterId, to })}
            >
              {t(`operatorClusters.change.${to.toLowerCase()}.label`)}
            </Button>
          ))}
        </span>
      ),
    },
  ];
  const changeKey = pendingChange ? `operatorClusters.change.${pendingChange.to.toLowerCase()}` : "";

  return (
    <div className="p-8 space-y-6">
      <PageHeader
        title={t("operatorClusters.title")}
        description={t("operatorClusters.description")}
        className="pb-0"
      />
      {error ? (
        <LoadError title={t("operatorClusters.loadFailed")} error={error} onRetry={() => void refetch()} />
      ) : (
        <DataTable
          columns={columns}
          data={data?.clusters ?? []}
          getRowId={(c) => c.clusterId}
          loading={isPending}
          labels={tableLabels}
          filterText={(c) => `${c.clusterId} ${c.state} ${c.arch} ${c.apiServerUrl}`}
          query={query}
          onQueryChange={setQuery}
          emptyState={
            <EmptyState title={t("operatorClusters.empty")} description={t("operatorClusters.emptyDescription")} />
          }
        />
      )}
      <ConfirmDialog
        open={pendingChange !== null}
        onOpenChange={(open) => !open && setPendingChange(null)}
        title={pendingChange ? t(`${changeKey}.title`, { id: pendingChange.clusterId }) : ""}
        description={pendingChange ? t(`${changeKey}.description`) : ""}
        confirmLabel={pendingChange ? t(`${changeKey}.label`) : ""}
        cancelLabel={t("common.cancel")}
        destructive={pendingChange?.to === "DRAINING"}
        pending={stateMutation.isPending}
        onConfirm={() => pendingChange && stateMutation.mutate(pendingChange)}
      />
    </div>
  );
}
