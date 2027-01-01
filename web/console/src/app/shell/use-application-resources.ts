import type { ApiClients } from "@minerva/api-client";
import { formatScopedParam } from "../../lib/routing/scoped-id";
import type { CommandResource } from "./command-items";
import { useEnvironmentResources } from "./use-environment-resources";

interface Input {
  apiClients: ApiClients;
  /** Loaded only once the palette is open. */
  enabled: boolean;
  projectId: string;
  environmentId: string;
  applicationsPath: string;
  label: (name: string) => string;
}

/** The Applications of the current Environment as palette entries; none outside an Environment. */
export function useApplicationResources({
  apiClients,
  enabled,
  projectId,
  environmentId,
  applicationsPath,
  label,
}: Input): CommandResource[] {
  return useEnvironmentResources({
    enabled,
    projectId,
    environmentId,
    queryKey: ["applications", projectId, environmentId],
    list: async () => await apiClients.applicationAdmin.listApplications({ projectId, environmentId }),
    items: (response) => response.applications,
    toResource: (app) => ({
      id: `application:${app.applicationId}`,
      label: label(app.displayName),
      keywords: [app.displayName, "application"],
      to: `${applicationsPath}/${formatScopedParam(app.displayName, app.applicationId)}`,
    }),
  });
}
