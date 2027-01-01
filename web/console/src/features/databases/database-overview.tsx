import { useTranslation } from "@minerva/i18n";
import { Card, CardContent } from "@minerva/ui";
import React from "react";
import { ManagedBy } from "../../lib/managed-by";
import { useDatabaseContext } from "./database-context";
import { DatabaseStatusBadge, problemClassName, statusProblem } from "./database-status";
import { endpointLabel, planLabel } from "./model";

function Fact({ label, children }: { label: string; children: React.ReactNode }): React.ReactElement {
  return (
    <div>
      <dt className="text-sm text-muted-foreground">{label}</dt>
      <dd className="mt-0.5 text-sm font-medium">{children}</dd>
    </div>
  );
}

export function DatabaseOverview(): React.ReactElement {
  const { t } = useTranslation();
  const { db } = useDatabaseContext();
  const endpoint = endpointLabel(db);
  const problem = statusProblem(db);
  const onOff = (value: boolean): string => (value ? t("databases.overview.on") : t("databases.overview.off"));

  return (
    <Card>
      <CardContent className="pt-6">
        <dl className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
          <Fact label={t("databases.overview.endpoint")}>
            {endpoint || <span className="text-muted-foreground">{t("databases.overview.noEndpoint")}</span>}
          </Fact>
          <Fact label={t("databases.overview.plan")}>{planLabel(db.plan)}</Fact>
          <Fact label={t("databases.overview.storage")}>{t("databases.storageValue", { gb: db.storageGb })}</Fact>
          <Fact label={t("databases.overview.version")}>{db.version}</Fact>
          <Fact label={t("databases.overview.highAvailability")}>{onOff(db.highAvailability)}</Fact>
          <Fact label={t("databases.overview.deletionProtection")}>{onOff(db.deletionProtection)}</Fact>
          <Fact label={t("databases.overview.extensions")}>
            {db.extensions.join(", ") || (
              <span className="text-muted-foreground">{t("databases.overview.noExtensions")}</span>
            )}
          </Fact>
          <Fact label={t("databases.overview.status")}>
            <div className="grid gap-1">
              <DatabaseStatusBadge db={db} />
              <span className={problem === "" ? "text-muted-foreground" : problemClassName(db)}>
                {problem || t("databases.overview.noReason")}
              </span>
            </div>
          </Fact>
          <Fact label={t("common.managedBy")}>
            <ManagedBy labels={db.labels} />
          </Fact>
        </dl>
      </CardContent>
    </Card>
  );
}
