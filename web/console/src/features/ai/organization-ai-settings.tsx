import { AiCredentialScope, type ApiClients } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { PageHeader } from "@minerva/ui";
import React from "react";
import { useCurrentOrganization } from "../../lib/current-organization-context";
import { AiCredentialPanel } from "./ai-credential-panel";

interface OrganizationAiSettingsProps {
  apiClients: ApiClients;
}

/**
 * The Organization's AI credential, used by every Project in it that has none
 * of its own. Only the Organization's owners may manage it; the server decides,
 * and a refusal is explained here rather than offered as a retry.
 */
export function OrganizationAiSettings({ apiClients }: OrganizationAiSettingsProps): React.ReactElement {
  const { t } = useTranslation();
  const { organizationId } = useCurrentOrganization();

  return (
    <div className="p-8">
      <PageHeader title={t("ai.title")} description={t("ai.organizationDescription")} />
      <AiCredentialPanel
        apiClients={apiClients}
        scope={AiCredentialScope.ORGANIZATION}
        scopeId={organizationId}
        deleteDescriptionKey="ai.deleteDescriptionOrganization"
        deniedMessage={t("ai.ownersOnly")}
      />
    </div>
  );
}
