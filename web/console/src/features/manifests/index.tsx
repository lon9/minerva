import { useTranslation } from "@minerva/i18n";
import { PageHeader } from "@minerva/ui";
import React from "react";
import { useLocation } from "react-router-dom";
import { useApiClients } from "../../lib/api-clients-context";
import { useCurrentProject } from "../../lib/current-project-context";
import { useRefreshSession } from "../../lib/session-refresh-context";
import { ManifestApply } from "./manifest-apply";
import { useManifestAvailable } from "./use-manifest-available";

export default function ManifestsFeature(): React.ReactElement {
  const { t } = useTranslation();
  const apiClients = useApiClients();
  const refreshSession = useRefreshSession();
  const { projectId } = useCurrentProject();
  const { available, pending } = useManifestAvailable(apiClients, projectId);
  // The AI design screen hands its manifest over through the navigation state.
  const state = useLocation().state as { manifest?: string } | null;

  if (pending) return <div>{t("common.loading")}</div>;
  if (!available) {
    return (
      <div className="p-8">
        <PageHeader title={t("manifests.title")} />
        <p role="status">{t("manifests.unavailable")}</p>
      </div>
    );
  }
  return (
    <ManifestApply
      key={projectId}
      apiClients={apiClients}
      projectId={projectId}
      refreshSession={refreshSession}
      initialManifest={state?.manifest}
    />
  );
}
