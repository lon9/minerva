import { type Backup, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, useTableLabels } from "@minerva/shell";
import {
  Button,
  DataTable,
  type DataTableColumn,
  EmptyState,
  FormField,
  Input,
  StatusBadge,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { useCurrentProject } from "../../lib/current-project-context";
import { phaseTone } from "../../lib/resource-status";
import { SettingsSection } from "../../lib/settings-section";
import { invalidateDatabases, useDatabaseContext } from "./database-context";
import { backupPhaseKey, datetimeLocalToTimestampInit, formatTimestamp } from "./model";

export function DatabaseBackups(): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const { projectId, environmentId } = useCurrentProject();
  const { db, apiClients } = useDatabaseContext();
  const [restoreName, setRestoreName] = useState("");
  const [restoreTime, setRestoreTime] = useState("");
  const [restoreError, setRestoreError] = useState("");
  const tableLabels = useTableLabels(t("databases.tabs.backups"));
  const request = { projectId, environmentId, databaseId: db.databaseId };

  const backupsQuery = useQuery({
    queryKey: ["database-backups", projectId, environmentId, db.databaseId],
    queryFn: async () => await apiClients.databaseAdmin.listBackups(request),
  });
  const pointsQuery = useQuery({
    queryKey: ["database-restore-points", projectId, environmentId, db.databaseId],
    queryFn: async () => await apiClients.databaseAdmin.listRestorePoints(request),
  });

  const triggerMutation = useMutation({
    mutationFn: async () => await apiClients.databaseAdmin.triggerBackup(request),
    onSuccess: () => {
      toast({ title: t("databases.backups.backupStarted") });
      return queryClient.invalidateQueries({ queryKey: ["database-backups"] });
    },
    onError: (error) =>
      toast({ title: getErrorMessage(error, t("databases.backups.backupFailed")), variant: "destructive" }),
  });

  // A restore is always a new Database (ADR-0118). It runs the source's PostgreSQL version and
  // gets the source's size; deletion protection takes the server default (on).
  const restoreMutation = useMutation({
    mutationFn: async () => {
      const targetTime = datetimeLocalToTimestampInit(restoreTime);
      return await apiClients.databaseAdmin.createDatabase({
        projectId,
        environmentId,
        name: restoreName,
        plan: db.plan,
        storageGb: db.storageGb,
        highAvailability: db.highAvailability,
        restoreFrom: { databaseId: db.databaseId, targetTime },
      });
    },
    onSuccess: () => {
      toast({ title: t("databases.backups.restore.started", { name: restoreName }) });
      setRestoreName("");
      setRestoreTime("");
      return invalidateDatabases(queryClient);
    },
    onError: (error) => setRestoreError(getErrorMessage(error, t("databases.backups.restore.failed"))),
  });

  const backups: readonly Backup[] = backupsQuery.data?.backups ?? [];
  const points = pointsQuery.data;

  const columns: readonly DataTableColumn<Backup>[] = [
    { id: "backup", header: t("databases.backups.columns.backup"), cell: (row) => row.backupId },
    {
      id: "status",
      header: t("databases.backups.columns.status"),
      cell: (row) =>
        backupPhaseKey(row.status) === "" ? (
          ""
        ) : (
          <StatusBadge tone={phaseTone(row.status)}>{t(backupPhaseKey(row.status))}</StatusBadge>
        ),
    },
    {
      id: "kind",
      header: t("databases.backups.columns.kind"),
      cell: (row) => (row.manual ? t("databases.backups.manual") : t("databases.backups.scheduled")),
    },
    { id: "started", header: t("databases.backups.columns.started"), cell: (row) => formatTimestamp(row.startTime) },
    { id: "error", header: t("databases.backups.columns.error"), cell: (row) => row.status?.message ?? "" },
  ];

  const handleRestore = (event: React.FormEvent): void => {
    event.preventDefault();
    setRestoreError("");
    restoreMutation.mutate();
  };

  return (
    <div className="grid max-w-4xl gap-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        {points !== undefined ? (
          <p className="text-sm">
            {points.earliestRecoveryTime === undefined
              ? t("databases.backups.noRecoveryPoint")
              : t("databases.backups.recoveryPoint", { when: formatTimestamp(points.earliestRecoveryTime) })}
            {points.lastSuccessfulBackupTime !== undefined
              ? ` · ${t("databases.backups.lastBackup", { when: formatTimestamp(points.lastSuccessfulBackupTime) })}`
              : ""}
          </p>
        ) : (
          <span />
        )}
        <Button disabled={triggerMutation.isPending || db.suspended} onClick={() => triggerMutation.mutate()}>
          {t("databases.backups.backUpNow")}
        </Button>
      </div>

      {backupsQuery.isError ? (
        <LoadError
          title={t("databases.backups.loadFailed")}
          error={backupsQuery.error}
          onRetry={() => backupsQuery.refetch()}
        />
      ) : (
        <DataTable
          columns={columns}
          data={backups}
          getRowId={(row) => row.backupId}
          labels={tableLabels}
          loading={backupsQuery.isPending}
          emptyState={<EmptyState title={t("databases.backups.empty")} />}
        />
      )}

      <SettingsSection
        title={t("databases.backups.restore.title")}
        description={t("databases.backups.restore.description")}
      >
        <form onSubmit={handleRestore} className="grid gap-4 sm:grid-cols-2">
          <FormField label={t("databases.backups.restore.name")} error={restoreError}>
            {(controlProps) => (
              <Input
                {...controlProps}
                value={restoreName}
                onChange={(e) => setRestoreName(e.target.value)}
                autoComplete="off"
              />
            )}
          </FormField>
          <FormField label={t("databases.backups.restore.time")}>
            {(controlProps) => (
              <Input
                {...controlProps}
                type="datetime-local"
                value={restoreTime}
                onChange={(e) => setRestoreTime(e.target.value)}
              />
            )}
          </FormField>
          <div className="sm:col-span-2">
            <Button type="submit" disabled={restoreMutation.isPending || restoreName === ""}>
              {t("databases.backups.restore.submit")}
            </Button>
          </div>
        </form>
      </SettingsSection>
    </div>
  );
}
