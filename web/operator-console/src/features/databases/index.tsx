import { DatabasePlan, type DatabaseSummary, getErrorMessage, ResourcePhase } from "@minerva/api-client";
import { useAuth } from "@minerva/auth";
import { useTranslation } from "@minerva/i18n";
import { LoadError, useTableLabels } from "@minerva/shell";
import {
  Button,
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
  StatusBadge,
  type StatusTone,
  useToast,
} from "@minerva/ui";
import { useInfiniteQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { useSearchParams } from "react-router-dom";
import { buildOperatorApiClients } from "../../lib/operator-api-clients";

const PLAN_LABEL_KEYS: Partial<Record<DatabasePlan, string>> = {
  [DatabasePlan.NANO]: "operatorDatabases.plan.nano",
  [DatabasePlan.SMALL]: "operatorDatabases.plan.small",
  [DatabasePlan.MEDIUM]: "operatorDatabases.plan.medium",
};

// The summary carries only the coarse phase (ADR-0136); the reason lives on the tenant's Database.
const PHASE_LABEL_KEYS: Partial<Record<ResourcePhase, string>> = {
  [ResourcePhase.IN_PROGRESS]: "operatorDatabases.phase.inProgress",
  [ResourcePhase.AVAILABLE]: "operatorDatabases.phase.ready",
  [ResourcePhase.STOPPED]: "operatorDatabases.phase.stopped",
  [ResourcePhase.FAILED]: "operatorDatabases.phase.failed",
  [ResourcePhase.DELETING]: "operatorDatabases.phase.deleting",
};

const PHASE_TONES: Partial<Record<ResourcePhase, StatusTone>> = {
  [ResourcePhase.IN_PROGRESS]: "info",
  [ResourcePhase.AVAILABLE]: "success",
  [ResourcePhase.FAILED]: "destructive",
};

const DATABASES_KEY = ["database-platform-databases"];

const databaseKey = (db: DatabaseSummary): string =>
  `${db.clusterId}/${db.projectId}/${db.environmentId}/${db.databaseId}`;

// A force stop only makes sense for a Database that is running: one that is stopped or going away
// has nothing left to stop.
function canForceStop(db: DatabaseSummary): boolean {
  return !db.suspended && db.phase !== ResourcePhase.STOPPED && db.phase !== ResourcePhase.DELETING;
}

/**
 * Operator view of every Database across Projects and workload clusters, with force stop for abuse
 * or capacity response (database-service-design.md). The owner can start it again. Authorization
 * is the server's decision; this page only surfaces it. The Project filter is applied on Search and
 * lives in the URL (`?projectId=`).
 */
export default function DatabasesFeature(): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const auth = useAuth();
  const api = buildOperatorApiClients(auth).databasePlatform;
  const queryClient = useQueryClient();
  const tableLabels = useTableLabels(t("operatorDatabases.filter"));
  const [params, setParams] = useSearchParams();
  const projectId = params.get("projectId") ?? "";

  const [projectDraft, setProjectDraft] = useState(projectId);
  const [stopping, setStopping] = useState<DatabaseSummary | null>(null);
  const [stopReason, setStopReason] = useState("");
  const [stopError, setStopError] = useState("");

  const databasesQuery = useInfiniteQuery({
    queryKey: [...DATABASES_KEY, projectId],
    initialPageParam: "",
    queryFn: ({ pageParam }) => api.listDatabasesAcrossProjects({ projectId, pageToken: pageParam }),
    getNextPageParam: (last) => last.nextPageToken || undefined,
    refetchOnWindowFocus: false,
  });
  const databases = databasesQuery.data?.pages.flatMap((page) => page.databases) ?? [];

  const stopMutation = useMutation({
    mutationFn: async ({ db, reason }: { db: DatabaseSummary; reason: string }) => {
      await api.forceStopDatabase({
        projectId: db.projectId,
        environmentId: db.environmentId,
        databaseId: db.databaseId,
        reason,
      });
      return db;
    },
    onSuccess: async (db) => {
      setStopping(null);
      toast({ title: t("operatorDatabases.stopped", { name: db.displayName }) });
      await queryClient.invalidateQueries({ queryKey: DATABASES_KEY });
    },
    onError: (error: unknown) => setStopError(getErrorMessage(error, t("operatorDatabases.stopFailed"))),
  });

  const search = (): void => {
    const trimmed = projectDraft.trim();
    setParams(trimmed ? { projectId: trimmed } : {}, { replace: true });
  };

  const openStop = (db: DatabaseSummary): void => {
    setStopReason("");
    setStopError("");
    setStopping(db);
  };

  const columns: readonly DataTableColumn<DatabaseSummary>[] = [
    {
      id: "cluster",
      header: t("operatorDatabases.cluster"),
      sortValue: (db) => db.clusterId,
      cell: (db) => <span className="font-mono text-sm">{db.clusterId}</span>,
    },
    {
      id: "projectId",
      header: t("operatorDatabases.projectId"),
      cell: (db) => <span className="font-mono text-sm">{db.projectId}</span>,
    },
    {
      id: "environmentId",
      header: t("operatorDatabases.environmentId"),
      cell: (db) => <span className="font-mono text-sm">{db.environmentId}</span>,
    },
    {
      id: "name",
      header: t("operatorDatabases.name"),
      sortValue: (db) => db.displayName,
      cell: (db) => (
        <span className="flex items-center gap-2">
          {db.displayName}
          {db.highAvailability ? (
            <StatusBadge tone="info">{t("operatorDatabases.highAvailability")}</StatusBadge>
          ) : null}
        </span>
      ),
    },
    { id: "version", header: t("operatorDatabases.version"), cell: (db) => db.version },
    {
      id: "plan",
      header: t("operatorDatabases.planColumn"),
      cell: (db) => (PLAN_LABEL_KEYS[db.plan] ? t(PLAN_LABEL_KEYS[db.plan] as string) : ""),
    },
    {
      id: "storage",
      header: t("operatorDatabases.storage"),
      sortValue: (db) => db.storageGb,
      cell: (db) => t("operatorDatabases.storageGb", { count: db.storageGb }),
    },
    {
      id: "phase",
      header: t("operatorDatabases.phaseColumn"),
      cell: (db) => (
        <StatusBadge tone={PHASE_TONES[db.phase] ?? "neutral"}>
          {t(PHASE_LABEL_KEYS[db.phase] ?? "operatorDatabases.phase.pending")}
        </StatusBadge>
      ),
    },
    {
      id: "actions",
      header: t("common.actions"),
      cell: (db) =>
        canForceStop(db) ? (
          <Button
            variant="destructive"
            size="sm"
            aria-label={t("operatorDatabases.forceStopLabel", { name: db.displayName })}
            onClick={() => openStop(db)}
          >
            {t("operatorDatabases.forceStop")}
          </Button>
        ) : null,
    },
  ];

  return (
    <div className="p-8 space-y-6">
      <PageHeader
        title={t("operatorDatabases.title")}
        description={t("operatorDatabases.description")}
        className="pb-0"
      />

      <form
        className="flex flex-wrap items-end gap-3"
        onSubmit={(e) => {
          e.preventDefault();
          search();
        }}
      >
        <div className="w-64">
          <FormField label={t("operatorDatabases.projectId")}>
            {(controlProps) => (
              <Input {...controlProps} value={projectDraft} onChange={(e) => setProjectDraft(e.target.value)} />
            )}
          </FormField>
        </div>
        <Button type="submit">{t("operatorDatabases.search")}</Button>
      </form>

      {databasesQuery.isError ? (
        <LoadError
          title={t("operatorDatabases.loadFailed")}
          error={databasesQuery.error}
          onRetry={() => databasesQuery.refetch()}
        />
      ) : (
        <>
          <DataTable
            columns={columns}
            data={databases}
            getRowId={databaseKey}
            labels={tableLabels}
            loading={databasesQuery.isPending}
            emptyState={
              <EmptyState title={t("operatorDatabases.empty")} description={t("operatorDatabases.emptyDescription")} />
            }
          />
          {databasesQuery.hasNextPage ? (
            <Button
              variant="outline"
              disabled={databasesQuery.isFetchingNextPage}
              onClick={() => void databasesQuery.fetchNextPage()}
            >
              {t("operatorDatabases.loadMore")}
            </Button>
          ) : null}
        </>
      )}

      <Dialog open={stopping !== null} onOpenChange={(open) => !open && setStopping(null)}>
        <DialogContent aria-describedby="force-stop-description">
          <form
            className="grid gap-4"
            onSubmit={(e) => {
              e.preventDefault();
              if (stopping) stopMutation.mutate({ db: stopping, reason: stopReason.trim() });
            }}
          >
            <DialogHeader>
              <DialogTitle>{t("operatorDatabases.stopTitle", { name: stopping?.displayName ?? "" })}</DialogTitle>
            </DialogHeader>
            <p id="force-stop-description" className="text-sm text-muted-foreground">
              {t("operatorDatabases.stopDescription", { name: stopping?.displayName ?? "" })}
            </p>
            <FormField label={t("operatorDatabases.reason")}>
              {(controlProps) => (
                <Input {...controlProps} value={stopReason} onChange={(e) => setStopReason(e.target.value)} />
              )}
            </FormField>
            {stopError ? (
              <p role="alert" className="text-sm text-destructive">
                {stopError}
              </p>
            ) : null}
            <div className="flex justify-end gap-2">
              <Button type="button" variant="outline" onClick={() => setStopping(null)}>
                {t("common.cancel")}
              </Button>
              <Button type="submit" variant="destructive" disabled={stopMutation.isPending || stopReason.trim() === ""}>
                {t("operatorDatabases.confirmStop")}
              </Button>
            </div>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  );
}
