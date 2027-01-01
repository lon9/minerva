import { useAuth } from "@minerva/auth";
import { useTranslation } from "@minerva/i18n";
import { PageHeader } from "@minerva/ui";
import React from "react";
import { buildOperatorApiClients } from "../../lib/operator-api-clients";
import { CollectorStatusSection } from "./collector-status-section";
import { ExportSection } from "./export-section";
import { OrganizationSection } from "./organization-section";
import { TopProjectsSection } from "./top-projects-section";

/**
 * Operator view of metered usage (metering-service-design.md 6.2, 10): collector health, the
 * heaviest Projects per meter, one Organization's totals and an audited CSV export. Quantities
 * are what was allocated, not used; a missing quantity is shown as such, never as 0.
 */
export default function UsageFeature(): React.ReactElement {
  const { t } = useTranslation();
  const auth = useAuth();
  const api = buildOperatorApiClients(auth).meteringPlatform;
  return (
    <div className="p-8 space-y-8">
      <PageHeader title={t("operatorUsage.title")} description={t("operatorUsage.description")} className="pb-0" />
      <CollectorStatusSection api={api} />
      <TopProjectsSection api={api} />
      <OrganizationSection api={api} />
      <ExportSection api={api} />
    </div>
  );
}
