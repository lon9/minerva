import { AiCredentialScope, type ApiClients } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { PageHeader } from "@minerva/ui";
import { useQuery } from "@tanstack/react-query";
import React from "react";
import { useCurrentProject } from "../../lib/current-project-context";
import { AiChat } from "./ai-chat";
import { AiCredentialPanel } from "./ai-credential-panel";
import { AiDesign } from "./ai-design";
import { useProviderLabel, useScopeLabel } from "./ai-labels";
import { AiUsage } from "./ai-usage";
import { AI_QUERY_KEY } from "./query-keys";

interface AiSettingsProps {
  apiClients: ApiClients;
}

export function AiSettings({ apiClients }: AiSettingsProps): React.ReactElement {
  const { t } = useTranslation();
  const { projectId } = useCurrentProject();
  const providerLabel = useProviderLabel();
  const scopeLabel = useScopeLabel();

  const effectiveQuery = useQuery({
    queryKey: [AI_QUERY_KEY, "effective", projectId],
    queryFn: async () => await apiClients.ai.getEffectiveAiCredential({ projectId }),
  });
  const effective = effectiveQuery.data;

  return (
    <div className="p-8">
      <PageHeader title={t("ai.title")} description={t("ai.description")} />

      <section className="mb-6 rounded border p-4" aria-label={t("ai.status.title")}>
        {effective?.available ? (
          <>
            <p className="font-medium">{t("ai.status.available")}</p>
            <p className="text-sm text-muted-foreground">
              {t("ai.status.source", {
                scope: scopeLabel(effective.sourceScope),
                provider: providerLabel(effective.provider),
              })}
            </p>
          </>
        ) : (
          <p className="font-medium">{t("ai.status.unavailable")}</p>
        )}
      </section>

      <AiCredentialPanel
        apiClients={apiClients}
        scope={AiCredentialScope.PROJECT}
        scopeId={projectId}
        deleteDescriptionKey="ai.deleteDescription"
      />

      {effective?.available && <AiChat apiClients={apiClients} projectId={projectId} />}
      {effective?.available && <AiDesign apiClients={apiClients} projectId={projectId} />}

      <AiUsage apiClients={apiClients} projectId={projectId} />
    </div>
  );
}
