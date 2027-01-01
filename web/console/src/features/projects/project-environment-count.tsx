import type { ApiClients } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { useQuery } from "@tanstack/react-query";
import React from "react";

interface ProjectEnvironmentCountProps {
  apiClients: ApiClients;
  projectId: string;
}

/**
 * One list RPC per rendered row. DataTable only mounts the cells of the
 * visible page, so the fan-out is bounded by the page size; the query key is
 * shared with the Environments screen.
 */
export function ProjectEnvironmentCount({ apiClients, projectId }: ProjectEnvironmentCountProps): React.ReactElement {
  const { t } = useTranslation();
  const query = useQuery({
    queryKey: ["environments", projectId],
    queryFn: async () => await apiClients.projectAdmin.listEnvironments({ projectId }),
  });

  if (query.isError) {
    return (
      <span role="img" aria-label={t("projectList.environmentsUnavailable")} className="text-muted-foreground">
        —
      </span>
    );
  }
  if (query.isPending) return <span className="text-muted-foreground">…</span>;
  return <span>{t("projectList.environmentCount", { count: query.data.environments.length })}</span>;
}
