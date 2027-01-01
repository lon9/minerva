import type { ApiClients } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { PageHeader } from "@minerva/ui";
import { useQuery } from "@tanstack/react-query";
import React from "react";
import { Link } from "react-router-dom";
import { useCurrentProject } from "../../lib/current-project-context";
import { useScopePaths } from "../../lib/routing/scope-paths";

interface ServiceGateProps {
  /** The service name as registered in IAM, e.g. "database". */
  service: string;
  /** i18n key of what the page is called to the user, e.g. "databases.title". */
  titleKey: string;
  apiClients: ApiClients;
  children: React.ReactNode;
}

/**
 * Shows the page only when its (OPT_IN) service is enabled for the current
 * Project; otherwise says so and points to the Services page, where it can be
 * turned on (ADR-0100).
 *
 * This is a courtesy for the user, not an authorization decision: when the
 * lookup fails or no Project is selected the page renders as usual, and the
 * server still rejects the call with FailedPrecondition if the service is off.
 * The query key is shared with ServiceList so enabling a service there is
 * picked up here without a reload.
 */
export function ServiceGate({ service, titleKey, apiClients, children }: ServiceGateProps): React.ReactElement {
  const { t } = useTranslation();
  const { projectId } = useCurrentProject();
  const paths = useScopePaths();
  const { data, isPending, isError } = useQuery({
    queryKey: ["enabled-services", projectId],
    queryFn: async () => await apiClients.projectAdmin.listEnabledServices({ projectId }),
    enabled: projectId !== "",
  });

  if (projectId === "" || isError) return <>{children}</>;
  if (isPending) return <div>{t("common.loading")}</div>;

  const isEnabled = data.enabledServices.some((s) => s.serviceName === service);
  if (isEnabled) return <>{children}</>;

  const label = t(titleKey);
  return (
    <div className="p-8">
      <PageHeader title={label} />
      <div className="p-4 border border-warning/40 bg-warning-muted rounded text-warning" role="status">
        <p>{t("serviceGate.notEnabled", { label })}</p>
        <p className="mt-2">
          <Link to={paths.project("services")} className="underline font-medium">
            {t("serviceGate.openServices")}
          </Link>
        </p>
      </div>
    </div>
  );
}
