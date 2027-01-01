import { useTranslation } from "@minerva/i18n";
import { LoadError } from "@minerva/shell";
import { Card, CardContent, Skeleton } from "@minerva/ui";
import { useQuery } from "@tanstack/react-query";
import React from "react";
import { useCurrentProject } from "../../lib/current-project-context";
import { useDatabaseContext } from "./database-context";
import { formatBytes, formatTimestamp } from "./model";

function Fact({ label, children }: { label: string; children: React.ReactNode }): React.ReactElement {
  return (
    <div>
      <dt className="text-sm text-muted-foreground">{label}</dt>
      <dd className="mt-0.5 text-sm font-medium">{children}</dd>
    </div>
  );
}

// Storage used counts the databases only, not the WAL, so it can read lower than the volume's
// fill level. A missing value means nothing was measured (stopped, or not scraped yet), not zero.
export function DatabaseUsage(): React.ReactElement {
  const { t } = useTranslation();
  const { projectId, environmentId } = useCurrentProject();
  const { db, apiClients } = useDatabaseContext();
  const usageQuery = useQuery({
    queryKey: ["database-usage", projectId, environmentId, db.databaseId],
    queryFn: async () =>
      await apiClients.databaseAdmin.getUsage({ projectId, environmentId, databaseId: db.databaseId }),
  });

  if (usageQuery.isError)
    return (
      <LoadError
        title={t("databases.usage.loadFailed")}
        error={usageQuery.error}
        onRetry={() => usageQuery.refetch()}
      />
    );
  const usage = usageQuery.data;
  if (usage === undefined) return <Skeleton className="h-24 w-full max-w-3xl" />;

  const noMeasurement = <span className="text-muted-foreground">{t("databases.usage.noMeasurement")}</span>;
  const storage =
    usage.storageUsedBytes === undefined
      ? t("databases.usage.storageProvisioned", { gb: usage.storageProvisionedGb })
      : t("databases.usage.storageUsed", { used: formatBytes(usage.storageUsedBytes), gb: usage.storageProvisionedGb });

  return (
    <Card className="max-w-3xl">
      <CardContent className="pt-6">
        <dl className="grid gap-4 sm:grid-cols-2">
          <Fact label={t("databases.usage.storage")}>
            {storage}
            {usage.storageUsedBytes === undefined ? <div>{noMeasurement}</div> : null}
          </Fact>
          <Fact label={t("databases.usage.connections")}>
            {usage.connections === undefined ? noMeasurement : usage.connections}
          </Fact>
          <Fact label={t("databases.usage.lastBackup")}>
            {usage.lastSuccessfulBackupTime === undefined
              ? t("databases.usage.noBackup")
              : formatTimestamp(usage.lastSuccessfulBackupTime)}
          </Fact>
          {usage.sampleTime !== undefined ? (
            <Fact label={t("databases.usage.measuredAt")}>{formatTimestamp(usage.sampleTime)}</Fact>
          ) : null}
        </dl>
      </CardContent>
    </Card>
  );
}
