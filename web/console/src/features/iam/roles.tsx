import type { ApiClients } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { PageHeader } from "@minerva/ui";
import React from "react";
import { RoleManagerPanel } from "./role-manager-panel";

export function RoleList({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { t } = useTranslation();
  return (
    <div className="p-8">
      <PageHeader title={t("roles.title")} description={t("roles.description")} />
      <RoleManagerPanel apiClients={apiClients} filterInUrl />
    </div>
  );
}
